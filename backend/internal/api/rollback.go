package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/go-chi/chi/v5"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/gitops"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

const changeCauseAnnotation = "kubernetes.io/change-cause"

// workloadRevision is one earlier (or the current) version of a pod template.
type workloadRevision struct {
	Revision    int64    `json:"revision"`
	Name        string   `json:"name"`
	Age         string   `json:"age"`
	Images      []string `json:"images"`
	ChangeCause string   `json:"change_cause,omitempty"`
	Current     bool     `json:"current"`
	Diff        string   `json:"diff"` // what rolling back would change, against the live template

	template map[string]any // pod template, without the controller's own hash label
	patch    []byte         // ControllerRevision data: a ready-made strategic merge patch
}

// rolloutTarget is the live object a rollback acts on.
type rolloutTarget struct {
	meta     metav1.ObjectMeta
	kind     string
	selector *metav1.LabelSelector
	template corev1.PodTemplateSpec
	replicas int32
	strategy string
	paused   bool
}

func getRolloutTarget(ctx context.Context, cs kubernetes.Interface, resource, ns, name string) (*rolloutTarget, error) {
	switch resource {
	case "deployments":
		d, err := cs.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return &rolloutTarget{d.ObjectMeta, "Deployment", d.Spec.Selector, d.Spec.Template, desiredReplicas(d.Spec.Replicas), string(d.Spec.Strategy.Type), d.Spec.Paused}, nil
	case "statefulsets":
		st, err := cs.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return &rolloutTarget{st.ObjectMeta, "StatefulSet", st.Spec.Selector, st.Spec.Template, desiredReplicas(st.Spec.Replicas), string(st.Spec.UpdateStrategy.Type), false}, nil
	case "daemonsets":
		d, err := cs.AppsV1().DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return &rolloutTarget{d.ObjectMeta, "DaemonSet", d.Spec.Selector, d.Spec.Template, d.Status.DesiredNumberScheduled, string(d.Spec.UpdateStrategy.Type), false}, nil
	default:
		return nil, fmt.Errorf("rollback is not supported for %s", resource)
	}
}

// workloadRevisions returns the kept revisions, newest first.
func workloadRevisions(ctx context.Context, cs kubernetes.Interface, resource string, t *rolloutTarget) ([]workloadRevision, error) {
	sel, err := metav1.LabelSelectorAsSelector(t.selector)
	if err != nil {
		return nil, err
	}
	opts := metav1.ListOptions{LabelSelector: sel.String()}
	out := []workloadRevision{}
	if resource == "deployments" {
		list, err := cs.AppsV1().ReplicaSets(t.meta.Namespace).List(ctx, opts)
		if err != nil {
			return nil, err
		}
		for i := range list.Items {
			rs := &list.Items[i]
			rev := revisionNumber(rs.Annotations["deployment.kubernetes.io/revision"])
			if !metav1.IsControlledBy(rs, &t.meta) || rev == 0 {
				continue
			}
			out = append(out, newRevision(int64(rev), rs.ObjectMeta, templateMap(rs.Spec.Template), nil))
		}
	} else {
		list, err := cs.AppsV1().ControllerRevisions(t.meta.Namespace).List(ctx, opts)
		if err != nil {
			return nil, err
		}
		for i := range list.Items {
			cr := &list.Items[i]
			if !metav1.IsControlledBy(cr, &t.meta) {
				continue
			}
			tpl, err := revisionTemplate(cr)
			if err != nil {
				return nil, err
			}
			out = append(out, newRevision(cr.Revision, cr.ObjectMeta, tpl, cr.Data.Raw))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Revision > out[j].Revision })
	live := &unstructured.Unstructured{Object: templateMap(t.template)}
	for i := range out {
		out[i].Current = i == 0 // a rollback renumbers the old template to the top, so the highest is live
		if i > 0 {
			out[i].Diff = k8s.DiffObjects(live, &unstructured.Unstructured{Object: out[i].template})
		}
	}
	return out, nil
}

func newRevision(rev int64, meta metav1.ObjectMeta, tpl map[string]any, patch []byte) workloadRevision {
	r := workloadRevision{Revision: rev, Name: meta.Name, Age: age(meta.CreationTimestamp), Images: []string{},
		ChangeCause: meta.Annotations[changeCauseAnnotation], template: tpl, patch: patch}
	containers, _, _ := unstructured.NestedSlice(tpl, "spec", "containers")
	for _, c := range containers {
		if m, ok := c.(map[string]any); ok {
			r.Images = append(r.Images, fmt.Sprintf("%v: %v", m["name"], m["image"]))
		}
	}
	return r
}

func templateMap(t corev1.PodTemplateSpec) map[string]any {
	t = *t.DeepCopy()
	delete(t.Labels, appsv1.DefaultDeploymentUniqueLabelKey)
	raw, _ := json.Marshal(t)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func revisionTemplate(cr *appsv1.ControllerRevision) (map[string]any, error) {
	var data struct {
		Spec struct {
			Template corev1.PodTemplateSpec `json:"template"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(cr.Data.Raw, &data); err != nil {
		return nil, fmt.Errorf("revision %d cannot be read: %w", cr.Revision, err)
	}
	return templateMap(data.Spec.Template), nil
}

func findRevision(list []workloadRevision, want int64) (workloadRevision, error) {
	for _, r := range list {
		if r.Revision != want {
			continue
		}
		if r.Current {
			return r, fmt.Errorf("revision %d is already running", want)
		}
		return r, nil
	}
	return workloadRevision{}, fmt.Errorf("revision %d no longer exists; refresh the list and choose again", want)
}

// rollbackWorkload puts an earlier pod template back. Like kubectl rollout undo
// it changes only the template: replicas, ConfigMaps and Secrets stay as they are.
func (s *Server) rollbackWorkload(ctx context.Context, cs kubernetes.Interface, a storedAction) error {
	t, err := getRolloutTarget(ctx, cs, a.Resource, a.Namespace, a.Name)
	if err != nil {
		return err
	}
	if app, ok := s.managingApp(t.meta); ok {
		return fmt.Errorf("the application %q deploys this from Git; roll back the application instead", app.Name)
	}
	if t.paused {
		return errors.New("this rollout is paused; resume it before rolling back")
	}
	list, err := workloadRevisions(ctx, cs, a.Resource, t)
	if err != nil {
		return err
	}
	rev, err := findRevision(list, *a.Revision)
	if err != nil {
		return err
	}
	opts := metav1.PatchOptions{FieldManager: "k8s-editor"}
	switch a.Resource {
	case "deployments":
		patch, err := json.Marshal([]map[string]any{{"op": "replace", "path": "/spec/template", "value": rev.template}})
		if err != nil {
			return err
		}
		_, err = cs.AppsV1().Deployments(a.Namespace).Patch(ctx, a.Name, types.JSONPatchType, patch, opts)
		return err
	case "statefulsets":
		_, err = cs.AppsV1().StatefulSets(a.Namespace).Patch(ctx, a.Name, types.StrategicMergePatchType, rev.patch, opts)
		return err
	default:
		_, err = cs.AppsV1().DaemonSets(a.Namespace).Patch(ctx, a.Name, types.StrategicMergePatchType, rev.patch, opts)
		return err
	}
}

// managedApp is the GitOps application that owns a live object.
type managedApp struct {
	Name     string `json:"name"`
	SelfHeal bool   `json:"self_heal"`
}

// managingApp finds the application whose tracking label AND uid the object
// carries. A label left behind by a removed application does not count.
func (s *Server) managingApp(meta metav1.ObjectMeta) (managedApp, bool) {
	name := meta.Labels[gitops.LabelApp]
	if name == "" {
		return managedApp{}, false
	}
	it, ok := s.st.Apps.Get(name)
	if !ok || meta.Annotations[gitops.AnnotationUID] != it.UID {
		return managedApp{}, false
	}
	return managedApp{Name: it.Name, SelfHeal: it.Spec.Sync.Automated && it.Spec.Sync.SelfHeal}, true
}

func (s *Server) listRevisions(w http.ResponseWriter, r *http.Request) {
	kind, ns, name := chi.URLParam(r, "kind"), chi.URLParam(r, "namespace"), chi.URLParam(r, "name")
	u, _ := auth.UserFromContext(r.Context())
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		if !s.mayLookInto(ctx, u, cluster.ID, ns) {
			jsonErr(w, http.StatusForbidden, fmt.Sprintf("namespace %q is not in your allow list", ns))
			return errHandled
		}
		cs, err := s.clientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		resource := kindToResource(kind)
		t, err := getRolloutTarget(ctx, cs, resource, ns, name)
		if err != nil {
			return err
		}
		list, err := workloadRevisions(ctx, cs, resource, t)
		if err != nil {
			return err
		}
		out := map[string]any{"revisions": list, "paused": t.paused}
		if app, ok := s.managingApp(t.meta); ok {
			out["managed_by"] = app
		}
		writeJSON(w, out)
		return nil
	})
}
