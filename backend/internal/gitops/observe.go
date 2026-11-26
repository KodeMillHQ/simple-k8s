package gitops

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"

	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

// TreeNode is one live object belonging to an application.
type TreeNode struct {
	UID       string `json:"uid"`
	Parent    string `json:"parent,omitempty"`
	Group     string `json:"group"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Sync      string `json:"sync,omitempty"`
	Health    string `json:"health"`
	Message   string `json:"message,omitempty"`
	Created   string `json:"created,omitempty"`
	// pods only
	Containers []string `json:"containers,omitempty"`
	Phase      string   `json:"phase,omitempty"`
	Restarts   int64    `json:"restarts,omitempty"`
}

type liveApp struct {
	app     kstore.Item[models.AppSpec]
	b       *bundle
	nodes   []TreeNode
	uids    map[string]bool
	podSet  map[string]TreeNode // ns/name -> node
	cluster kstore.Item[models.ClusterSpec]
}

func (e *Engine) liveApp(ctx context.Context, name string) (*liveApp, error) {
	app, ok := e.st.Apps.Get(name)
	if !ok {
		return nil, errors.New("application not found")
	}
	cluster, ok := e.st.Clusters.Get(app.Spec.Cluster)
	if !ok || !cluster.Spec.IsActive {
		return nil, errors.New("destination cluster not found")
	}
	id := app.Spec.SyncIdentity
	b, err := e.bundle(ctx, cluster.Spec.ContextName, k8s.Impersonation{Username: id.Username, Groups: id.Groups})
	if err != nil {
		return nil, err
	}
	la := &liveApp{app: app, b: b, uids: map[string]bool{}, podSet: map[string]TreeNode{}, cluster: cluster}
	st := decodeStatus(app.Status)
	namespaces := map[string]bool{app.Spec.Namespace: true}
	for _, r := range st.Resources {
		if r.Namespace != "" {
			namespaces[r.Namespace] = true
		}
		m, err := b.mapper.RESTMapping(schema.GroupKind{Group: r.Group, Kind: r.Kind}, r.Version)
		if err != nil {
			la.nodes = append(la.nodes, TreeNode{Group: r.Group, Kind: r.Kind, Namespace: r.Namespace, Name: r.Name, Sync: r.Sync, Health: HMissing})
			continue
		}
		ri := b.dc.Resource(m.Resource)
		var live *unstructured.Unstructured
		if m.Scope.Name() == meta.RESTScopeNameNamespace {
			live, err = ri.Namespace(r.Namespace).Get(ctx, r.Name, metav1.GetOptions{})
		} else {
			live, err = ri.Get(ctx, r.Name, metav1.GetOptions{})
		}
		if err != nil {
			la.nodes = append(la.nodes, TreeNode{Group: r.Group, Kind: r.Kind, Namespace: r.Namespace, Name: r.Name, Sync: r.Sync, Health: HMissing})
			continue
		}
		h, msg := HealthOf(live)
		la.nodes = append(la.nodes, TreeNode{UID: string(live.GetUID()), Group: r.Group, Kind: r.Kind, Namespace: r.Namespace, Name: r.Name,
			Sync: r.Sync, Health: h, Message: msg, Created: live.GetCreationTimestamp().UTC().Format(time.RFC3339)})
		la.uids[string(live.GetUID())] = true
	}
	// descendants: ReplicaSets, Jobs, Pods reachable through ownerReferences
	for ns := range namespaces {
		if ns == "" {
			continue
		}
		rss, _ := b.cs.AppsV1().ReplicaSets(ns).List(ctx, metav1.ListOptions{})
		jobs, _ := b.cs.BatchV1().Jobs(ns).List(ctx, metav1.ListOptions{})
		pods, err := b.cs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			continue
		}
		owned := func(refs []metav1.OwnerReference) string {
			for _, r := range refs {
				if la.uids[string(r.UID)] {
					return string(r.UID)
				}
			}
			return ""
		}
		for _, rs := range rss.Items {
			if p := owned(rs.OwnerReferences); p != "" {
				la.uids[string(rs.UID)] = true
				h, m := HealthOf(toU(&rs, "ReplicaSet"))
				la.nodes = append(la.nodes, TreeNode{UID: string(rs.UID), Parent: p, Group: "apps", Kind: "ReplicaSet", Namespace: ns, Name: rs.Name, Health: h, Message: m})
			}
		}
		for _, j := range jobs.Items {
			if p := owned(j.OwnerReferences); p != "" {
				la.uids[string(j.UID)] = true
				h, m := HealthOf(toU(&j, "Job"))
				la.nodes = append(la.nodes, TreeNode{UID: string(j.UID), Parent: p, Group: "batch", Kind: "Job", Namespace: ns, Name: j.Name, Health: h, Message: m})
			}
		}
		for _, pod := range pods.Items {
			p := owned(pod.OwnerReferences)
			if p == "" && !la.uids[string(pod.UID)] {
				continue
			}
			la.uids[string(pod.UID)] = true
			h, m := HealthOf(toU(&pod, "Pod"))
			n := TreeNode{UID: string(pod.UID), Parent: p, Kind: "Pod", Namespace: ns, Name: pod.Name, Health: h, Message: m, Phase: string(pod.Status.Phase)}
			for _, c := range pod.Spec.InitContainers {
				n.Containers = append(n.Containers, c.Name)
			}
			for _, c := range pod.Spec.Containers {
				n.Containers = append(n.Containers, c.Name)
			}
			for _, cs := range pod.Status.ContainerStatuses {
				n.Restarts += int64(cs.RestartCount)
			}
			la.nodes = append(la.nodes, n)
			la.podSet[ns+"/"+pod.Name] = n
		}
	}
	return la, nil
}

func toU(obj any, kind string) *unstructured.Unstructured {
	m, _ := json.Marshal(obj)
	u := &unstructured.Unstructured{}
	_ = json.Unmarshal(m, &u.Object)
	u.SetKind(kind)
	return u
}

// Tree returns the application's live resource tree.
func (e *Engine) Tree(ctx context.Context, name string) ([]TreeNode, error) {
	la, err := e.liveApp(ctx, name)
	if err != nil {
		return nil, err
	}
	if la.nodes == nil {
		return []TreeNode{}, nil
	}
	return la.nodes, nil
}

// Pods lists the pods that belong to the application.
func (e *Engine) Pods(ctx context.Context, name string) ([]TreeNode, error) {
	la, err := e.liveApp(ctx, name)
	if err != nil {
		return nil, err
	}
	out := []TreeNode{}
	for _, n := range la.nodes {
		if n.Kind == "Pod" {
			out = append(out, n)
		}
	}
	return out, nil
}

// AppEvent is a Kubernetes event concerning one of the application's objects.
type AppEvent struct {
	Type      string `json:"type"`
	Reason    string `json:"reason"`
	Message   string `json:"message"`
	Count     int32  `json:"count"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	First     string `json:"first_seen"`
	Last      string `json:"last_seen"`
	Source    string `json:"source"`
}

func eventToApp(ev *corev1.Event) AppEvent {
	last := ev.LastTimestamp.Time
	if last.IsZero() {
		last = ev.EventTime.Time
	}
	if last.IsZero() {
		last = ev.CreationTimestamp.Time
	}
	first := ev.FirstTimestamp.Time
	if first.IsZero() {
		first = last
	}
	count := ev.Count
	if count == 0 {
		count = 1
	}
	return AppEvent{Type: ev.Type, Reason: ev.Reason, Message: ev.Message, Count: count, Kind: ev.InvolvedObject.Kind, Name: ev.InvolvedObject.Name,
		Namespace: ev.Namespace, First: first.UTC().Format(time.RFC3339), Last: last.UTC().Format(time.RFC3339), Source: ev.Source.Component}
}

func (la *liveApp) namespaces() []string {
	set := map[string]bool{la.app.Spec.Namespace: true}
	for _, n := range la.nodes {
		if n.Namespace != "" {
			set[n.Namespace] = true
		}
	}
	var out []string
	for ns := range set {
		out = append(out, ns)
	}
	return out
}

// Events returns recent events for the application's objects, newest first.
func (e *Engine) Events(ctx context.Context, name string) ([]AppEvent, error) {
	la, err := e.liveApp(ctx, name)
	if err != nil {
		return nil, err
	}
	out := []AppEvent{}
	for _, ns := range la.namespaces() {
		list, err := la.b.cs.CoreV1().Events(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for i := range list.Items {
			if la.uids[string(list.Items[i].InvolvedObject.UID)] {
				out = append(out, eventToApp(&list.Items[i]))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Last > out[j].Last })
	if len(out) > 300 {
		out = out[:300]
	}
	return out, nil
}

// StreamEvents writes newline-delimited JSON ({"type":"ADDED","event":{...}})
// until ctx is cancelled. The object set is refreshed periodically so new
// pods' events appear.
func (e *Engine) StreamEvents(ctx context.Context, name string, w io.Writer, flush func()) error {
	la, err := e.liveApp(ctx, name)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	emit := func(t string, ev *corev1.Event) error {
		if err := enc.Encode(map[string]any{"type": t, "event": eventToApp(ev)}); err != nil {
			return err
		}
		flush()
		return nil
	}
	merged := make(chan watch.Event, 64)
	var watchers []watch.Interface
	for _, ns := range la.namespaces() {
		wi, err := la.b.cs.CoreV1().Events(ns).Watch(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		watchers = append(watchers, wi)
		go func() {
			for ev := range wi.ResultChan() {
				select {
				case merged <- ev:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	defer func() {
		for _, wi := range watchers {
			wi.Stop()
		}
	}()
	refresh := time.NewTicker(20 * time.Second)
	defer refresh.Stop()
	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-refresh.C:
			if nl, err := e.liveApp(ctx, name); err == nil {
				la.uids = nl.uids
			}
		case <-keepalive.C:
			_, _ = w.Write([]byte("\n"))
			flush()
		case ev, ok := <-merged:
			if !ok {
				return nil
			}
			if ev.Type == watch.Error {
				continue
			}
			ce, ok := ev.Object.(*corev1.Event)
			if !ok || !la.uids[string(ce.InvolvedObject.UID)] {
				continue
			}
			if err := emit(string(ev.Type), ce); err != nil {
				return nil // client went away
			}
		}
	}
}

// LogOptions selects a pod's logs.
type LogOptions struct {
	Pod, Container string
	Follow         bool
	Previous       bool
	Tail           int64
	Namespace      string
	// OnStart runs once the log stream is open (so the HTTP layer can still
	// return a proper status for errors that happen before any bytes flow).
	OnStart func()
}

// StreamLogs streams one pod's logs. The pod must belong to the application.
func (e *Engine) StreamLogs(ctx context.Context, name string, o LogOptions, w io.Writer, flush func()) error {
	la, err := e.liveApp(ctx, name)
	if err != nil {
		return err
	}
	ns := o.Namespace
	if ns == "" {
		ns = la.app.Spec.Namespace
	}
	node, ok := la.podSet[ns+"/"+o.Pod]
	if !ok {
		return fmt.Errorf("pod %s/%s does not belong to application %s", ns, o.Pod, name)
	}
	if o.Container != "" {
		found := false
		for _, c := range node.Containers {
			found = found || c == o.Container
		}
		if !found {
			return fmt.Errorf("container %q not in pod", o.Container)
		}
	}
	if o.Tail <= 0 || o.Tail > 5000 {
		o.Tail = 500
	}
	stream, err := la.b.cs.CoreV1().Pods(ns).GetLogs(o.Pod, &corev1.PodLogOptions{
		Container: o.Container, Follow: o.Follow, Previous: o.Previous, TailLines: &o.Tail, Timestamps: true,
	}).Stream(ctx)
	if err != nil {
		return err
	}
	defer stream.Close()
	if o.OnStart != nil {
		o.OnStart()
	}
	sc := bufio.NewReaderSize(stream, 64*1024)
	for {
		line, err := sc.ReadBytes('\n')
		if len(line) > 0 {
			if _, werr := w.Write(line); werr != nil {
				return nil
			}
			flush()
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
	}
}

// FlusherOf returns a flush func for a ResponseWriter, or an error if streaming is unsupported.
func FlusherOf(w http.ResponseWriter) (func(), bool) {
	f, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	return f.Flush, true
}

// ResourceDetail is everything the UI shows when a resource is opened.
type ResourceDetail struct {
	Kind       string            `json:"kind"`
	Group      string            `json:"group"`
	Name       string            `json:"name"`
	Namespace  string            `json:"namespace"`
	UID        string            `json:"uid"`
	Health     string            `json:"health"`
	Message    string            `json:"message,omitempty"`
	Sync       string            `json:"sync,omitempty"`
	Created    string            `json:"created,omitempty"`
	Labels     map[string]string `json:"labels"`
	YAML       string            `json:"yaml"`
	Events     []AppEvent        `json:"events"`
	Diff       string            `json:"diff,omitempty"`
	Containers []string          `json:"containers,omitempty"`
}

// descendant kinds that are not in the inventory but are shown in the tree
var descendantGVR = map[string]schema.GroupVersionResource{
	"Pod":        {Group: "", Version: "v1", Resource: "pods"},
	"ReplicaSet": {Group: "apps", Version: "v1", Resource: "replicasets"},
	"Job":        {Group: "batch", Version: "v1", Resource: "jobs"},
}

// Detail loads one live object that belongs to the application. Only objects
// in the app's inventory (or their ReplicaSet/Job/Pod descendants) qualify, so
// the endpoint cannot be used to read arbitrary cluster objects.
func (e *Engine) Detail(ctx context.Context, name, kind, ns, resName string) (*ResourceDetail, error) {
	la, err := e.liveApp(ctx, name)
	if err != nil {
		return nil, err
	}
	var node *TreeNode
	for i := range la.nodes {
		n := &la.nodes[i]
		if n.Kind == kind && n.Namespace == ns && n.Name == resName {
			node = n
			break
		}
	}
	if node == nil {
		return nil, errors.New("resource does not belong to this application")
	}
	st := decodeStatus(la.app.Status)
	var gvr schema.GroupVersionResource
	found := false
	for _, r := range st.Resources {
		if r.Kind == kind && r.Namespace == ns && r.Name == resName {
			if m, err := la.b.mapper.RESTMapping(schema.GroupKind{Group: r.Group, Kind: r.Kind}, r.Version); err == nil {
				gvr, found = m.Resource, true
				if m.Scope.Name() != meta.RESTScopeNameNamespace {
					ns = ""
				}
			}
			break
		}
	}
	if !found {
		if g, ok := descendantGVR[kind]; ok {
			gvr, found = g, true
		}
	}
	if !found {
		return nil, errors.New("resource kind is not available on the cluster")
	}
	var ri dynamic.ResourceInterface = la.b.dc.Resource(gvr)
	if ns != "" {
		ri = la.b.dc.Resource(gvr).Namespace(ns)
	}
	live, err := ri.Get(ctx, resName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	d := &ResourceDetail{Kind: kind, Group: node.Group, Name: resName, Namespace: node.Namespace, UID: string(live.GetUID()),
		Health: node.Health, Message: node.Message, Sync: node.Sync, Created: node.Created, Labels: live.GetLabels(), Containers: node.Containers, Events: []AppEvent{}}
	if d.Labels == nil {
		d.Labels = map[string]string{}
	}
	d.YAML = redactedYAML(live)
	if evs, err := la.b.cs.CoreV1().Events(node.Namespace).List(ctx, metav1.ListOptions{FieldSelector: "involvedObject.uid=" + string(live.GetUID())}); err == nil {
		for i := range evs.Items {
			d.Events = append(d.Events, eventToApp(&evs.Items[i]))
		}
		sort.Slice(d.Events, func(i, j int) bool { return d.Events[i].Last > d.Events[j].Last })
	}
	for _, df := range e.Diffs(name) {
		if df.Kind == kind && df.Namespace == node.Namespace && df.Name == resName {
			d.Diff = df.Diff
		}
	}
	return d, nil
}

// redactedYAML renders a live object without managedFields and, for Secrets,
// without the secret values.
func redactedYAML(live *unstructured.Unstructured) string {
	obj := live.DeepCopy()
	unstructured.RemoveNestedField(obj.Object, "metadata", "managedFields")
	ann := obj.GetAnnotations()
	delete(ann, "kubectl.kubernetes.io/last-applied-configuration") // can embed secret values
	if len(ann) == 0 {
		ann = nil
	}
	obj.SetAnnotations(ann)
	if obj.GetKind() == "Secret" {
		for _, f := range []string{"data", "stringData"} {
			if m, ok := obj.Object[f].(map[string]any); ok {
				for k := range m {
					m[k] = "<redacted>"
				}
			}
		}
	}
	b, err := yaml.Marshal(obj.Object)
	if err != nil {
		return ""
	}
	return string(b)
}
