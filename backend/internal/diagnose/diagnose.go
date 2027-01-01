// Package diagnose turns the raw state of a pod into plain-language findings:
// what is wrong, the evidence, and the next safe step. It only reads objects it
// is given, so the same rules serve the pod panel, the workload panel and the
// "Needs attention" list.
package diagnose

import (
	"fmt"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
)

const (
	Critical = "critical"
	Warning  = "warning"

	// startGrace is how long a pod may take to start before it is worth reporting.
	startGrace = 5 * time.Minute
	// readyGrace is how long a running pod may fail its readiness check before it is reported.
	readyGrace = 2 * time.Minute
	// recentExit is how long a past crash of a now healthy container stays interesting.
	recentExit = time.Hour
	// terminateGrace is added to the pod's own grace period before "stuck terminating".
	terminateGrace = 5 * time.Minute
)

// Finding is one problem, explained for someone who has not seen it before.
type Finding struct {
	Code        string   `json:"code"`
	Severity    string   `json:"severity"`
	Title       string   `json:"title"`
	Explanation string   `json:"explanation"`
	Evidence    []string `json:"evidence"`
	Steps       []string `json:"steps"`
	Container   string   `json:"container,omitempty"`
}

// PodStatus is the status word kubectl shows: the reason a container is not
// running when there is one, otherwise the pod phase.
func PodStatus(p *corev1.Pod) string {
	if p.DeletionTimestamp != nil {
		return "Terminating"
	}
	if p.Status.Reason != "" { // Evicted, NodeLost…
		return p.Status.Reason
	}
	for i, st := range p.Status.InitContainerStatuses {
		switch {
		case st.State.Terminated != nil && st.State.Terminated.ExitCode == 0:
			continue
		case st.Started != nil && *st.Started && st.State.Running != nil && isSidecar(p, st.Name):
			continue
		case st.State.Terminated != nil:
			return "Init:" + orDefault(st.State.Terminated.Reason, "Error")
		case st.State.Waiting != nil && st.State.Waiting.Reason != "" && st.State.Waiting.Reason != "PodInitializing":
			return "Init:" + st.State.Waiting.Reason
		default:
			return fmt.Sprintf("Init:%d/%d", i, len(p.Spec.InitContainers))
		}
	}
	running := false
	status := ""
	for _, st := range p.Status.ContainerStatuses {
		switch {
		case st.State.Waiting != nil && st.State.Waiting.Reason != "":
			return st.State.Waiting.Reason
		case st.State.Terminated != nil && status == "":
			status = orDefault(st.State.Terminated.Reason, "Error")
		case st.State.Running != nil:
			running = true
		}
	}
	if status != "" && !(status == "Completed" && running) {
		return status
	}
	return string(p.Status.Phase)
}

// Pod explains what is wrong with a pod; an empty result means nothing stands out.
// Events are optional and only add detail.
func Pod(p *corev1.Pod, events []corev1.Event, now time.Time) []Finding {
	if p.DeletionTimestamp != nil {
		return stuckTerminating(p, now)
	}
	if p.Status.Phase == corev1.PodSucceeded {
		return nil
	}
	if p.Status.Reason == "Evicted" {
		return []Finding{evicted(p)}
	}
	var out []Finding
	if f, ok := unschedulable(p, now); ok {
		out = append(out, f)
	}
	for _, st := range p.Status.InitContainerStatuses {
		if f, ok := container(p, st, true, events, now); ok {
			out = append(out, f)
		}
	}
	for _, st := range p.Status.ContainerStatuses {
		if f, ok := container(p, st, false, events, now); ok {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		if f, ok := slowStart(p, events, now); ok {
			out = append(out, f)
		} else if f, ok := notReady(p, events, now); ok {
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Severity == Critical && out[j].Severity != Critical })
	return out
}

func container(p *corev1.Pod, st corev1.ContainerStatus, init bool, events []corev1.Event, now time.Time) (Finding, bool) {
	if w := st.State.Waiting; w != nil {
		switch w.Reason {
		case "ImagePullBackOff", "ErrImagePull", "InvalidImageName", "ErrImageNeverPull":
			return imagePull(st, w, events), true
		case "CreateContainerConfigError":
			return configError(st, w), true
		case "CreateContainerError", "RunContainerError":
			return Finding{
				Code: w.Reason, Severity: Critical, Container: st.Name,
				Title:       fmt.Sprintf("Container %q cannot be started", st.Name),
				Explanation: "The image was downloaded, but the node could not start the container. The start command or a volume mount is often the cause.",
				Evidence:    evidence(w.Message),
				Steps:       []string{"Check the container's command and arguments for typos.", "Check that every mounted path and volume exists."},
			}, true
		}
	}
	term := st.State.Terminated
	if term == nil {
		term = st.LastTerminationState.Terminated
	}
	crashing := st.State.Waiting != nil && st.State.Waiting.Reason == "CrashLoopBackOff"
	failedNow := st.State.Terminated != nil && st.State.Terminated.ExitCode != 0
	recovered := st.State.Running != nil && term != nil && term.ExitCode != 0 && now.Sub(term.FinishedAt.Time) < recentExit
	if !crashing && !failedNow && !recovered {
		return Finding{}, false
	}
	return crashed(p, st, term, init, recovered, events), true
}

func crashed(p *corev1.Pod, st corev1.ContainerStatus, term *corev1.ContainerStateTerminated, init, recovered bool, events []corev1.Event) Finding {
	f := Finding{Code: "CrashLoop", Severity: Critical, Container: st.Name, Evidence: []string{}}
	if recovered {
		f.Severity = Warning
	}
	if st.RestartCount > 0 {
		f.Evidence = append(f.Evidence, fmt.Sprintf("Restarted %d time(s).", st.RestartCount))
	}
	f.Title = fmt.Sprintf("Container %q keeps crashing", st.Name)
	if recovered {
		f.Title = fmt.Sprintf("Container %q crashed recently and is running again", st.Name)
	}
	readLogs := "Open Logs, pick this container and tick Previous to see its last output."
	if term == nil {
		f.Explanation = "The container starts, exits, and Kubernetes waits longer before each new try."
		f.Steps = []string{readLogs}
		return f
	}
	f.Evidence = append(f.Evidence, fmt.Sprintf("Last exit: code %d (%s).", term.ExitCode, orDefault(term.Reason, "no reason given")))
	f.Evidence = append(f.Evidence, evidence(term.Message)...)

	killedByProbe := eventMessage(events, "Unhealthy", "Liveness probe failed")
	switch {
	case term.Reason == "OOMKilled":
		f.Code = "OOMKilled"
		f.Title = fmt.Sprintf("Container %q ran out of memory", st.Name)
		f.Explanation = "The container used more memory than its limit, so the node stopped it."
		if limit := memoryLimit(p, st.Name); limit != "" {
			f.Evidence = append(f.Evidence, "Memory limit: "+limit+".")
			f.Steps = []string{"If the app really needs more, raise resources.limits.memory.", "If memory keeps growing over time, look for a leak before raising the limit."}
		} else {
			f.Explanation = "The container has no memory limit of its own, so the node itself ran short of memory and stopped it."
			f.Steps = []string{"Set resources.requests.memory and resources.limits.memory so the pod lands on a node with room.", "Check the node's memory pressure under Nodes."}
		}
	case killedByProbe != "":
		f.Code = "LivenessProbe"
		f.Title = fmt.Sprintf("Container %q is restarted by its liveness check", st.Name)
		f.Explanation = "Kubernetes restarts the container because its liveness check fails. The app may be slow to start, overloaded, or the check may point to the wrong path or port."
		f.Evidence = append(f.Evidence, killedByProbe)
		f.Steps = []string{"Compare the check's path and port with what the app listens on.", "If the app is slow to start, add a startupProbe or a longer initialDelaySeconds.", readLogs}
	case term.ExitCode == 127 || term.ExitCode == 126 || term.Reason == "StartError":
		f.Code = "BadCommand"
		f.Explanation = "The start command was not found in the image or may not be run."
		f.Steps = []string{"Check command and args for typos, and that the program exists in this image version."}
	case term.ExitCode == 0:
		f.Explanation = "The program finishes normally, but this kind of workload is expected to keep running, so Kubernetes starts it again."
		f.Steps = []string{"If it is a one-off task, run it as a Job or CronJob.", "If it is a server, check that it starts in the foreground."}
	case term.ExitCode == 137:
		f.Explanation = "The container was force-stopped (signal 9). It may have ignored a polite stop request, or the node ran short of memory."
		f.Steps = []string{"Check Events for probe failures and the node for memory pressure.", readLogs}
	case term.ExitCode == 139:
		f.Explanation = "The program crashed with a memory access error (segmentation fault). This is a bug in the program or a library, or an image built for another CPU type."
		f.Steps = []string{"Try the previous image version.", readLogs}
	default:
		f.Explanation = "The program stops with an error shortly after it starts. Kubernetes waits longer before each new try. The reason is usually in its last log lines."
		f.Steps = []string{readLogs, "Look for a missing setting, a wrong password or a service it cannot reach.", "If it started after a change, roll back to the previous version."}
	}
	if init {
		f.Explanation += " This is an init container: the main containers do not start until it succeeds."
	}
	return f
}

func imagePull(st corev1.ContainerStatus, w *corev1.ContainerStateWaiting, events []corev1.Event) Finding {
	msg := w.Message
	// ImagePullBackOff only says "back-off"; the real reason is in the event.
	if detail := eventMessage(events, "Failed", "Failed to pull image"); detail != "" {
		msg = detail
	}
	f := Finding{
		Code: "ImagePull", Severity: Critical, Container: st.Name,
		Title:       fmt.Sprintf("The image for container %q cannot be downloaded", st.Name),
		Explanation: "The node cannot get the container image, so the container never starts.",
		Evidence:    append([]string{"Image: " + st.Image}, evidence(msg)...),
	}
	low := strings.ToLower(msg)
	switch {
	case w.Reason == "InvalidImageName":
		f.Explanation = "The image name is not written correctly."
		f.Steps = []string{"Fix the image name. It should look like registry/name:tag."}
	case strings.Contains(low, "toomanyrequests") || strings.Contains(low, "rate limit"):
		f.Explanation = "The registry refuses more downloads for now (rate limit)."
		f.Steps = []string{"Wait and it will retry, or sign in to the registry with an imagePullSecret."}
	case strings.Contains(low, "unauthorized") || strings.Contains(low, "denied") || strings.Contains(low, "forbidden"):
		f.Explanation = "The registry refused access. Either the image is private or its name is wrong; registries often answer the same for both."
		f.Steps = []string{"Check the image name and tag.", "For a private image, check that the pod has a valid imagePullSecret."}
	case strings.Contains(low, "not found") || strings.Contains(low, "manifest unknown"):
		f.Explanation = "The registry has no image with this name and tag."
		f.Steps = []string{"Check the tag for typos and that the image was really pushed.", "Roll back to the previous version to restore service meanwhile."}
	case strings.Contains(low, "no match for platform") || strings.Contains(low, "no matching manifest"):
		f.Explanation = "The image exists, but not for this node's CPU type (for example amd64 only, on an arm64 node)."
		f.Steps = []string{"Use an image built for this CPU type, or run the pod on a matching node."}
	default:
		f.Steps = []string{"Check the image name and tag for typos.", "For a private image, check the imagePullSecret.", "Check that the node can reach the registry."}
	}
	return f
}

func configError(st corev1.ContainerStatus, w *corev1.ContainerStateWaiting) Finding {
	return Finding{
		Code: "ConfigError", Severity: Critical, Container: st.Name,
		Title:       fmt.Sprintf("Container %q is missing a ConfigMap, Secret or key", st.Name),
		Explanation: "The container refers to configuration that does not exist in this namespace, so it cannot start.",
		Evidence:    evidence(w.Message),
		Steps:       []string{"Create the missing object, or fix its name or key in the workload.", "Check that it is in the same namespace as the pod. It starts by itself once the object exists."},
	}
}

func unschedulable(p *corev1.Pod, now time.Time) (Finding, bool) {
	for _, c := range p.Status.Conditions {
		if c.Type != corev1.PodScheduled || c.Status != corev1.ConditionFalse || c.Reason != corev1.PodReasonUnschedulable {
			continue
		}
		f := Finding{
			Code: "Unschedulable", Severity: Warning,
			Title:       "No node can run this pod",
			Explanation: "The pod is waiting because no node meets everything it asks for.",
			Evidence:    evidence(c.Message),
			Steps:       []string{},
		}
		if now.Sub(p.CreationTimestamp.Time) > startGrace {
			f.Severity = Critical
		}
		low := strings.ToLower(c.Message)
		if strings.Contains(low, "insufficient") {
			f.Steps = append(f.Steps, "Not enough free CPU or memory: lower resources.requests, scale something down, or add a node.")
		}
		if strings.Contains(low, "persistentvolumeclaim") || strings.Contains(low, "volume") {
			f.Steps = append(f.Steps, "A volume is not available: check that its PersistentVolumeClaim exists and is Bound.")
		}
		if strings.Contains(low, "taint") {
			f.Steps = append(f.Steps, "Some nodes are reserved (tainted): the pod needs a matching toleration to use them.")
		}
		if strings.Contains(low, "affinity") || strings.Contains(low, "selector") {
			f.Steps = append(f.Steps, "The nodeSelector or affinity rules match no node: compare them with the labels under Nodes.")
		}
		if strings.Contains(low, "unschedulable") {
			f.Steps = append(f.Steps, "A node is cordoned: uncordon it under Nodes when its maintenance is over.")
		}
		if len(f.Steps) == 0 {
			f.Steps = append(f.Steps, "Read the message above and compare the pod's requirements with the list under Nodes.")
		}
		return f, true
	}
	return Finding{}, false
}

func slowStart(p *corev1.Pod, events []corev1.Event, now time.Time) (Finding, bool) {
	if p.Status.Phase != corev1.PodPending || now.Sub(p.CreationTimestamp.Time) < startGrace {
		return Finding{}, false
	}
	f := Finding{
		Code: "SlowStart", Severity: Warning,
		Title:       "This pod is taking a long time to start",
		Explanation: "It has a node, but its containers are not running yet. A volume that cannot be mounted or a very large image are common causes.",
		Evidence:    []string{"Waiting for " + humanDuration(now.Sub(p.CreationTimestamp.Time)) + "."},
		Steps:       []string{"Open Events for the last thing the node tried.", "Check that the volumes, ConfigMaps and Secrets it mounts exist."},
	}
	for _, reason := range []string{"FailedMount", "FailedAttachVolume", "FailedCreatePodSandBox"} {
		if msg := eventMessage(events, reason, ""); msg != "" {
			f.Severity = Critical
			f.Evidence = append(f.Evidence, msg)
		}
	}
	return f, true
}

func notReady(p *corev1.Pod, events []corev1.Event, now time.Time) (Finding, bool) {
	if p.Status.Phase != corev1.PodRunning {
		return Finding{}, false
	}
	for _, c := range p.Status.Conditions {
		if c.Type != corev1.PodReady || c.Status != corev1.ConditionFalse || now.Sub(c.LastTransitionTime.Time) < readyGrace {
			continue
		}
		f := Finding{
			Code: "NotReady", Severity: Warning,
			Title:       "Running, but not ready for traffic",
			Explanation: "The program runs, but its readiness check does not pass, so Services do not send it any traffic.",
			Evidence:    []string{"Not ready for " + humanDuration(now.Sub(c.LastTransitionTime.Time)) + "."},
			Steps:       []string{"Compare the readiness check's path and port with what the app listens on.", "Read the logs: the app may be waiting for a database or another service."},
		}
		if msg := eventMessage(events, "Unhealthy", "Readiness probe failed"); msg != "" {
			f.Evidence = append(f.Evidence, msg)
		}
		return f, true
	}
	return Finding{}, false
}

func evicted(p *corev1.Pod) Finding {
	return Finding{
		Code: "Evicted", Severity: Warning,
		Title:       "The node removed this pod to free resources",
		Explanation: "The node was running out of memory or disk. If a workload owns this pod, a replacement was started elsewhere and this entry is only a leftover.",
		Evidence:    evidence(p.Status.Message),
		Steps:       []string{"Check that the workload has all its replicas.", "Set resource requests so pods are placed where there is room."},
	}
}

func stuckTerminating(p *corev1.Pod, now time.Time) []Finding {
	// deletionTimestamp already includes the pod's grace period
	over := now.Sub(p.DeletionTimestamp.Time)
	if over < terminateGrace {
		return nil
	}
	f := Finding{
		Code: "StuckTerminating", Severity: Warning,
		Title:       "This pod does not finish stopping",
		Explanation: "It was asked to stop but is still listed. Its node may be unreachable, or something still has to clean up first.",
		Evidence:    []string{"Should have stopped " + humanDuration(over) + " ago."},
		Steps:       []string{"Check under Nodes that its node is Ready.", "Ask an administrator before force-deleting: the program may still be running on the node."},
	}
	if len(p.Finalizers) > 0 {
		f.Evidence = append(f.Evidence, "Waiting for: "+strings.Join(p.Finalizers, ", ")+".")
	}
	return []Finding{f}
}

// ---- helpers ----

func isSidecar(p *corev1.Pod, name string) bool {
	for _, c := range p.Spec.InitContainers {
		if c.Name == name {
			return c.RestartPolicy != nil && *c.RestartPolicy == corev1.ContainerRestartPolicyAlways
		}
	}
	return false
}

func memoryLimit(p *corev1.Pod, name string) string {
	for _, list := range [][]corev1.Container{p.Spec.Containers, p.Spec.InitContainers} {
		for _, c := range list {
			if q, ok := c.Resources.Limits[corev1.ResourceMemory]; ok && c.Name == name {
				return q.String()
			}
		}
	}
	return ""
}

// eventMessage returns the newest event message with this reason that contains text.
func eventMessage(events []corev1.Event, reason, text string) string {
	best := ""
	var at time.Time
	for _, e := range events {
		if e.Reason != reason || !strings.Contains(e.Message, text) {
			continue
		}
		seen := e.LastTimestamp.Time
		if seen.IsZero() {
			seen = e.EventTime.Time
		}
		if best == "" || seen.After(at) {
			best, at = e.Message, seen
		}
	}
	return clip(best)
}

func evidence(msg string) []string {
	if msg = clip(msg); msg == "" {
		return []string{}
	}
	return []string{msg}
}

func clip(s string) string {
	const max = 300
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func humanDuration(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
}
