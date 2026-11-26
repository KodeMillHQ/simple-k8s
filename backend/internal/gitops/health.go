package gitops

import (
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	HHealthy     = "Healthy"
	HProgressing = "Progressing"
	HDegraded    = "Degraded"
	HMissing     = "Missing"
	HUnknown     = "Unknown"
)

func condition(u *unstructured.Unstructured, typ string) (status, reason, msg string, found bool) {
	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if m["type"] == typ {
			status, _ = m["status"].(string)
			reason, _ = m["reason"].(string)
			msg, _ = m["message"].(string)
			return status, reason, msg, true
		}
	}
	return "", "", "", false
}

func i64(u *unstructured.Unstructured, path ...string) int64 {
	v, _, _ := unstructured.NestedInt64(u.Object, path...)
	return v
}

// HealthOf computes a coarse health for a live object.
func HealthOf(u *unstructured.Unstructured) (string, string) {
	if u == nil {
		return HMissing, ""
	}
	switch u.GetKind() {
	case "Deployment":
		spec := i64(u, "spec", "replicas")
		if _, found, _ := unstructured.NestedInt64(u.Object, "spec", "replicas"); !found {
			spec = 1
		}
		if i64(u, "status", "observedGeneration") < u.GetGeneration() {
			return HProgressing, "waiting for controller to observe the change"
		}
		if st, reason, _, ok := condition(u, "Progressing"); ok && st == "False" && reason == "ProgressDeadlineExceeded" {
			return HDegraded, "progress deadline exceeded"
		}
		if spec == 0 {
			return HHealthy, "scaled to zero"
		}
		if i64(u, "status", "updatedReplicas") < spec {
			return HProgressing, fmt.Sprintf("%d/%d replicas updated", i64(u, "status", "updatedReplicas"), spec)
		}
		if i64(u, "status", "availableReplicas") < spec {
			return HProgressing, fmt.Sprintf("%d/%d replicas available", i64(u, "status", "availableReplicas"), spec)
		}
		return HHealthy, ""
	case "StatefulSet":
		spec := i64(u, "spec", "replicas")
		if _, found, _ := unstructured.NestedInt64(u.Object, "spec", "replicas"); !found {
			spec = 1
		}
		if i64(u, "status", "observedGeneration") < u.GetGeneration() {
			return HProgressing, "waiting for controller to observe the change"
		}
		if i64(u, "status", "readyReplicas") < spec || i64(u, "status", "updatedReplicas") < spec {
			return HProgressing, fmt.Sprintf("%d/%d replicas ready", i64(u, "status", "readyReplicas"), spec)
		}
		return HHealthy, ""
	case "DaemonSet":
		want := i64(u, "status", "desiredNumberScheduled")
		if i64(u, "status", "observedGeneration") < u.GetGeneration() {
			return HProgressing, "waiting for controller to observe the change"
		}
		if i64(u, "status", "numberReady") < want || i64(u, "status", "updatedNumberScheduled") < want {
			return HProgressing, fmt.Sprintf("%d/%d pods ready", i64(u, "status", "numberReady"), want)
		}
		return HHealthy, ""
	case "ReplicaSet":
		spec := i64(u, "spec", "replicas")
		if i64(u, "status", "readyReplicas") < spec {
			return HProgressing, fmt.Sprintf("%d/%d ready", i64(u, "status", "readyReplicas"), spec)
		}
		return HHealthy, ""
	case "Pod":
		return podHealth(u)
	case "Job":
		if st, _, _, ok := condition(u, "Complete"); ok && st == "True" {
			return HHealthy, "completed"
		}
		if st, _, msg, ok := condition(u, "Failed"); ok && st == "True" {
			return HDegraded, msg
		}
		return HProgressing, "running"
	case "PersistentVolumeClaim":
		phase, _, _ := unstructured.NestedString(u.Object, "status", "phase")
		switch phase {
		case "Bound":
			return HHealthy, ""
		case "Lost":
			return HDegraded, "volume lost"
		}
		return HProgressing, "phase " + phase
	case "Service":
		if t, _, _ := unstructured.NestedString(u.Object, "spec", "type"); t == "LoadBalancer" {
			if ing, _, _ := unstructured.NestedSlice(u.Object, "status", "loadBalancer", "ingress"); len(ing) == 0 {
				return HProgressing, "waiting for load balancer address"
			}
		}
		return HHealthy, ""
	case "Ingress":
		if rules, _, _ := unstructured.NestedSlice(u.Object, "spec", "rules"); len(rules) > 0 {
			if ing, _, _ := unstructured.NestedSlice(u.Object, "status", "loadBalancer", "ingress"); len(ing) == 0 {
				return HProgressing, "waiting for ingress address"
			}
		}
		return HHealthy, ""
	case "Namespace":
		if p, _, _ := unstructured.NestedString(u.Object, "status", "phase"); p == "Terminating" {
			return HProgressing, "terminating"
		}
		return HHealthy, ""
	}
	// custom resources: trust conventional conditions when present
	for _, t := range []string{"Ready", "Available"} {
		if st, reason, msg, ok := condition(u, t); ok {
			switch st {
			case "True":
				return HHealthy, ""
			case "False":
				return HDegraded, firstNonEmpty(msg, reason)
			default:
				return HProgressing, firstNonEmpty(msg, reason)
			}
		}
	}
	return HHealthy, ""
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func podHealth(u *unstructured.Unstructured) (string, string) {
	phase, _, _ := unstructured.NestedString(u.Object, "status", "phase")
	css, _, _ := unstructured.NestedSlice(u.Object, "status", "containerStatuses")
	for _, c := range css {
		m, _ := c.(map[string]any)
		state, _ := m["state"].(map[string]any)
		if w, ok := state["waiting"].(map[string]any); ok {
			switch r, _ := w["reason"].(string); r {
			case "CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull", "CreateContainerConfigError", "InvalidImageName":
				return HDegraded, r
			}
		}
	}
	switch phase {
	case "Failed":
		return HDegraded, "pod failed"
	case "Succeeded":
		return HHealthy, "completed"
	case "Pending":
		return HProgressing, "pending"
	case "Running":
		if st, _, _, ok := condition(u, "Ready"); ok && st == "True" {
			return HHealthy, ""
		}
		return HProgressing, "not ready"
	}
	return HUnknown, phase
}

var healthRank = map[string]int{HHealthy: 0, HUnknown: 1, HProgressing: 2, HMissing: 3, HDegraded: 4}

// WorstHealth aggregates resource healths.
func WorstHealth(hs []string) string {
	worst := HHealthy
	for _, h := range hs {
		if healthRank[h] > healthRank[worst] {
			worst = h
		}
	}
	return worst
}
