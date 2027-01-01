package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"

	"github.com/kodemillhq/simple-k8s/internal/models"
)

const (
	impactInfo    = "info"
	impactWarning = "warning"
	impactDanger  = "danger"

	impactTimeout = 5 * time.Second
)

// impactLine is one consequence of an action, in plain words.
type impactLine struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

type impactReport struct{ lines []impactLine }

func (r *impactReport) add(level, format string, args ...any) {
	r.lines = append(r.lines, impactLine{level, fmt.Sprintf(format, args...)})
}

// actionImpact predicts what an action will do. It is advice: when something
// cannot be read it says so and never stands in the way of the action itself.
func (s *Server) actionImpact(ctx context.Context, u *models.User, cid uuid.UUID, a storedAction) []impactLine {
	ctx, cancel := context.WithTimeout(ctx, impactTimeout)
	defer cancel()
	r := &impactReport{lines: []impactLine{}}
	if !s.mayLookInto(ctx, u, cid, a.Namespace) {
		return r.lines
	}
	cs, err := s.userClientset(ctx, u, cid)
	if err == nil {
		switch a.Resource {
		case "pods":
			err = podImpact(ctx, cs, a, r)
		case "nodes":
			err = nodeImpact(ctx, cs, a, r)
		case "jobs":
			err = jobImpact(ctx, cs, a, r)
		case "cronjobs":
			r.add(impactWarning, "The schedule stops, and jobs it already started are deleted with it.")
		default:
			err = s.workloadImpact(ctx, cs, a, r)
		}
	}
	if err != nil {
		r.add(impactWarning, "The effect could not be fully checked: %s", trimText(err.Error(), 200))
	}
	return r.lines
}

// mayLookInto applies the role's namespace allow list to reads that describe
// more than a list row does. Kubernetes RBAC of the mapped identity may be wider.
func (s *Server) mayLookInto(ctx context.Context, u *models.User, cid uuid.UUID, ns string) bool {
	allowed := s.policy.AllowedNamespaces(ctx, u, cid)
	return ns == "" || len(allowed) == 0 || contains(allowed, ns)
}

func (s *Server) workloadImpact(ctx context.Context, cs kubernetes.Interface, a storedAction, r *impactReport) error {
	t, err := getRolloutTarget(ctx, cs, a.Resource, a.Namespace, a.Name)
	if err != nil {
		return err
	}
	if app, ok := s.managingApp(t.meta); ok {
		switch {
		case a.Revision != nil:
			r.add(impactDanger, "The application %q deploys this from Git. Roll back the application instead; this will be refused.", app.Name)
		case app.SelfHeal && !a.Restart:
			r.add(impactWarning, "The application %q deploys this from Git and will undo the change at its next sync. Change it in Git instead.", app.Name)
		case !a.Restart:
			r.add(impactWarning, "The application %q deploys this from Git and will show as out of sync.", app.Name)
		}
	}
	sel, err := metav1.LabelSelectorAsSelector(t.selector)
	if err != nil {
		return err
	}
	pods, err := cs.CoreV1().Pods(a.Namespace).List(ctx, metav1.ListOptions{LabelSelector: sel.String()})
	if err != nil {
		return err
	}
	live := []string{} // pods still to be stopped: not finished and not already on their way out
	for _, p := range pods.Items {
		if p.DeletionTimestamp == nil && p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
			live = append(live, p.Name)
		}
	}
	running := len(live)

	switch {
	case a.Verb == "delete":
		r.add(impactDanger, "Stops %s and removes the %s. This cannot be undone here.", plural(running, "pod"), t.kind)
		if t.kind == "StatefulSet" {
			if err := volumeImpact(ctx, cs, a, r); err != nil {
				return err
			}
		}
	case a.Replicas != nil:
		scaleImpact(t.replicas, *a.Replicas, r)
		if t.kind == "StatefulSet" && *a.Replicas < t.replicas {
			if err := volumeImpact(ctx, cs, a, r); err != nil {
				return err
			}
		}
	case a.Revision != nil:
		target, err := revisionImpact(ctx, cs, a, t, r)
		if err != nil {
			return err
		}
		t.template = target // the new pods run the old template
		restartImpact(t, running, r)
	default:
		restartImpact(t, running, r)
	}

	stopsAll := a.Verb == "delete" || (a.Replicas != nil && *a.Replicas == 0)
	if stopsAll {
		if err := trafficImpact(ctx, cs, a.Namespace, t.template.Labels, live, r); err != nil {
			return err
		}
	}
	if stopsAll || a.Replicas != nil {
		return autoscalerImpact(ctx, cs, a, t.kind, r)
	}
	return nil
}

func scaleImpact(from, to int32, r *impactReport) {
	switch {
	case to == from:
		r.add(impactInfo, "It already has %s: nothing changes.", plural(int(to), "replica"))
	case to == 0:
		r.add(impactDanger, "Stops every pod (%d now). Nothing runs until you scale up again.", from)
	case to < from:
		r.add(impactInfo, "Goes from %d to %d pods.", from, to)
		if to == 1 {
			r.add(impactWarning, "With a single replica, any restart or node failure is an outage.")
		}
	default:
		r.add(impactInfo, "Goes from %d to %d pods, if the nodes have room.", from, to)
	}
}

func restartImpact(t *rolloutTarget, running int, r *impactReport) {
	switch {
	case t.paused:
		r.add(impactWarning, "This rollout is paused: nothing happens until it is resumed.")
	case t.strategy == "OnDelete":
		r.add(impactWarning, "This %s uses the OnDelete strategy: pods change only when you delete them one by one.", t.kind)
	case t.strategy == "Recreate":
		r.add(impactDanger, "Stops every pod (%d now) before new ones start: expect downtime.", running)
	case t.kind != "Deployment" && running == 1:
		r.add(impactWarning, "Its only pod stops before the new one starts: expect a short outage.")
	default:
		r.add(impactInfo, "Replaces %s step by step.", plural(running, "pod"))
	}
	for _, c := range t.template.Spec.Containers {
		if c.ReadinessProbe == nil && t.strategy != "Recreate" {
			r.add(impactWarning, "Container %q has no readiness check, so traffic may reach new pods before they can answer.", c.Name)
		}
	}
}

func revisionImpact(ctx context.Context, cs kubernetes.Interface, a storedAction, t *rolloutTarget, r *impactReport) (corev1.PodTemplateSpec, error) {
	var target corev1.PodTemplateSpec
	list, err := workloadRevisions(ctx, cs, a.Resource, t)
	if err != nil {
		return target, err
	}
	rev, err := findRevision(list, *a.Revision)
	if err != nil {
		return target, err
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(rev.template, &target); err != nil {
		return target, err
	}
	r.add(impactInfo, "Goes back to revision %d from %s ago (%s).", rev.Revision, rev.Age, strings.Join(rev.Images, ", "))
	r.add(impactInfo, "Only the pod template goes back. ConfigMaps, Secrets, data and the replica count stay as they are.")
	return target, nil
}

func volumeImpact(ctx context.Context, cs kubernetes.Interface, a storedAction, r *impactReport) error {
	st, err := cs.AppsV1().StatefulSets(a.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if len(st.Spec.VolumeClaimTemplates) == 0 {
		return nil
	}
	if p := st.Spec.PersistentVolumeClaimRetentionPolicy; p != nil {
		if a.Verb == "delete" && p.WhenDeleted == appsv1.DeletePersistentVolumeClaimRetentionPolicyType {
			r.add(impactDanger, "Its volumes are deleted too, with the data on them.")
			return nil
		}
		if a.Replicas != nil && p.WhenScaled == appsv1.DeletePersistentVolumeClaimRetentionPolicyType {
			r.add(impactDanger, "The volumes of the pods that stop are deleted too, with the data on them.")
			return nil
		}
	}
	r.add(impactInfo, "Its volumes and their data are kept.")
	return nil
}

// trafficImpact reports the Services (and the hosts behind them) that lose
// their last ready pod when the pods in gone stop.
func trafficImpact(ctx context.Context, cs kubernetes.Interface, ns string, podLabels map[string]string, gone []string, r *impactReport) error {
	svcs, err := cs.CoreV1().Services(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for _, svc := range svcs.Items {
		if len(svc.Spec.Selector) == 0 || !selectorMatches(svc.Spec.Selector, podLabels) {
			continue
		}
		ready, names, err := serviceReadyEndpoints(ctx, cs, ns, svc.Name)
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("traffic of service %q: %w", svc.Name, err)
		}
		if ready == 0 {
			continue
		}
		for _, n := range names {
			if slices.Contains(gone, n) {
				ready--
			}
		}
		if ready > 0 {
			continue
		}
		hosts, err := ingressHosts(ctx, cs, ns, svc.Name)
		if err != nil {
			return err
		}
		if len(hosts) > 0 {
			r.add(impactDanger, "Service %q has no other ready pod, so %s stops answering.", svc.Name, strings.Join(hosts, ", "))
		} else {
			r.add(impactDanger, "Service %q has no other ready pod: whatever calls it will fail.", svc.Name)
		}
	}
	return nil
}

func ingressHosts(ctx context.Context, cs kubernetes.Interface, ns, service string) ([]string, error) {
	list, err := cs.NetworkingV1().Ingresses(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	var hosts []string
	for _, ing := range list.Items {
		for _, rule := range ing.Spec.Rules {
			if rule.HTTP == nil {
				continue
			}
			for _, p := range rule.HTTP.Paths {
				host := rule.Host
				if host == "" {
					host = "ingress " + ing.Name
				}
				if p.Backend.Service != nil && p.Backend.Service.Name == service && !slices.Contains(hosts, host) {
					hosts = append(hosts, host)
				}
			}
		}
	}
	return hosts, nil
}

func autoscalerImpact(ctx context.Context, cs kubernetes.Interface, a storedAction, kind string, r *impactReport) error {
	list, err := cs.AutoscalingV2().HorizontalPodAutoscalers(a.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for _, h := range list.Items {
		if h.Spec.ScaleTargetRef.Kind != kind || h.Spec.ScaleTargetRef.Name != a.Name {
			continue
		}
		switch {
		case a.Verb == "delete":
			r.add(impactInfo, "Autoscaler %q is left behind with nothing to scale.", h.Name)
		case *a.Replicas == 0:
			r.add(impactWarning, "Autoscaler %q stops working until you scale up again.", h.Name)
		default:
			r.add(impactWarning, "Autoscaler %q controls the replica count (%d to %d) and may change it again.", h.Name, desiredReplicas(h.Spec.MinReplicas), h.Spec.MaxReplicas)
		}
	}
	return nil
}

func podImpact(ctx context.Context, cs kubernetes.Interface, a storedAction, r *impactReport) error {
	p, err := cs.CoreV1().Pods(a.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if kind, name := podOwner(p); kind == "Pod" {
		r.add(impactDanger, "Nothing owns this pod, so nothing starts it again. It is gone for good.")
	} else {
		r.add(impactInfo, "The pod stops and %s %q replaces it if it still needs one.", kind, name)
	}
	return trafficImpact(ctx, cs, a.Namespace, p.Labels, []string{p.Name}, r)
}

func jobImpact(ctx context.Context, cs kubernetes.Interface, a storedAction, r *impactReport) error {
	j, err := cs.BatchV1().Jobs(a.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if j.Status.Active > 0 {
		r.add(impactDanger, "The job is still running. It stops before the work is finished.")
	}
	r.add(impactInfo, "The job's pods and their logs are deleted with it.")
	return nil
}

func nodeImpact(ctx context.Context, cs kubernetes.Interface, a storedAction, r *impactReport) error {
	nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	found, others := false, 0
	for _, n := range nodes.Items {
		if n.Name == a.Name {
			found = true
		} else if !n.Spec.Unschedulable && nodeReady(n) {
			others++
		}
	}
	if !found {
		return fmt.Errorf("node %q not found", a.Name)
	}
	if !*a.Unschedulable {
		r.add(impactInfo, "The node accepts new pods again. Pods running elsewhere do not move back by themselves.")
		return nil
	}
	r.add(impactInfo, "The node accepts no new pods. Pods already on it keep running.")
	if others == 0 {
		r.add(impactDanger, "No other node can take new pods: anything that restarts will stay Pending.")
	}
	return nil
}

// podOwner names the workload a person would recognise: the Deployment rather
// than its ReplicaSet. A pod without an owner is its own.
func podOwner(p *corev1.Pod) (kind, name string) {
	ref := metav1.GetControllerOf(p)
	if ref == nil {
		return "Pod", p.Name
	}
	if hash := p.Labels["pod-template-hash"]; ref.Kind == "ReplicaSet" && hash != "" && strings.HasSuffix(ref.Name, "-"+hash) {
		return "Deployment", strings.TrimSuffix(ref.Name, "-"+hash)
	}
	return ref.Kind, ref.Name
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
