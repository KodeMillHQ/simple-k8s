// Package advice checks manifests for common beginner mistakes that Kubernetes
// accepts without complaint. Each rule can be off, a warning, or a block.
package advice

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	Off   = "off"
	Warn  = "warn"
	Block = "block"

	MissingLimits = "missing-limits"
	MissingProbes = "missing-probes"
	LatestTag     = "latest-tag"
	Privileged    = "privileged"
	SingleReplica = "single-replica"
)

// Rule describes one check for the Guardrails screen.
type Rule struct {
	Code        string `json:"code"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// Rules is the fixed list of checks.
var Rules = []Rule{
	{MissingLimits, "No memory limit or requests", "A container without them can starve its neighbours or be stopped first."},
	{MissingProbes, "No readiness check", "Traffic can reach a pod before its app is able to answer."},
	{LatestTag, "Image without a fixed version", "\":latest\" or no tag can change under you and makes rollback unreliable."},
	{Privileged, "Privileged container or host access", "The container can take control of the node it runs on."},
	{SingleReplica, "Only one replica", "Any restart or node failure is an outage."},
}

func ValidRule(code string) bool {
	for _, r := range Rules {
		if r.Code == code {
			return true
		}
	}
	return false
}

func ValidLevel(level string) bool { return level == Off || level == Warn || level == Block }

// Advice is one remark about a manifest.
type Advice struct {
	Rule    string `json:"rule"`
	Level   string `json:"level"`
	Message string `json:"message"`
	Fix     string `json:"fix"`
}

// Check returns the remarks for one object. Rules missing from levels are warnings.
func Check(u *unstructured.Unstructured, levels map[string]string) []Advice {
	out := []Advice{}
	spec, longRunning, ok := podSpec(u)
	if !ok {
		return out
	}
	add := func(rule, msg, fix string) {
		level := levels[rule]
		if level == Off {
			return
		}
		if level == "" {
			level = Warn
		}
		out = append(out, Advice{Rule: rule, Level: level, Message: msg, Fix: fix})
	}

	var noLimits, noProbe, floating, privileged []string
	for _, c := range spec.Containers {
		_, limit := c.Resources.Limits[corev1.ResourceMemory]
		_, cpu := c.Resources.Requests[corev1.ResourceCPU]
		_, mem := c.Resources.Requests[corev1.ResourceMemory]
		// a request left out defaults to the limit
		if _, ok := c.Resources.Limits[corev1.ResourceCPU]; ok {
			cpu = true
		}
		if !limit || !cpu || !(mem || limit) {
			noLimits = append(noLimits, c.Name)
		}
		if longRunning && c.ReadinessProbe == nil {
			noProbe = append(noProbe, c.Name)
		}
	}
	for _, c := range append(append([]corev1.Container{}, spec.InitContainers...), spec.Containers...) {
		if floatingTag(c.Image) {
			floating = append(floating, fmt.Sprintf("%s (%s)", c.Name, c.Image))
		}
		if risky := riskyContext(c.SecurityContext); risky != "" {
			privileged = append(privileged, c.Name+" ("+risky+")")
		}
	}
	privileged = append(privileged, hostAccess(spec)...)

	if len(noLimits) > 0 {
		add(MissingLimits, "No memory limit or CPU/memory requests: "+strings.Join(noLimits, ", ")+".",
			"Add resources.requests (cpu, memory) and resources.limits.memory.")
	}
	if len(noProbe) > 0 {
		add(MissingProbes, "No readiness check: "+strings.Join(noProbe, ", ")+".",
			"Add a readinessProbe so traffic only reaches pods that can answer.")
	}
	if len(floating) > 0 {
		add(LatestTag, "Image without a fixed version: "+strings.Join(floating, ", ")+".",
			"Use an exact version, such as nginx:1.27.3.")
	}
	if len(privileged) > 0 {
		add(Privileged, "Can reach into the node: "+strings.Join(privileged, ", ")+".",
			"Remove it unless this is a system component that really needs it.")
	}
	if kind := u.GetKind(); kind == "Deployment" || kind == "StatefulSet" {
		replicas, found, _ := unstructured.NestedFieldNoCopy(u.Object, "spec", "replicas")
		// numbers are int64 from the API server and float64 from parsed YAML; absent means 1
		if !found || fmt.Sprint(replicas) == "1" {
			add(SingleReplica, "Only one replica: a restart or node failure is an outage.",
				"Set replicas to 2 or more if the app supports it.")
		}
	}
	return out
}

// Blocked returns the first blocking remark.
func Blocked(list []Advice) (Advice, bool) {
	for _, a := range list {
		if a.Level == Block {
			return a, true
		}
	}
	return Advice{}, false
}

func podSpec(u *unstructured.Unstructured) (spec corev1.PodSpec, longRunning, ok bool) {
	var path []string
	switch u.GroupVersionKind().Group + "/" + u.GetKind() {
	case "apps/Deployment", "apps/StatefulSet", "apps/DaemonSet", "apps/ReplicaSet":
		path, longRunning = []string{"spec", "template", "spec"}, true
	case "batch/Job":
		path = []string{"spec", "template", "spec"}
	case "batch/CronJob":
		path = []string{"spec", "jobTemplate", "spec", "template", "spec"}
	case "/Pod":
		path = []string{"spec"}
	case "/ReplicationController":
		path, longRunning = []string{"spec", "template", "spec"}, true
	default:
		return spec, false, false
	}
	raw, found, err := unstructured.NestedMap(u.Object, path...)
	if err != nil || !found {
		return spec, false, false
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &spec); err != nil {
		return spec, false, false
	}
	return spec, longRunning, true
}

func floatingTag(image string) bool {
	if image == "" || strings.Contains(image, "@sha256:") {
		return false
	}
	name := image[strings.LastIndex(image, "/")+1:] // a registry port is not a tag
	_, tag, tagged := strings.Cut(name, ":")
	return !tagged || tag == "latest"
}

func riskyContext(sc *corev1.SecurityContext) string {
	if sc == nil {
		return ""
	}
	if sc.Privileged != nil && *sc.Privileged {
		return "privileged"
	}
	if sc.Capabilities != nil {
		for _, c := range sc.Capabilities.Add {
			if c == "ALL" || c == "SYS_ADMIN" || c == "CAP_SYS_ADMIN" {
				return "capability " + string(c)
			}
		}
	}
	return ""
}

func hostAccess(spec corev1.PodSpec) []string {
	var out []string
	if spec.HostNetwork {
		out = append(out, "hostNetwork")
	}
	if spec.HostPID {
		out = append(out, "hostPID")
	}
	if spec.HostIPC {
		out = append(out, "hostIPC")
	}
	for _, v := range spec.Volumes {
		if v.HostPath != nil {
			out = append(out, "hostPath "+v.HostPath.Path)
		}
	}
	return out
}
