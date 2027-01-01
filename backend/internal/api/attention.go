package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/diagnose"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

const (
	maxAttentionItems = 100
	pendingClaimGrace = 5 * time.Minute
	replicasGrace     = 5 * time.Minute
	failedJobWindow   = 24 * time.Hour
)

// attentionItem is one thing worth looking at, already grouped per workload.
type attentionItem struct {
	Severity  string `json:"severity"`
	Code      string `json:"code"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Pods      int    `json:"pods,omitempty"` // how many pods show the same problem
	Pod       string `json:"pod,omitempty"`  // one of them, to open
}

type attentionReport struct {
	Items []attentionItem `json:"items"`
	// Skipped names what could not be read, so an empty list is not mistaken for "all well".
	Skipped   []string `json:"skipped"`
	Truncated bool     `json:"truncated"`
}

func (s *Server) listAttention(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		cs, err := s.clientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		namespaces := s.policy.AllowedNamespaces(ctx, u, cluster.ID)
		if len(namespaces) == 0 {
			namespaces = []string{metav1.NamespaceAll}
		}
		writeJSON(w, collectAttention(ctx, cs, namespaces, s.auth.HasPermission(u, "nodes:read"), time.Now()))
		return nil
	})
}

func collectAttention(ctx context.Context, cs kubernetes.Interface, namespaces []string, withNodes bool, now time.Time) attentionReport {
	c := &attentionCollector{now: now, report: attentionReport{Items: []attentionItem{}, Skipped: []string{}}}
	if withNodes {
		nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
		if c.readable("nodes", "", err) {
			c.nodes(nodes.Items)
		}
	}
	for _, ns := range namespaces {
		c.namespace(ctx, cs, ns)
	}
	items := c.report.Items
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Severity != b.Severity {
			return a.Severity == diagnose.Critical
		}
		if a.Pods != b.Pods {
			return a.Pods > b.Pods
		}
		return a.Namespace+"/"+a.Name < b.Namespace+"/"+b.Name
	})
	if len(items) > maxAttentionItems {
		c.report.Items, c.report.Truncated = items[:maxAttentionItems], true
	}
	return c.report
}

type attentionCollector struct {
	now    time.Time
	report attentionReport
}

func (c *attentionCollector) add(it attentionItem) { c.report.Items = append(c.report.Items, it) }

func (c *attentionCollector) readable(what, ns string, err error) bool {
	if err == nil {
		return true
	}
	if ns != "" {
		what += " in " + ns
	}
	c.report.Skipped = append(c.report.Skipped, what)
	return false
}

func (c *attentionCollector) namespace(ctx context.Context, cs kubernetes.Interface, ns string) {
	all := metav1.ListOptions{}
	explained := map[string]bool{} // workloads whose pods already tell the story
	claimed := map[string]bool{}   // volume claims that a pod is waiting for
	pods, err := cs.CoreV1().Pods(ns).List(ctx, all)
	if c.readable("pods", ns, err) {
		explained, claimed = c.pods(pods.Items)
	}
	if list, err := cs.AppsV1().Deployments(ns).List(ctx, all); c.readable("deployments", ns, err) {
		for _, d := range list.Items {
			c.deployment(d, explained)
		}
	}
	if list, err := cs.AppsV1().StatefulSets(ns).List(ctx, all); c.readable("statefulsets", ns, err) {
		for _, st := range list.Items {
			c.replicas("StatefulSet", st.ObjectMeta, st.Status.ReadyReplicas, desiredReplicas(st.Spec.Replicas), explained)
		}
	}
	if list, err := cs.AppsV1().DaemonSets(ns).List(ctx, all); c.readable("daemonsets", ns, err) {
		for _, d := range list.Items {
			c.replicas("DaemonSet", d.ObjectMeta, d.Status.NumberReady, d.Status.DesiredNumberScheduled, explained)
		}
	}
	if list, err := cs.BatchV1().Jobs(ns).List(ctx, all); c.readable("jobs", ns, err) {
		for _, j := range list.Items {
			c.job(j)
		}
	}
	if list, err := cs.CoreV1().PersistentVolumeClaims(ns).List(ctx, all); c.readable("volume claims", ns, err) {
		for _, pvc := range list.Items {
			c.claim(pvc, claimed)
		}
	}
}

func workloadKey(kind, ns, name string) string { return kind + "/" + ns + "/" + name }

// pods groups pods with the same problem under the workload that owns them.
func (c *attentionCollector) pods(pods []corev1.Pod) (explained, claimed map[string]bool) {
	explained, claimed = map[string]bool{}, map[string]bool{}
	index := map[string]int{}
	for i := range pods {
		p := &pods[i]
		for _, v := range p.Spec.Volumes {
			if v.PersistentVolumeClaim != nil && p.Status.Phase == corev1.PodPending {
				claimed[p.Namespace+"/"+v.PersistentVolumeClaim.ClaimName] = true
			}
		}
		kind, name := podOwner(p)
		findings := diagnose.Pod(p, nil, c.now)
		if len(findings) == 0 || kind == "Job" && p.Status.Phase == corev1.PodFailed { // the job itself is reported
			continue
		}
		f := findings[0]
		owner := workloadKey(kind, p.Namespace, name)
		explained[owner] = true
		key := owner + "/" + f.Code + "/" + f.Container
		if at, seen := index[key]; seen {
			it := &c.report.Items[at]
			it.Pods++
			if f.Severity == diagnose.Critical {
				it.Severity = f.Severity
			}
			continue
		}
		index[key] = len(c.report.Items)
		c.add(attentionItem{Severity: f.Severity, Code: f.Code, Kind: kind, Namespace: p.Namespace, Name: name,
			Title: f.Title, Detail: f.Explanation, Pods: 1, Pod: p.Name})
	}
	return explained, claimed
}

func (c *attentionCollector) deployment(d appsv1.Deployment, explained map[string]bool) {
	if explained[workloadKey("Deployment", d.Namespace, d.Name)] {
		return
	}
	for _, cond := range d.Status.Conditions {
		stuck := cond.Type == appsv1.DeploymentProgressing && cond.Reason == "ProgressDeadlineExceeded"
		cannotCreate := cond.Type == appsv1.DeploymentReplicaFailure && cond.Status == corev1.ConditionTrue
		if !stuck && !cannotCreate {
			continue
		}
		title := "The last change is stuck"
		if cannotCreate {
			title = "New pods cannot be created"
		}
		c.add(attentionItem{Severity: diagnose.Critical, Code: "StuckRollout", Kind: "Deployment", Namespace: d.Namespace, Name: d.Name,
			Title: title, Detail: trimText(cond.Message, 220)})
		return
	}
	c.replicas("Deployment", d.ObjectMeta, d.Status.ReadyReplicas, desiredReplicas(d.Spec.Replicas), explained)
}

func (c *attentionCollector) replicas(kind string, meta metav1.ObjectMeta, ready, want int32, explained map[string]bool) {
	if ready >= want || explained[workloadKey(kind, meta.Namespace, meta.Name)] || c.now.Sub(meta.CreationTimestamp.Time) < replicasGrace {
		return
	}
	severity := diagnose.Warning
	if ready == 0 {
		severity = diagnose.Critical
	}
	c.add(attentionItem{Severity: severity, Code: "MissingReplicas", Kind: kind, Namespace: meta.Namespace, Name: meta.Name,
		Title: fmt.Sprintf("Only %d of %d pods are ready", ready, want), Detail: "Open it to see its pods and events. A change may still be rolling out."})
}

func (c *attentionCollector) job(j batchv1.Job) {
	for _, cond := range j.Status.Conditions {
		if cond.Type != batchv1.JobFailed || cond.Status != corev1.ConditionTrue || c.now.Sub(cond.LastTransitionTime.Time) > failedJobWindow {
			continue
		}
		c.add(attentionItem{Severity: diagnose.Warning, Code: "JobFailed", Kind: "Job", Namespace: j.Namespace, Name: j.Name,
			Title: "This job failed", Detail: trimText(cond.Message, 220)})
	}
}

func (c *attentionCollector) claim(pvc corev1.PersistentVolumeClaim, claimed map[string]bool) {
	it := attentionItem{Kind: "PersistentVolumeClaim", Namespace: pvc.Namespace, Name: pvc.Name}
	switch {
	case pvc.Status.Phase == corev1.ClaimLost:
		it.Severity, it.Code = diagnose.Critical, "VolumeLost"
		it.Title, it.Detail = "The volume behind this claim is gone", "The data may be lost. Ask an administrator before deleting anything."
	case pvc.Status.Phase == corev1.ClaimPending && claimed[pvc.Namespace+"/"+pvc.Name] && c.now.Sub(pvc.CreationTimestamp.Time) > pendingClaimGrace:
		it.Severity, it.Code = diagnose.Critical, "VolumePending"
		it.Title, it.Detail = "A pod is waiting for this volume", "No storage was assigned to the claim. Check its storage class and the free space."
	default: // a claim no pod uses yet may stay Pending on purpose
		return
	}
	c.add(it)
}

func (c *attentionCollector) nodes(nodes []corev1.Node) {
	for _, n := range nodes {
		it := attentionItem{Kind: "Node", Name: n.Name, Severity: diagnose.Critical}
		if !nodeReady(n) {
			it.Code, it.Title = "NodeNotReady", "This node is not ready"
			it.Detail = "Its pods may be unreachable and will be moved if it stays away. Check that the machine is on and connected."
			c.add(it)
			continue
		}
		for _, cond := range n.Status.Conditions {
			if cond.Status != corev1.ConditionTrue {
				continue
			}
			switch cond.Type {
			case corev1.NodeMemoryPressure, corev1.NodeDiskPressure, corev1.NodePIDPressure:
				it.Code, it.Title = string(cond.Type), "This node is running out of resources"
				it.Detail = fmt.Sprintf("%s: pods may be removed from it. %s", cond.Type, trimText(cond.Message, 160))
				c.add(it)
			}
		}
		if n.Spec.Unschedulable {
			c.add(attentionItem{Kind: "Node", Name: n.Name, Severity: diagnose.Warning, Code: "Cordoned",
				Title: "This node is cordoned", Detail: "It accepts no new pods. Uncordon it when its maintenance is over."})
		}
	}
}
