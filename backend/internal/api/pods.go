package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/diagnose"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

type PodSummary struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Ready     string `json:"ready"`
	Restarts  int32  `json:"restarts"`
	Node      string `json:"node"`
	PodIP     string `json:"pod_ip"`
	Owner     string `json:"owner"`
	Age       string `json:"age"`
}

type PodContainerStatus struct {
	Name            string `json:"name"`
	Image           string `json:"image"`
	Ready           bool   `json:"ready"`
	RestartCount    int32  `json:"restart_count"`
	State           string `json:"state"`
	LastTermination string `json:"last_termination,omitempty"`
}

type PodCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type PodEvent struct {
	Type      string `json:"type"`
	Reason    string `json:"reason"`
	Message   string `json:"message"`
	Count     int32  `json:"count"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
}

type PodDetail struct {
	PodSummary
	QOS            string               `json:"qos_class"`
	ServiceAccount string               `json:"service_account"`
	Labels         map[string]string    `json:"labels"`
	Containers     []PodContainerStatus `json:"containers"`
	InitContainers []PodContainerStatus `json:"init_containers"`
	Conditions     []PodCondition       `json:"conditions"`
	Events         []PodEvent           `json:"events"`
	Findings       []diagnose.Finding   `json:"findings"`
}

func (s *Server) clusterScope(w http.ResponseWriter, r *http.Request) {
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	names := s.policy.AllowedNamespaces(r.Context(), u, cid)
	if names == nil {
		names = []string{}
	}
	writeJSON(w, map[string]any{"allowed_namespaces": names})
}

func (s *Server) podLogs(w http.ResponseWriter, r *http.Request) {
	ns := chi.URLParam(r, "namespace")
	name := chi.URLParam(r, "name")
	container := r.URL.Query().Get("container")
	previous := r.URL.Query().Get("previous") == "true"
	tail := int64(400)
	if n, err := strconv.ParseInt(r.URL.Query().Get("tail"), 10, 64); err == nil && n > 0 && n <= 2000 {
		tail = n
	}
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		cs, err := s.k8s.ResolveClientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		req := cs.CoreV1().Pods(ns).GetLogs(name, &corev1.PodLogOptions{
			Container: container,
			Previous:  previous,
			TailLines: &tail,
		})
		stream, err := req.Stream(ctx)
		if err != nil {
			return err
		}
		defer stream.Close()
		buf, err := io.ReadAll(io.LimitReader(stream, 512*1024))
		if err != nil {
			return err
		}
		writeJSON(w, map[string]string{"logs": string(buf)})
		return nil
	})
}

func (s *Server) listPods(w http.ResponseWriter, r *http.Request) {
	ns := r.URL.Query().Get("namespace")
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		cs, err := s.k8s.ResolveClientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		opts := metav1.ListOptions{}
		list, err := cs.CoreV1().Pods(ns).List(ctx, opts)
		if err != nil {
			return err
		}
		out := make([]PodSummary, 0, len(list.Items))
		for _, p := range list.Items {
			out = append(out, podToSummary(p))
		}
		writeJSON(w, out)
		return nil
	})
}

func (s *Server) getPod(w http.ResponseWriter, r *http.Request) {
	ns := chi.URLParam(r, "namespace")
	name := chi.URLParam(r, "name")
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		cs, err := s.k8s.ResolveClientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		p, err := cs.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		detail := podToDetail(*p)
		var events []corev1.Event
		evList, err := cs.CoreV1().Events(ns).List(ctx, metav1.ListOptions{
			FieldSelector: fmt.Sprintf("involvedObject.name=%s,involvedObject.kind=Pod", name),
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
			events = evList.Items
		}
		detail.Findings = diagnose.Pod(p, events, time.Now())
		normalizePodDetail(&detail)
		writeJSON(w, detail)
		return nil
	})
}

func normalizePodDetail(d *PodDetail) {
	if d.Containers == nil {
		d.Containers = []PodContainerStatus{}
	}
	if d.InitContainers == nil {
		d.InitContainers = []PodContainerStatus{}
	}
	if d.Conditions == nil {
		d.Conditions = []PodCondition{}
	}
	if d.Events == nil {
		d.Events = []PodEvent{}
	}
	if d.Findings == nil {
		d.Findings = []diagnose.Finding{}
	}
}

func podToSummary(p corev1.Pod) PodSummary {
	ready, total := 0, len(p.Spec.Containers)
	var restarts int32
	for _, st := range p.Status.ContainerStatuses {
		if st.Ready {
			ready++
		}
		restarts += st.RestartCount
	}
	owner := "—"
	if len(p.OwnerReferences) > 0 {
		ref := p.OwnerReferences[0]
		owner = ref.Kind + "/" + ref.Name
	}
	return PodSummary{
		Namespace: p.Namespace,
		Name:      p.Name,
		Status:    diagnose.PodStatus(&p),
		Ready:     fmt.Sprintf("%d/%d", ready, total),
		Restarts:  restarts,
		Node:      p.Spec.NodeName,
		PodIP:     p.Status.PodIP,
		Owner:     owner,
		Age:       age(p.CreationTimestamp),
	}
}

func podToDetail(p corev1.Pod) PodDetail {
	summary := podToSummary(p)
	d := PodDetail{
		PodSummary:     summary,
		QOS:            string(p.Status.QOSClass),
		ServiceAccount: p.Spec.ServiceAccountName,
		Labels:         p.Labels,
	}
	if d.Labels == nil {
		d.Labels = map[string]string{}
	}
	for _, c := range p.Spec.Containers {
		d.Containers = append(d.Containers, containerSpecStatus(c.Name, c.Image, p.Status.ContainerStatuses))
	}
	for _, c := range p.Spec.InitContainers {
		d.InitContainers = append(d.InitContainers, containerSpecStatus(c.Name, c.Image, p.Status.InitContainerStatuses))
	}
	for _, c := range p.Status.Conditions {
		d.Conditions = append(d.Conditions, PodCondition{
			Type:    string(c.Type),
			Status:  string(c.Status),
			Reason:  c.Reason,
			Message: c.Message,
		})
	}
	return d
}

func containerSpecStatus(name, image string, statuses []corev1.ContainerStatus) PodContainerStatus {
	st := PodContainerStatus{Name: name, Image: image}
	for _, cs := range statuses {
		if cs.Name != name {
			continue
		}
		st.Ready = cs.Ready
		st.RestartCount = cs.RestartCount
		st.State = containerState(cs.State)
		if cs.LastTerminationState.Terminated != nil {
			term := cs.LastTerminationState.Terminated
			st.LastTermination = term.Reason
			if term.ExitCode != 0 {
				st.LastTermination = fmt.Sprintf("%s (exit %d)", term.Reason, term.ExitCode)
			}
		}
		break
	}
	return st
}

func containerState(st corev1.ContainerState) string {
	switch {
	case st.Running != nil:
		return "Running"
	case st.Waiting != nil:
		if st.Waiting.Reason != "" {
			return "Waiting: " + st.Waiting.Reason
		}
		return "Waiting"
	case st.Terminated != nil:
		return fmt.Sprintf("Terminated (%s)", st.Terminated.Reason)
	default:
		return "Unknown"
	}
}

func formatTime(t metav1.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Time.Format(time.RFC3339)
}
