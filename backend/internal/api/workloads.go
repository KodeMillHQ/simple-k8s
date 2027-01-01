package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/diagnose"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

// maxExplainedProblems limits how many pods get their events read for one workload.
const maxExplainedProblems = 5

func metav1ListOpts() metav1.ListOptions {
	return metav1.ListOptions{}
}

func (s *Server) withClusterClient(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error) {
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	cluster, err := s.clusterByID(r.Context(), cid)
	if err != nil {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	user, groups, err := s.impersonate(r.Context(), u, cid)
	if err != nil {
		http.Error(w, `{"error":"impersonation"}`, http.StatusForbidden)
		return
	}
	imp := k8s.Impersonation{Username: user, Groups: groups}
	if err := fn(r.Context(), cluster, imp); err != nil {
		if errors.Is(err, errHandled) {
			return
		}
		http.Error(w, marshalErr(err), http.StatusBadGateway)
	}
}

func (s *Server) listWorkloads(w http.ResponseWriter, r *http.Request) {
	ns := r.URL.Query().Get("namespace")
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		cs, err := s.k8s.ResolveClientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		summaries := make([]models.WorkloadSummary, 0)
		appendDeploy := func(list *appsv1.DeploymentList) {
			for _, d := range list.Items {
				ready := fmt.Sprintf("%d/%d", d.Status.ReadyReplicas, desiredReplicas(d.Spec.Replicas))
				summaries = append(summaries, models.WorkloadSummary{
					Namespace: d.Namespace,
					Kind:      "Deployment",
					Name:      d.Name,
					Ready:     ready,
					Status:    deploymentStatus(d),
					Age:       age(d.CreationTimestamp),
				})
			}
		}
		if ns != "" {
			dep, err := cs.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
			if err != nil {
				return err
			}
			appendDeploy(dep)
		} else {
			dep, err := cs.AppsV1().Deployments("").List(ctx, metav1.ListOptions{})
			if err != nil {
				return err
			}
			appendDeploy(dep)
		}
		ss, err := cs.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})
		if err == nil {
			for _, st := range ss.Items {
				summaries = append(summaries, models.WorkloadSummary{
					Namespace: st.Namespace,
					Kind:      "StatefulSet",
					Name:      st.Name,
					Ready:     fmt.Sprintf("%d/%d", st.Status.ReadyReplicas, desiredReplicas(st.Spec.Replicas)),
					Status:    "Ready",
					Age:       age(st.CreationTimestamp),
				})
			}
		}
		if ds, err := cs.AppsV1().DaemonSets(ns).List(ctx, metav1.ListOptions{}); err == nil {
			for _, d := range ds.Items {
				desired := d.Status.DesiredNumberScheduled
				summaries = append(summaries, models.WorkloadSummary{
					Namespace: d.Namespace, Kind: "DaemonSet", Name: d.Name,
					Ready:  fmt.Sprintf("%d/%d", d.Status.NumberReady, desired),
					Status: daemonSetStatus(d), Age: age(d.CreationTimestamp),
				})
			}
		}
		if jobs, err := cs.BatchV1().Jobs(ns).List(ctx, metav1.ListOptions{}); err == nil {
			for _, j := range jobs.Items {
				summaries = append(summaries, models.WorkloadSummary{
					Namespace: j.Namespace, Kind: "Job", Name: j.Name,
					Ready:  fmt.Sprintf("%d/%d", j.Status.Succeeded, jobCompletions(j)),
					Status: jobStatus(j), Age: age(j.CreationTimestamp),
				})
			}
		}
		if crons, err := cs.BatchV1().CronJobs(ns).List(ctx, metav1.ListOptions{}); err == nil {
			for _, c := range crons.Items {
				status := "Scheduled"
				if c.Spec.Suspend != nil && *c.Spec.Suspend {
					status = "Suspended"
				}
				summaries = append(summaries, models.WorkloadSummary{
					Namespace: c.Namespace, Kind: "CronJob", Name: c.Name,
					Ready: c.Spec.Schedule, Status: status, Age: age(c.CreationTimestamp),
				})
			}
		}
		writeJSON(w, summaries)
		return nil
	})
}

type WorkloadCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type WorkloadContainer struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

type WorkloadPodRef struct {
	Name    string `json:"name"`
	Phase   string `json:"phase"`
	Ready   string `json:"ready"`
	Node    string `json:"node"`
	Waiting string `json:"waiting,omitempty"`
}

type RolloutRevision struct {
	Name     string `json:"name"`
	Revision string `json:"revision,omitempty"`
	Replicas int32  `json:"replicas"`
	Ready    int32  `json:"ready"`
	Current  bool   `json:"current"`
}

type RolloutView struct {
	State     string            `json:"state"`
	Summary   string            `json:"summary"`
	Revisions []RolloutRevision `json:"revisions"`
}

type WorkloadDetail struct {
	models.WorkloadSummary
	ReplicasDesired     int32               `json:"replicas_desired"`
	ReplicasReady       int32               `json:"replicas_ready"`
	ReplicasUpdated     int32               `json:"replicas_updated"`
	ReplicasAvailable   int32               `json:"replicas_available"`
	ReplicasUnavailable int32               `json:"replicas_unavailable"`
	Strategy            string              `json:"strategy"`
	SelectorLabels      map[string]string   `json:"selector_labels"`
	Containers          []WorkloadContainer `json:"containers"`
	Conditions          []WorkloadCondition `json:"conditions"`
	Pods                []WorkloadPodRef    `json:"pods"`
	Events              []PodEvent          `json:"events"`
	Related             []RelatedObject     `json:"related"`
	Rollout             *RolloutView        `json:"rollout,omitempty"`
	Findings            []WorkloadFinding   `json:"findings"`
	ManagedBy           *managedApp         `json:"managed_by,omitempty"`
}

// WorkloadFinding is a pod problem, with how many of the workload's pods share it.
type WorkloadFinding struct {
	diagnose.Finding
	Pods int    `json:"pods"`
	Pod  string `json:"pod"`
}

type RelatedObject struct {
	Kind           string   `json:"kind"`
	Name           string   `json:"name"`
	Note           string   `json:"note,omitempty"`
	ReadyEndpoints *int     `json:"ready_endpoints,omitempty"`
	EndpointPods   []string `json:"endpoint_pods,omitempty"`
}

func (s *Server) getWorkload(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	ns := chi.URLParam(r, "namespace")
	name := chi.URLParam(r, "name")
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		cs, err := s.k8s.ResolveClientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		var detail WorkloadDetail
		var selector labels.Selector
		var template corev1.PodTemplateSpec
		var deploy *appsv1.Deployment
		var set *appsv1.StatefulSet
		var daemon *appsv1.DaemonSet
		switch kind {
		case "Deployment":
			d, err := cs.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			deploy = d
			detail = deploymentToDetail(*d)
			template = d.Spec.Template
			selector, err = metav1.LabelSelectorAsSelector(d.Spec.Selector)
			if err != nil {
				return err
			}
		case "StatefulSet":
			st, err := cs.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			set = st
			detail = statefulSetToDetail(*st)
			template = st.Spec.Template
			selector, err = metav1.LabelSelectorAsSelector(st.Spec.Selector)
			if err != nil {
				return err
			}
		case "DaemonSet":
			d, err := cs.AppsV1().DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			daemon = d
			detail = daemonSetToDetail(*d)
			template = d.Spec.Template
			selector, err = metav1.LabelSelectorAsSelector(d.Spec.Selector)
			if err != nil {
				return err
			}
		case "Job":
			j, err := cs.BatchV1().Jobs(ns).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			detail = jobToDetail(*j)
			template = j.Spec.Template
			if j.Spec.Selector != nil {
				selector, err = metav1.LabelSelectorAsSelector(j.Spec.Selector)
				if err != nil {
					return err
				}
			}
		case "CronJob":
			c, err := cs.BatchV1().CronJobs(ns).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			detail = cronJobToDetail(*c)
			template = c.Spec.JobTemplate.Spec.Template
			if c.Spec.JobTemplate.Spec.Selector != nil {
				selector, err = metav1.LabelSelectorAsSelector(c.Spec.JobTemplate.Spec.Selector)
				if err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("unsupported workload kind %q", kind)
		}
		if selector != nil {
			podList, err := cs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
			if err == nil {
				for _, p := range podList.Items {
					detail.Pods = append(detail.Pods, podRefFromPod(p))
				}
				detail.Findings = workloadFindings(ctx, cs, ns, podList.Items)
			}
		}
		evList, err := cs.CoreV1().Events(ns).List(ctx, metav1.ListOptions{
			FieldSelector: fmt.Sprintf("involvedObject.name=%s,involvedObject.kind=%s", name, kind),
		})
		if err == nil {
			for _, e := range evList.Items {
				detail.Events = append(detail.Events, PodEvent{
					Type:      e.Type,
					Reason:    e.Reason,
					Message:   e.Message,
					Count:     e.Count,
					FirstSeen: formatTime(e.FirstTimestamp),
					LastSeen:  formatTime(e.LastTimestamp),
				})
			}
		}
		detail.Related = relatedObjects(ctx, cs, ns, template)
		detail.Related = attachServiceEndpoints(ctx, cs, ns, detail.Related)
		if dc, _, err := s.k8s.DynamicClient(ctx, cluster.ContextName, imp); err == nil {
			detail.Related = appendHTTPRoutes(ctx, dc, ns, detail.Related)
		}
		var meta metav1.ObjectMeta
		switch {
		case deploy != nil:
			meta = deploy.ObjectMeta
		case set != nil:
			meta = set.ObjectMeta
		case daemon != nil:
			meta = daemon.ObjectMeta
		}
		if app, ok := s.managingApp(meta); ok {
			detail.ManagedBy = &app
		}
		detail.Rollout = workloadRollout(ctx, cs, deploy, set, daemon, detail.Pods)
		normalizeWorkloadDetail(&detail)
		writeJSON(w, detail)
		return nil
	})
}

// workloadFindings explains the pods of one workload, each distinct problem once.
func workloadFindings(ctx context.Context, cs kubernetes.Interface, ns string, pods []corev1.Pod) []WorkloadFinding {
	out := []WorkloadFinding{}
	index := map[string]int{}
	now := time.Now()
	for i := range pods {
		p := &pods[i]
		if len(diagnose.Pod(p, nil, now)) == 0 {
			continue // healthy: do not spend a request on its events
		}
		var events []corev1.Event
		if len(out) < maxExplainedProblems {
			if list, err := cs.CoreV1().Events(ns).List(ctx, metav1.ListOptions{FieldSelector: "involvedObject.kind=Pod,involvedObject.name=" + p.Name}); err == nil {
				events = list.Items
			}
		}
		for _, f := range diagnose.Pod(p, events, now) {
			key := f.Code + "/" + f.Container
			if at, seen := index[key]; seen {
				out[at].Pods++
				continue
			}
			index[key] = len(out)
			out = append(out, WorkloadFinding{Finding: f, Pods: 1, Pod: p.Name})
		}
	}
	return out
}

func deploymentToDetail(d appsv1.Deployment) WorkloadDetail {
	summary := models.WorkloadSummary{
		Namespace: d.Namespace,
		Kind:      "Deployment",
		Name:      d.Name,
		Ready:     fmt.Sprintf("%d/%d", d.Status.ReadyReplicas, desiredReplicas(d.Spec.Replicas)),
		Status:    deploymentStatus(d),
		Age:       age(d.CreationTimestamp),
	}
	strategy := string(appsv1.RollingUpdateDeploymentStrategyType)
	if d.Spec.Strategy.Type != "" {
		strategy = string(d.Spec.Strategy.Type)
		if d.Spec.Strategy.RollingUpdate != nil {
			maxSurge := "default"
			maxUnavail := "default"
			if d.Spec.Strategy.RollingUpdate.MaxSurge != nil {
				maxSurge = d.Spec.Strategy.RollingUpdate.MaxSurge.String()
			}
			if d.Spec.Strategy.RollingUpdate.MaxUnavailable != nil {
				maxUnavail = d.Spec.Strategy.RollingUpdate.MaxUnavailable.String()
			}
			strategy += fmt.Sprintf(" (maxSurge %s, maxUnavailable %s)", maxSurge, maxUnavail)
		}
	}
	detail := WorkloadDetail{
		WorkloadSummary:     summary,
		ReplicasDesired:     desiredReplicas(d.Spec.Replicas),
		ReplicasReady:       d.Status.ReadyReplicas,
		ReplicasUpdated:     d.Status.UpdatedReplicas,
		ReplicasAvailable:   d.Status.AvailableReplicas,
		ReplicasUnavailable: d.Status.UnavailableReplicas,
		Strategy:            strategy,
		SelectorLabels:      d.Spec.Selector.MatchLabels,
	}
	if detail.SelectorLabels == nil {
		detail.SelectorLabels = map[string]string{}
	}
	for _, c := range d.Spec.Template.Spec.Containers {
		detail.Containers = append(detail.Containers, WorkloadContainer{Name: c.Name, Image: c.Image})
	}
	for _, c := range d.Spec.Template.Spec.InitContainers {
		detail.Containers = append(detail.Containers, WorkloadContainer{Name: c.Name + " (init)", Image: c.Image})
	}
	for _, c := range d.Status.Conditions {
		detail.Conditions = append(detail.Conditions, WorkloadCondition{
			Type:    string(c.Type),
			Status:  string(c.Status),
			Reason:  c.Reason,
			Message: c.Message,
		})
	}
	return detail
}

func statefulSetToDetail(st appsv1.StatefulSet) WorkloadDetail {
	status := "Ready"
	if st.Status.ReadyReplicas < desiredReplicas(st.Spec.Replicas) {
		status = "Progressing"
	}
	summary := models.WorkloadSummary{
		Namespace: st.Namespace,
		Kind:      "StatefulSet",
		Name:      st.Name,
		Ready:     fmt.Sprintf("%d/%d", st.Status.ReadyReplicas, desiredReplicas(st.Spec.Replicas)),
		Status:    status,
		Age:       age(st.CreationTimestamp),
	}
	detail := WorkloadDetail{
		WorkloadSummary:   summary,
		ReplicasDesired:   desiredReplicas(st.Spec.Replicas),
		ReplicasReady:     st.Status.ReadyReplicas,
		ReplicasUpdated:   st.Status.UpdatedReplicas,
		ReplicasAvailable: st.Status.ReadyReplicas,
		Strategy:          string(st.Spec.UpdateStrategy.Type),
		SelectorLabels:    st.Spec.Selector.MatchLabels,
	}
	if detail.SelectorLabels == nil {
		detail.SelectorLabels = map[string]string{}
	}
	for _, c := range st.Spec.Template.Spec.Containers {
		detail.Containers = append(detail.Containers, WorkloadContainer{Name: c.Name, Image: c.Image})
	}
	for _, c := range st.Status.Conditions {
		detail.Conditions = append(detail.Conditions, WorkloadCondition{
			Type:    string(c.Type),
			Status:  string(c.Status),
			Reason:  c.Reason,
			Message: c.Message,
		})
	}
	return detail
}

func podRefFromPod(p corev1.Pod) WorkloadPodRef {
	ready, total := 0, len(p.Spec.Containers)
	for _, st := range p.Status.ContainerStatuses {
		if st.Ready {
			ready++
		}
	}
	return WorkloadPodRef{
		Name:    p.Name,
		Phase:   diagnose.PodStatus(&p),
		Ready:   fmt.Sprintf("%d/%d", ready, total),
		Node:    p.Spec.NodeName,
		Waiting: podWaiting(p),
	}
}

func podWaiting(p corev1.Pod) string {
	statuses := append([]corev1.ContainerStatus{}, p.Status.InitContainerStatuses...)
	statuses = append(statuses, p.Status.ContainerStatuses...)
	for _, st := range statuses {
		if st.State.Waiting == nil || st.State.Waiting.Reason == "" {
			continue
		}
		text := st.Name + " " + st.State.Waiting.Reason
		if st.State.Waiting.Message != "" {
			text += ": " + trimText(st.State.Waiting.Message, 160)
		}
		return text
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Reason != "" {
			text := c.Reason
			if c.Message != "" {
				text += ": " + trimText(c.Message, 160)
			}
			return text
		}
	}
	return ""
}

func trimText(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func normalizeWorkloadDetail(d *WorkloadDetail) {
	if d.SelectorLabels == nil {
		d.SelectorLabels = map[string]string{}
	}
	if d.Containers == nil {
		d.Containers = []WorkloadContainer{}
	}
	if d.Conditions == nil {
		d.Conditions = []WorkloadCondition{}
	}
	if d.Pods == nil {
		d.Pods = []WorkloadPodRef{}
	}
	if d.Events == nil {
		d.Events = []PodEvent{}
	}
	if d.Findings == nil {
		d.Findings = []WorkloadFinding{}
	}
	if d.Related == nil {
		d.Related = []RelatedObject{}
	}
	if d.Rollout != nil && d.Rollout.Revisions == nil {
		d.Rollout.Revisions = []RolloutRevision{}
	}
}

func desiredReplicas(r *int32) int32 {
	if r == nil {
		return 1
	}
	return *r
}

func deploymentStatus(d appsv1.Deployment) string {
	if d.Status.UnavailableReplicas > 0 {
		return "Degraded"
	}
	if d.Status.ReadyReplicas == desiredReplicas(d.Spec.Replicas) {
		return "Healthy"
	}
	return "Progressing"
}

func age(t metav1.Time) string {
	d := time.Since(t.Time)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func daemonSetStatus(d appsv1.DaemonSet) string {
	if d.Status.NumberUnavailable > 0 {
		return "Degraded"
	}
	if d.Status.NumberReady == d.Status.DesiredNumberScheduled {
		return "Healthy"
	}
	return "Progressing"
}

func jobCompletions(j batchv1.Job) int32 {
	if j.Spec.Completions == nil {
		return 1
	}
	return *j.Spec.Completions
}

func jobStatus(j batchv1.Job) string {
	for _, c := range j.Status.Conditions {
		if c.Status == corev1.ConditionTrue && c.Type == batchv1.JobFailed {
			return "Failed"
		}
		if c.Status == corev1.ConditionTrue && c.Type == batchv1.JobComplete {
			return "Complete"
		}
	}
	return "Running"
}

func daemonSetToDetail(d appsv1.DaemonSet) WorkloadDetail {
	detail := WorkloadDetail{
		WorkloadSummary: models.WorkloadSummary{
			Namespace: d.Namespace, Kind: "DaemonSet", Name: d.Name,
			Ready:  fmt.Sprintf("%d/%d", d.Status.NumberReady, d.Status.DesiredNumberScheduled),
			Status: daemonSetStatus(d), Age: age(d.CreationTimestamp),
		},
		ReplicasDesired:     d.Status.DesiredNumberScheduled,
		ReplicasReady:       d.Status.NumberReady,
		ReplicasUpdated:     d.Status.UpdatedNumberScheduled,
		ReplicasUnavailable: d.Status.NumberUnavailable,
		Strategy:            string(d.Spec.UpdateStrategy.Type),
		SelectorLabels:      d.Spec.Selector.MatchLabels,
	}
	fillTemplate(&detail, d.Spec.Template)
	return detail
}

func jobToDetail(j batchv1.Job) WorkloadDetail {
	detail := WorkloadDetail{
		WorkloadSummary: models.WorkloadSummary{
			Namespace: j.Namespace, Kind: "Job", Name: j.Name,
			Ready:  fmt.Sprintf("%d/%d", j.Status.Succeeded, jobCompletions(j)),
			Status: jobStatus(j), Age: age(j.CreationTimestamp),
		},
		ReplicasDesired: jobCompletions(j),
		ReplicasReady:   j.Status.Succeeded,
		Strategy:        "Job",
	}
	if j.Spec.Selector != nil {
		detail.SelectorLabels = j.Spec.Selector.MatchLabels
	}
	fillTemplate(&detail, j.Spec.Template)
	return detail
}

func cronJobToDetail(c batchv1.CronJob) WorkloadDetail {
	status := "Scheduled"
	if c.Spec.Suspend != nil && *c.Spec.Suspend {
		status = "Suspended"
	}
	detail := WorkloadDetail{
		WorkloadSummary: models.WorkloadSummary{
			Namespace: c.Namespace, Kind: "CronJob", Name: c.Name,
			Ready: c.Spec.Schedule, Status: status, Age: age(c.CreationTimestamp),
		},
		Strategy: c.Spec.Schedule,
	}
	fillTemplate(&detail, c.Spec.JobTemplate.Spec.Template)
	return detail
}

func fillTemplate(d *WorkloadDetail, t corev1.PodTemplateSpec) {
	if d.SelectorLabels == nil {
		d.SelectorLabels = map[string]string{}
	}
	for _, c := range t.Spec.Containers {
		d.Containers = append(d.Containers, WorkloadContainer{Name: c.Name, Image: c.Image})
	}
}

func workloadRollout(ctx context.Context, cs kubernetes.Interface, deploy *appsv1.Deployment, set *appsv1.StatefulSet, daemon *appsv1.DaemonSet, pods []WorkloadPodRef) *RolloutView {
	switch {
	case deploy != nil:
		return deploymentRollout(ctx, cs, deploy, pods)
	case set != nil:
		return statefulSetRollout(set, pods)
	case daemon != nil:
		return daemonSetRollout(daemon, pods)
	default:
		return nil
	}
}

func deploymentRollout(ctx context.Context, cs kubernetes.Interface, d *appsv1.Deployment, pods []WorkloadPodRef) *RolloutView {
	desired := desiredReplicas(d.Spec.Replicas)
	currentRev := d.Annotations["deployment.kubernetes.io/revision"]
	var revisions []RolloutRevision
	var stillServing []string
	if selector, err := metav1.LabelSelectorAsSelector(d.Spec.Selector); err == nil {
		if list, err := cs.AppsV1().ReplicaSets(d.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()}); err == nil {
			for i := range list.Items {
				rs := &list.Items[i]
				if !ownedBy(rs, "Deployment", d.Name) {
					continue
				}
				rev := rs.Annotations["deployment.kubernetes.io/revision"]
				current := currentRev != "" && rev == currentRev
				replicas := int32(0)
				if rs.Spec.Replicas != nil {
					replicas = *rs.Spec.Replicas
				}
				if !current && (replicas > 0 || rs.Status.ReadyReplicas > 0) {
					stillServing = append(stillServing, fmt.Sprintf("%s has %d ready", rs.Name, rs.Status.ReadyReplicas))
				}
				if !current && replicas == 0 && rs.Status.Replicas == 0 {
					continue
				}
				revisions = append(revisions, RolloutRevision{
					Name: rs.Name, Revision: rev, Replicas: replicas, Ready: rs.Status.ReadyReplicas, Current: current,
				})
			}
		}
	}
	sort.Slice(revisions, func(i, j int) bool {
		if revisions[i].Current != revisions[j].Current {
			return revisions[i].Current
		}
		return revisionNumber(revisions[i].Revision) > revisionNumber(revisions[j].Revision)
	})
	state := "Complete"
	summary := fmt.Sprintf("%d of %d updated", d.Status.UpdatedReplicas, desired)
	if desired == 0 {
		summary = "Scaled to 0"
	}
	var stuckReason, stuckMessage string
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Reason == "ProgressDeadlineExceeded" {
			state = "Stuck"
			stuckReason, stuckMessage = c.Reason, c.Message
		}
		if c.Type == appsv1.DeploymentReplicaFailure && c.Status == corev1.ConditionTrue {
			state = "Stuck"
			stuckReason, stuckMessage = c.Reason, c.Message
		}
	}
	if state != "Stuck" && (d.Status.UpdatedReplicas < desired || d.Status.ReadyReplicas < desired || d.Status.AvailableReplicas < desired || len(stillServing) > 0) {
		state = "Progressing"
	}
	if len(stillServing) > 0 {
		summary += ". Still serving from " + strings.Join(stillServing, "; ")
	}
	if state == "Stuck" && stuckReason != "" {
		summary += ". " + stuckReason
		if stuckMessage != "" {
			summary += " — " + trimText(stuckMessage, 220)
		}
	}
	return finishRollout(state, summary, revisions, pods)
}

func statefulSetRollout(st *appsv1.StatefulSet, pods []WorkloadPodRef) *RolloutView {
	desired := desiredReplicas(st.Spec.Replicas)
	state := "Complete"
	if st.Status.CurrentRevision != st.Status.UpdateRevision || st.Status.UpdatedReplicas < desired || st.Status.ReadyReplicas < desired {
		state = "Progressing"
	}
	summary := fmt.Sprintf("%d of %d updated", st.Status.UpdatedReplicas, desired)
	if desired == 0 {
		summary = "Scaled to 0"
		state = "Complete"
	}
	var revisions []RolloutRevision
	if st.Status.UpdateRevision != "" && st.Status.UpdateRevision == st.Status.CurrentRevision {
		revisions = append(revisions, RolloutRevision{
			Name: "current", Revision: st.Status.UpdateRevision, Replicas: desired, Ready: st.Status.ReadyReplicas, Current: true,
		})
	} else {
		if st.Status.UpdateRevision != "" {
			revisions = append(revisions, RolloutRevision{
				Name: "update", Revision: st.Status.UpdateRevision, Replicas: st.Status.UpdatedReplicas, Ready: -1, Current: true,
			})
		}
		if st.Status.CurrentRevision != "" && st.Status.CurrentRevision != st.Status.UpdateRevision {
			revisions = append(revisions, RolloutRevision{
				Name: "previous", Revision: st.Status.CurrentRevision, Replicas: st.Status.CurrentReplicas, Ready: -1, Current: false,
			})
			summary += ". Previous revision still has pods"
		}
	}
	return finishRollout(state, summary, revisions, pods)
}

func daemonSetRollout(d *appsv1.DaemonSet, pods []WorkloadPodRef) *RolloutView {
	desired := d.Status.DesiredNumberScheduled
	state := "Complete"
	if d.Status.UpdatedNumberScheduled < desired || d.Status.NumberUnavailable > 0 {
		state = "Progressing"
	}
	summary := fmt.Sprintf("%d of %d updated", d.Status.UpdatedNumberScheduled, desired)
	if d.Status.NumberUnavailable > 0 {
		summary += fmt.Sprintf(". %d unavailable", d.Status.NumberUnavailable)
	}
	for _, c := range d.Status.Conditions {
		if c.Status == corev1.ConditionFalse && c.Message != "" {
			summary += ". " + trimText(c.Message, 220)
		}
	}
	return finishRollout(state, summary, nil, pods)
}

func finishRollout(state, summary string, revisions []RolloutRevision, pods []WorkloadPodRef) *RolloutView {
	if block := podBlocker(pods); block != "" && state != "Complete" {
		state = "Stuck"
		summary += ". " + block
	}
	if revisions == nil {
		revisions = []RolloutRevision{}
	}
	return &RolloutView{State: state, Summary: summary, Revisions: revisions}
}

func podBlocker(pods []WorkloadPodRef) string {
	counts := map[string]int{}
	var order []string
	for _, p := range pods {
		reason := hardBlockReason(p.Waiting)
		if reason == "" {
			continue
		}
		if counts[reason] == 0 {
			order = append(order, reason)
		}
		counts[reason]++
	}
	if len(order) == 0 {
		return ""
	}
	reason := order[0]
	if counts[reason] > 1 {
		return fmt.Sprintf("%s (%d pods)", reason, counts[reason])
	}
	return reason
}

func hardBlockReason(waiting string) string {
	for _, reason := range []string{
		"ImagePullBackOff", "ErrImagePull", "CrashLoopBackOff", "CreateContainerConfigError",
		"CreateContainerError", "RunContainerError", "InvalidImageName", "Unschedulable", "FailedScheduling",
	} {
		if strings.Contains(waiting, reason) {
			return waiting
		}
	}
	return ""
}

func revisionNumber(rev string) int {
	n, _ := strconv.Atoi(rev)
	return n
}

func ownedBy(obj metav1.Object, kind, name string) bool {
	for _, ref := range obj.GetOwnerReferences() {
		if ref.Kind == kind && ref.Name == name {
			return true
		}
	}
	return false
}

func attachServiceEndpoints(ctx context.Context, cs kubernetes.Interface, ns string, related []RelatedObject) []RelatedObject {
	for i := range related {
		if related[i].Kind != "Service" {
			continue
		}
		ready, pods, err := serviceReadyEndpoints(ctx, cs, ns, related[i].Name)
		if err != nil {
			continue
		}
		related[i].ReadyEndpoints = &ready
		related[i].EndpointPods = pods
	}
	return related
}

func serviceReadyEndpoints(ctx context.Context, cs kubernetes.Interface, ns, name string) (int, []string, error) {
	selector := labels.Set{"kubernetes.io/service-name": name}.AsSelector().String()
	slices, slicesErr := cs.DiscoveryV1().EndpointSlices(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if slicesErr == nil && len(slices.Items) > 0 {
		ready, pods := readyFromSlices(slices.Items)
		return ready, pods, nil
	}
	ep, err := cs.CoreV1().Endpoints(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if slicesErr != nil {
			err = slicesErr
		}
		return 0, nil, err
	}
	ready := 0
	seen := map[string]bool{}
	var pods []string
	for _, subset := range ep.Subsets {
		for _, addr := range subset.Addresses {
			if addr.TargetRef != nil && addr.TargetRef.Kind == "Pod" && addr.TargetRef.Name != "" {
				if seen[addr.TargetRef.Name] {
					continue
				}
				seen[addr.TargetRef.Name] = true
				pods = append(pods, addr.TargetRef.Name)
			}
			ready++
		}
	}
	return ready, pods, nil
}

func readyFromSlices(items []discoveryv1.EndpointSlice) (int, []string) {
	ready := 0
	seen := map[string]bool{}
	var pods []string
	for _, slice := range items {
		for _, ep := range slice.Endpoints {
			if ep.Conditions.Ready == nil || !*ep.Conditions.Ready {
				continue
			}
			if ep.TargetRef != nil && ep.TargetRef.Kind == "Pod" && ep.TargetRef.Name != "" {
				if seen[ep.TargetRef.Name] {
					continue
				}
				seen[ep.TargetRef.Name] = true
				pods = append(pods, ep.TargetRef.Name)
			}
			ready++
		}
	}
	return ready, pods
}

func relatedObjects(ctx context.Context, cs kubernetes.Interface, ns string, template corev1.PodTemplateSpec) []RelatedObject {
	var out []RelatedObject
	seen := map[string]bool{}
	add := func(kind, name, note string) {
		if name == "" {
			return
		}
		key := kind + "/" + name
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, RelatedObject{Kind: kind, Name: name, Note: note})
	}
	podLabels := template.Labels
	if svcs, err := cs.CoreV1().Services(ns).List(ctx, metav1.ListOptions{}); err == nil {
		for _, svc := range svcs.Items {
			if len(svc.Spec.Selector) == 0 || !selectorMatches(svc.Spec.Selector, podLabels) {
				continue
			}
			add("Service", svc.Name, fmt.Sprintf("%d port(s)", len(svc.Spec.Ports)))
		}
	}
	if ings, err := cs.NetworkingV1().Ingresses(ns).List(ctx, metav1.ListOptions{}); err == nil {
		for _, ing := range ings.Items {
			for _, rule := range ing.Spec.Rules {
				if rule.HTTP == nil {
					continue
				}
				for _, p := range rule.HTTP.Paths {
					if p.Backend.Service == nil {
						continue
					}
					if seen["Service/"+p.Backend.Service.Name] {
						add("Ingress", ing.Name, rule.Host)
					}
				}
			}
		}
	}
	for _, c := range template.Spec.Containers {
		for _, env := range c.Env {
			if env.ValueFrom == nil {
				continue
			}
			if env.ValueFrom.ConfigMapKeyRef != nil {
				add("ConfigMap", env.ValueFrom.ConfigMapKeyRef.Name, "key "+env.ValueFrom.ConfigMapKeyRef.Key)
			}
			if env.ValueFrom.SecretKeyRef != nil {
				add("Secret", env.ValueFrom.SecretKeyRef.Name, "key "+env.ValueFrom.SecretKeyRef.Key)
			}
		}
		for _, from := range c.EnvFrom {
			if from.ConfigMapRef != nil {
				add("ConfigMap", from.ConfigMapRef.Name, "envFrom")
			}
			if from.SecretRef != nil {
				add("Secret", from.SecretRef.Name, "envFrom")
			}
		}
	}
	for _, v := range template.Spec.Volumes {
		if v.ConfigMap != nil {
			add("ConfigMap", v.ConfigMap.Name, "volume")
		}
		if v.Secret != nil {
			add("Secret", v.Secret.SecretName, "volume")
		}
	}
	if out == nil {
		return []RelatedObject{}
	}
	return out
}

func appendHTTPRoutes(ctx context.Context, dc dynamic.Interface, ns string, related []RelatedObject) []RelatedObject {
	services := map[string]bool{}
	for _, item := range related {
		if item.Kind == "Service" {
			services[item.Name] = true
		}
	}
	if len(services) == 0 {
		return related
	}
	gvr := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	list, err := dc.Resource(gvr).Namespace(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return related
	}
	seen := map[string]bool{}
	for _, item := range list.Items {
		rules, _, _ := unstructured.NestedSlice(item.Object, "spec", "rules")
		matched := false
		for _, rule := range rules {
			rm, ok := rule.(map[string]any)
			if !ok {
				continue
			}
			refs, _, _ := unstructured.NestedSlice(rm, "backendRefs")
			for _, ref := range refs {
				fm, ok := ref.(map[string]any)
				if !ok {
					continue
				}
				name, _, _ := unstructured.NestedString(fm, "name")
				if services[name] {
					matched = true
				}
			}
		}
		if matched && !seen[item.GetName()] {
			seen[item.GetName()] = true
			related = append(related, RelatedObject{Kind: "HTTPRoute", Name: item.GetName(), Note: "gateway route"})
		}
	}
	return related
}

func selectorMatches(selector, podLabels map[string]string) bool {
	for k, v := range selector {
		if podLabels[k] != v {
			return false
		}
	}
	return true
}

func (s *Server) listNodes(w http.ResponseWriter, r *http.Request) {
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		cs, err := s.k8s.ResolveClientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		list, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		type nodeRow struct {
			Name        string `json:"name"`
			Ready       bool   `json:"ready"`
			Roles       string `json:"roles"`
			Version     string `json:"version"`
			CPU         string `json:"cpu"`
			Memory      string `json:"memory"`
			Pods        string `json:"pods"`
			Schedulable bool   `json:"schedulable"`
		}
		out := make([]nodeRow, 0, len(list.Items))
		for _, n := range list.Items {
			out = append(out, nodeRow{
				Name:        n.Name,
				Ready:       nodeReady(n),
				Roles:       nodeRoles(n.Labels),
				Version:     n.Status.NodeInfo.KubeletVersion,
				CPU:         n.Status.Allocatable.Cpu().String(),
				Memory:      formatBinarySize(n.Status.Allocatable.Memory().Value()),
				Pods:        n.Status.Allocatable.Pods().String(),
				Schedulable: !n.Spec.Unschedulable,
			})
		}
		writeJSON(w, out)
		return nil
	})
}

func (s *Server) getNode(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		cs, err := s.k8s.ResolveClientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		node, err := cs.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		detail := nodeToDetail(*node)
		pods, err := cs.CoreV1().Pods("").List(ctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + name})
		if err != nil {
			return err
		}
		for _, p := range pods.Items {
			ready, total := 0, len(p.Spec.Containers)
			for _, st := range p.Status.ContainerStatuses {
				if st.Ready {
					ready++
				}
			}
			detail.Pods = append(detail.Pods, nodePod{
				Namespace: p.Namespace,
				Name:      p.Name,
				Phase:     diagnose.PodStatus(&p),
				Ready:     fmt.Sprintf("%d/%d", ready, total),
				Age:       age(p.CreationTimestamp),
			})
		}
		sort.Slice(detail.Pods, func(i, j int) bool {
			if detail.Pods[i].Namespace == detail.Pods[j].Namespace {
				return detail.Pods[i].Name < detail.Pods[j].Name
			}
			return detail.Pods[i].Namespace < detail.Pods[j].Namespace
		})
		writeJSON(w, detail)
		return nil
	})
}

type nodeResourceSet struct {
	CPU              string `json:"cpu"`
	Memory           string `json:"memory"`
	Pods             string `json:"pods"`
	EphemeralStorage string `json:"ephemeral_storage"`
}

type nodeCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type nodeTaint struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Effect string `json:"effect"`
}

type nodeAddress struct {
	Type    string `json:"type"`
	Address string `json:"address"`
}

type nodePod struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Phase     string `json:"phase"`
	Ready     string `json:"ready"`
	Age       string `json:"age"`
}

type nodeDetail struct {
	Name        string            `json:"name"`
	Ready       bool              `json:"ready"`
	Schedulable bool              `json:"schedulable"`
	Roles       string            `json:"roles"`
	Version     string            `json:"version"`
	OS          string            `json:"os"`
	Arch        string            `json:"arch"`
	Kernel      string            `json:"kernel"`
	Runtime     string            `json:"runtime"`
	Addresses   []nodeAddress     `json:"addresses"`
	Capacity    nodeResourceSet   `json:"capacity"`
	Allocatable nodeResourceSet   `json:"allocatable"`
	Conditions  []nodeCondition   `json:"conditions"`
	Taints      []nodeTaint       `json:"taints"`
	Labels      map[string]string `json:"labels"`
	Pods        []nodePod         `json:"pods"`
}

func nodeToDetail(n corev1.Node) nodeDetail {
	detail := nodeDetail{
		Name:        n.Name,
		Ready:       nodeReady(n),
		Schedulable: !n.Spec.Unschedulable,
		Roles:       nodeRoles(n.Labels),
		Version:     n.Status.NodeInfo.KubeletVersion,
		OS:          n.Status.NodeInfo.OSImage,
		Arch:        n.Status.NodeInfo.Architecture,
		Kernel:      n.Status.NodeInfo.KernelVersion,
		Runtime:     n.Status.NodeInfo.ContainerRuntimeVersion,
		Addresses:   []nodeAddress{},
		Conditions:  []nodeCondition{},
		Taints:      []nodeTaint{},
		Labels:      map[string]string{},
		Pods:        []nodePod{},
		Capacity:    resourceSet(n.Status.Capacity),
		Allocatable: resourceSet(n.Status.Allocatable),
	}
	for _, addr := range n.Status.Addresses {
		detail.Addresses = append(detail.Addresses, nodeAddress{Type: string(addr.Type), Address: addr.Address})
	}
	for _, c := range n.Status.Conditions {
		detail.Conditions = append(detail.Conditions, nodeCondition{
			Type: string(c.Type), Status: string(c.Status), Reason: c.Reason, Message: c.Message,
		})
	}
	for _, t := range n.Spec.Taints {
		detail.Taints = append(detail.Taints, nodeTaint{Key: t.Key, Value: t.Value, Effect: string(t.Effect)})
	}
	for k, v := range n.Labels {
		detail.Labels[k] = v
	}
	return detail
}

func nodeReady(n corev1.Node) bool {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

func nodeRoles(labels map[string]string) string {
	const prefix = "node-role.kubernetes.io/"
	roles := []string{}
	for key := range labels {
		if strings.HasPrefix(key, prefix) && len(key) > len(prefix) {
			roles = append(roles, key[len(prefix):])
		}
	}
	sort.Strings(roles)
	if len(roles) == 0 {
		return "worker"
	}
	return strings.Join(roles, ", ")
}

func resourceSet(list corev1.ResourceList) nodeResourceSet {
	return nodeResourceSet{
		CPU:              quantity(list, corev1.ResourceCPU),
		Memory:           quantity(list, corev1.ResourceMemory),
		Pods:             quantity(list, corev1.ResourcePods),
		EphemeralStorage: quantity(list, corev1.ResourceEphemeralStorage),
	}
}

func quantity(list corev1.ResourceList, name corev1.ResourceName) string {
	q, ok := list[name]
	if !ok {
		return "—"
	}
	switch name {
	case corev1.ResourceMemory, corev1.ResourceEphemeralStorage:
		return formatBinarySize(q.Value())
	default:
		return q.String()
	}
}

// formatBinarySize prints a byte count as Mi or Gi. Values of 1 Gi and up use Gi.
func formatBinarySize(bytes int64) string {
	if bytes < 0 {
		bytes = 0
	}
	const gi = 1024 * 1024 * 1024
	const mi = 1024 * 1024
	if bytes >= gi {
		return trimSize(float64(bytes)/float64(gi)) + " Gi"
	}
	return trimSize(float64(bytes)/float64(mi)) + " Mi"
}

func trimSize(v float64) string {
	digits := 1
	if v < 1 {
		digits = 3
	} else if v < 10 {
		digits = 2
	}
	s := strconv.FormatFloat(v, 'f', digits, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}
