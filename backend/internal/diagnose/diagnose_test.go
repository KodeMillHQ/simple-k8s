package diagnose

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var now = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) metav1.Time { return metav1.NewTime(now.Add(-d)) }

func podWith(st corev1.ContainerStatus) *corev1.Pod {
	st.Name = "app"
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "web-1", CreationTimestamp: ago(time.Hour)},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Resources: corev1.ResourceRequirements{
			Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")}}}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{st}},
	}
}

func waiting(reason, msg string) corev1.ContainerState {
	return corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: msg}}
}

func exited(code int32, reason string, at metav1.Time) corev1.ContainerState {
	return corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code, Reason: reason, FinishedAt: at}}
}

// The pod phase stays "Running" while a container crash-loops; the status must not.
func TestPodStatusShowsTheRealReason(t *testing.T) {
	deleting := podWith(corev1.ContainerStatus{State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}})
	deleting.DeletionTimestamp = &metav1.Time{Time: now}
	init := podWith(corev1.ContainerStatus{State: waiting("PodInitializing", "")})
	init.Spec.InitContainers = []corev1.Container{{Name: "migrate"}}
	init.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "migrate", State: waiting("CrashLoopBackOff", "")}}
	cases := map[string]*corev1.Pod{
		"CrashLoopBackOff":      podWith(corev1.ContainerStatus{State: waiting("CrashLoopBackOff", "")}),
		"Running":               podWith(corev1.ContainerStatus{State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}),
		"OOMKilled":             podWith(corev1.ContainerStatus{State: exited(137, "OOMKilled", ago(0))}),
		"Terminating":           deleting,
		"Init:CrashLoopBackOff": init,
	}
	for want, p := range cases {
		if got := PodStatus(p); got != want {
			t.Errorf("PodStatus = %q, want %q", got, want)
		}
	}
}

func TestPodFindings(t *testing.T) {
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	event := func(reason, msg string) []corev1.Event {
		return []corev1.Event{{Reason: reason, Message: msg, LastTimestamp: ago(time.Minute)}}
	}
	unsched := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{CreationTimestamp: ago(time.Hour)}, Status: corev1.PodStatus{Phase: corev1.PodPending,
		Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "0/2 nodes are available: 2 Insufficient memory."}}}}
	notReadyPod := podWith(corev1.ContainerStatus{State: running})
	notReadyPod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse, LastTransitionTime: ago(10 * time.Minute)}}

	cases := []struct {
		name, code, severity, contains string
		pod                            *corev1.Pod
		events                         []corev1.Event
	}{
		{"out of memory names the limit", "OOMKilled", Critical, "256Mi",
			podWith(corev1.ContainerStatus{RestartCount: 4, State: waiting("CrashLoopBackOff", ""), LastTerminationState: exited(137, "OOMKilled", ago(time.Minute))}), nil},
		{"app error", "CrashLoop", Critical, "code 1",
			podWith(corev1.ContainerStatus{State: waiting("CrashLoopBackOff", ""), LastTerminationState: exited(1, "Error", ago(time.Minute))}), nil},
		{"bad command", "BadCommand", Critical, "not found in the image",
			podWith(corev1.ContainerStatus{State: waiting("CrashLoopBackOff", ""), LastTerminationState: exited(127, "Error", ago(time.Minute))}), nil},
		{"liveness check", "LivenessProbe", Critical, "HTTP probe failed",
			podWith(corev1.ContainerStatus{State: waiting("CrashLoopBackOff", ""), LastTerminationState: exited(143, "Error", ago(time.Minute))}),
			event("Unhealthy", "Liveness probe failed: HTTP probe failed with statuscode: 500")},
		{"recent crash, running again", "CrashLoop", Warning, "running again",
			podWith(corev1.ContainerStatus{State: running, LastTerminationState: exited(1, "Error", ago(time.Minute))}), nil},
		{"back-off uses the event for the real reason", "ImagePull", Critical, "has no image with this name and tag",
			podWith(corev1.ContainerStatus{State: waiting("ImagePullBackOff", "Back-off pulling image")}),
			event("Failed", `Failed to pull image "x:1": not found`)},
		{"missing config", "ConfigError", Critical, `configmap "app" not found`,
			podWith(corev1.ContainerStatus{State: waiting("CreateContainerConfigError", `configmap "app" not found`)}), nil},
		{"no room", "Unschedulable", Critical, "lower resources.requests", unsched, nil},
		{"readiness", "NotReady", Warning, "do not send it any traffic", notReadyPod, nil},
	}
	for _, c := range cases {
		got := Pod(c.pod, c.events, now)
		if len(got) != 1 {
			t.Fatalf("%s: %d findings, want 1: %+v", c.name, len(got), got)
		}
		f := got[0]
		text := f.Title + f.Explanation + strings.Join(f.Evidence, " ") + strings.Join(f.Steps, " ")
		if f.Code != c.code || f.Severity != c.severity || !strings.Contains(text, c.contains) {
			t.Errorf("%s: got %+v", c.name, f)
		}
		if len(f.Steps) == 0 {
			t.Errorf("%s: a finding must say what to do next", c.name)
		}
	}
}

func TestHealthyOrStartingPodsAreQuiet(t *testing.T) {
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	old := podWith(corev1.ContainerStatus{State: running, RestartCount: 3, LastTerminationState: exited(1, "Error", ago(48*time.Hour))})
	starting := podWith(corev1.ContainerStatus{State: waiting("ContainerCreating", "")})
	starting.Status.Phase = corev1.PodPending
	starting.CreationTimestamp = ago(20 * time.Second)
	done := podWith(corev1.ContainerStatus{State: exited(0, "Completed", ago(time.Hour))})
	done.Status.Phase = corev1.PodSucceeded
	for name, p := range map[string]*corev1.Pod{"crash two days ago": old, "just created": starting, "completed": done} {
		if got := Pod(p, nil, now); len(got) != 0 {
			t.Errorf("%s: unexpected findings %+v", name, got)
		}
	}
}
