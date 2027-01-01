// Package gitops implements an Argo-CD-style reconciler: repositories are
// polled (or pushed via webhook), rendered (YAML / Kustomize / Helm),
// compared with the live cluster using server-side-apply dry-runs, and
// applied under an explicit sync identity.
package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/kodemillhq/simple-k8s/internal/audit"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
	"github.com/kodemillhq/simple-k8s/internal/policy"
)

const (
	LabelApp       = "k8s-editor.io/app"
	AnnotationUID  = "k8s-editor.io/app-uid"
	fieldManager   = "k8s-editor-gitops"
	defaultPoll    = 180
	minPoll        = 30
	maxHistory     = 10
	maxResources   = 500
	concurrentApps = 4
)

var ErrBusy = errors.New("a sync for this application is already running")

type Engine struct {
	st     *kstore.Store
	km     *k8s.Manager
	pol    *policy.Engine
	audits *audit.Logger
	dir    string

	locks     sync.Map // app name -> *sync.Mutex
	repoLocks sync.Map // repo uid -> *sync.Mutex
	pending   sync.Map // app name -> struct{}
	diffs     sync.Map // app name -> []ResourceDiff
	clients   sync.Map // key -> *clientEntry
	kick      chan struct{}
}

func New(st *kstore.Store, km *k8s.Manager, pe *policy.Engine, al *audit.Logger, dir string) *Engine {
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "k8s-editor-repos")
	}
	_ = os.MkdirAll(dir, 0o700)
	if os.Getenv("GITOPS_ALLOW_LOCAL_REPOS") == "true" { // dev/testing only: lets a repo URL be a local path
		allowLocal = true
		log.Printf("WARNING: GITOPS_ALLOW_LOCAL_REPOS=true — repositories may point at local paths")
	}
	return &Engine{st: st, km: km, pol: pe, audits: al, dir: dir, kick: make(chan struct{}, 1)}
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// ---- request / result types ----

// Op is one change the engine is about to make; Authorize sees them all first.
type Op struct {
	Verb      string `json:"verb"` // create | update | delete
	Resource  string `json:"resource"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type Request struct {
	Mode      string // auto (poll: compare, apply if the sync policy says so) | refresh | sync | rollback
	Revision  string // explicit branch/tag/commit (sync of a specific revision, rollback)
	Actor     *models.User
	Prune     *bool            // manual override of the sync policy
	PauseAuto bool             // rollback: turn automated sync off once authorized
	Authorize func([]Op) error // manual syncs: policy.Evaluate for the clicking user
	ClusterID *uuid.UUID       // filled by engine for audit
}

type ResourceDiff struct {
	Group     string `json:"group"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Operation string `json:"operation"`
	Diff      string `json:"diff"`
}

type planItem struct {
	doc        *unstructured.Unstructured
	gvr        schema.GroupVersionResource
	mapped     bool
	namespaced bool
	live       *unstructured.Unstructured
	merged     *unstructured.Unstructured
	res        models.ResourceStatus
	diff       string
	op         string // create | update | none
}

func keyOf(group, kind, ns, name string) string { return group + "/" + kind + "/" + ns + "/" + name }

// ---- clients ----

type restMapper interface {
	RESTMapping(gk schema.GroupKind, versions ...string) (*meta.RESTMapping, error)
	Reset()
}

type bundle struct {
	dc     dynamic.Interface
	mapper restMapper
	cs     kubernetes.Interface
}

type clientEntry struct {
	b   *bundle
	exp time.Time
}

func (e *Engine) bundle(ctx context.Context, contextName string, imp k8s.Impersonation) (*bundle, error) {
	key := contextName + "|" + imp.Username + "|" + strings.Join(imp.Groups, ",")
	if v, ok := e.clients.Load(key); ok {
		if ce := v.(*clientEntry); time.Now().Before(ce.exp) {
			return ce.b, nil
		}
	}
	dc, mapper, err := e.km.DynamicClient(ctx, contextName, imp)
	if err != nil {
		return nil, err
	}
	cs, err := e.km.ResolveClientset(ctx, contextName, imp)
	if err != nil {
		return nil, err
	}
	b := &bundle{dc: dc, mapper: mapper, cs: cs}
	e.clients.Store(key, &clientEntry{b: b, exp: time.Now().Add(5 * time.Minute)})
	return b, nil
}

func (e *Engine) lock(name string) *sync.Mutex {
	v, _ := e.locks.LoadOrStore(name, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func (e *Engine) repoLock(uid string) *sync.Mutex {
	v, _ := e.repoLocks.LoadOrStore(uid, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// Trigger schedules an immediate refresh of one app (webhook / UI).
func (e *Engine) Trigger(app string) {
	e.pending.Store(app, struct{}{})
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// TriggerRepo refreshes every app that uses the repository.
func (e *Engine) TriggerRepo(repo string) int {
	n := 0
	for _, a := range e.st.Apps.List() {
		if a.Spec.Repo == repo {
			e.Trigger(a.Name)
			n++
		}
	}
	return n
}

func (e *Engine) Diffs(app string) []ResourceDiff {
	if v, ok := e.diffs.Load(app); ok {
		return v.([]ResourceDiff)
	}
	return []ResourceDiff{}
}

func Interval(spec models.AppSpec) time.Duration {
	s := spec.Sync.IntervalSeconds
	if s <= 0 {
		s = defaultPoll
	}
	if s < minPoll {
		s = minPoll
	}
	return time.Duration(s) * time.Second
}

// Run is the background loop. It owns polling for every application.
func (e *Engine) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	sem := make(chan struct{}, concurrentApps)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-e.kick:
		}
		for _, app := range e.st.Apps.List() {
			name := app.Name
			_, forced := e.pending.LoadAndDelete(name)
			if !forced {
				var st models.AppStatus
				_ = json.Unmarshal(app.Status, &st)
				if last, err := time.Parse(time.RFC3339, st.LastChecked); err == nil && time.Since(last) < Interval(app.Spec) {
					continue
				}
			}
			select {
			case sem <- struct{}{}:
			default:
				e.pending.Store(name, struct{}{}) // retry next tick
				continue
			}
			go func() {
				defer func() { <-sem }()
				rctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
				defer cancel()
				if _, err := e.Reconcile(rctx, name, Request{Mode: "auto"}); err != nil && !errors.Is(err, ErrBusy) {
					log.Printf("gitops: %s: %v", name, err)
				}
			}()
		}
	}
}

// ---- reconcile ----

func decodeStatus(raw json.RawMessage) models.AppStatus {
	var st models.AppStatus
	_ = json.Unmarshal(raw, &st)
	return st
}

func (e *Engine) save(ctx context.Context, name string, st models.AppStatus) {
	if len(st.Resources) > maxResources {
		st.Resources = st.Resources[:maxResources]
	}
	if err := e.st.Apps.SetStatus(ctx, name, st); err != nil {
		log.Printf("gitops: save status %s: %v", name, err)
	}
}

func (e *Engine) identity(app kstore.Item[models.AppSpec], actor *models.User, clusterID uuid.UUID) k8s.Impersonation {
	if id := app.Spec.SyncIdentity; id.Username != "" || len(id.Groups) > 0 {
		return k8s.Impersonation{Username: id.Username, Groups: id.Groups}
	}
	if actor != nil && !actor.IsToken {
		u, g, _ := e.pol.K8sIdentity(context.Background(), actor, clusterID)
		return k8s.Impersonation{Username: u, Groups: g}
	}
	return k8s.Impersonation{}
}

func (e *Engine) Reconcile(ctx context.Context, name string, req Request) (*models.AppStatus, error) {
	lk := e.lock(name)
	if req.Mode == "sync" || req.Mode == "rollback" {
		lk.Lock()
	} else if !lk.TryLock() {
		return nil, ErrBusy
	}
	defer lk.Unlock()

	app, ok := e.st.Apps.Get(name)
	if !ok {
		return nil, errors.New("application not found")
	}
	prior := decodeStatus(app.Status)
	st := prior
	st.LastChecked = now()
	fail := func(msg string) (*models.AppStatus, error) {
		st.Sync, st.Message = "Error", msg
		if st.Health == "" {
			st.Health = HUnknown
		}
		e.save(ctx, name, st)
		return &st, errors.New(msg)
	}

	repo, ok := e.st.Repos.Get(app.Spec.Repo)
	if !ok {
		return fail(fmt.Sprintf("repository %q not found", app.Spec.Repo))
	}
	cluster, ok := e.st.Clusters.Get(app.Spec.Cluster)
	if !ok || !cluster.Spec.IsActive {
		return fail(fmt.Sprintf("destination cluster %q not found or inactive", app.Spec.Cluster))
	}
	if app.Spec.Namespace == "" {
		return fail("destination namespace is required")
	}
	if app.Spec.Namespace == e.st.Namespace() {
		return fail("the editor's own namespace cannot be an application destination")
	}
	cid := cluster.ID()
	req.ClusterID = &cid
	imp := e.identity(app, req.Actor, cid)
	b, err := e.bundle(ctx, cluster.Spec.ContextName, imp)
	if err != nil {
		return fail("cluster connection: " + err.Error())
	}

	// 1. fetch + resolve + render
	docs, commit, err := e.renderApp(ctx, repo, app, req.Revision)
	if err != nil {
		return fail(err.Error())
	}
	st.Revision = commit

	// 2. normalise (scope, namespace, tracking labels) and enforce destination limits
	items, err := e.normalize(app, docs, b)
	if err != nil {
		return fail(err.Error())
	}

	// 3. compare against the live cluster
	e.compare(ctx, b, items)
	orphans := e.findOrphans(ctx, b, app, prior, items)

	var res []models.ResourceStatus
	var diffs []ResourceDiff
	var healths []string
	outOfSync := len(orphans) > 0
	failedDry := 0
	for _, it := range items {
		res = append(res, it.res)
		healths = append(healths, it.res.Health)
		if it.res.Sync != "Synced" {
			outOfSync = true
			if it.diff != "" {
				diffs = append(diffs, ResourceDiff{Group: it.res.Group, Kind: it.res.Kind, Namespace: it.res.Namespace, Name: it.res.Name, Operation: it.op, Diff: it.diff})
			}
			if strings.HasPrefix(it.res.Message, "dry-run failed") {
				failedDry++
			}
		}
	}
	for _, o := range orphans {
		res = append(res, o.res)
		diffs = append(diffs, ResourceDiff{Group: o.res.Group, Kind: o.res.Kind, Namespace: o.res.Namespace, Name: o.res.Name, Operation: "delete", Diff: "- resource is no longer in git (prune)"})
	}
	sortResources(res)
	e.diffs.Store(name, diffs)

	st.Resources = res
	if outOfSync {
		st.Sync = "OutOfSync"
	} else {
		st.Sync = "Synced"
	}
	st.Health = WorstHealth(healths)
	st.Message = ""
	if failedDry > 0 {
		st.Message = fmt.Sprintf("%d resource(s) failed server-side dry-run", failedDry)
	}

	// 4. decide whether to apply
	apply, prune := false, app.Spec.Sync.Prune
	if req.Prune != nil {
		prune = *req.Prune
	}
	switch req.Mode {
	case "sync", "rollback":
		apply = true
	case "auto":
		sp := app.Spec.Sync
		if sp.Automated {
			changed := commit != prior.SyncedRevision
			if (changed && outOfSync) || (sp.SelfHeal && outOfSync) {
				apply = true
			}
			if apply && prior.LastAttemptRev == commit && len(prior.History) > 0 && prior.History[0].Result == "Failed" {
				if t, err := time.Parse(time.RFC3339, prior.LastAttemptAt); err == nil && time.Since(t) < Interval(app.Spec) {
					apply = false // back off until the next interval
				}
			}
			if !outOfSync && changed {
				st.SyncedRevision = commit // manifests identical to what's live
			}
		}
	case "refresh":
		if !outOfSync && req.Revision == "" && app.Spec.Sync.Automated {
			st.SyncedRevision = commit
		}
	}
	if !apply {
		e.save(ctx, name, st)
		return &st, nil
	}

	// 5. authorize, then apply
	var ops []Op
	for _, it := range items {
		if it.res.Sync != "Synced" {
			ops = append(ops, Op{Verb: it.op, Resource: it.gvr.Resource, Kind: it.res.Kind, Namespace: it.res.Namespace, Name: it.res.Name})
		}
	}
	if prune {
		for _, o := range orphans {
			ops = append(ops, Op{Verb: "delete", Resource: o.gvr.Resource, Kind: o.res.Kind, Namespace: o.res.Namespace, Name: o.res.Name})
		}
	}
	if req.Authorize != nil {
		if err := req.Authorize(ops); err != nil {
			e.save(ctx, name, st)
			return &st, err
		}
	}
	if req.PauseAuto {
		spec := app.Spec
		spec.Sync.Automated, spec.Sync.SelfHeal = false, false
		if _, err := e.st.Apps.Update(ctx, name, spec); err != nil {
			return &st, fmt.Errorf("pause auto-sync: %w", err)
		}
	}

	trigger, actor := "auto", "gitops:"+name
	switch req.Mode {
	case "sync":
		trigger = "manual"
	case "rollback":
		trigger = "rollback"
	}
	who := "system"
	if req.Actor != nil {
		who = req.Actor.Email
	}
	applied, pruned, errs := e.applyAll(ctx, b, app, items, orphans, prune, cluster)
	_ = actor

	hist := models.SyncHistory{Revision: commit, At: now(), Trigger: trigger, Actor: who, Result: "Succeeded"}
	st.LastAttemptRev, st.LastAttemptAt = commit, hist.At
	if len(errs) > 0 {
		hist.Result, hist.Message = "Failed", truncate(strings.Join(errs, "; "), 600)
		st.Message = "sync failed: " + hist.Message
		st.Sync = "OutOfSync"
	} else {
		hist.Message = fmt.Sprintf("%d applied, %d pruned", applied, pruned)
		st.SyncedRevision, st.LastSynced = commit, hist.At
		st.Sync, st.Message = "Synced", ""
		e.refreshLive(ctx, b, items, &st)
		if !prune { // un-pruned orphans stay in the inventory so enabling prune later still finds them
			for _, o := range orphans {
				st.Resources = append(st.Resources, o.res)
			}
			sortResources(st.Resources)
		}
	}
	st.History = append([]models.SyncHistory{hist}, st.History...)
	if len(st.History) > maxHistory {
		st.History = st.History[:maxHistory]
	}
	e.save(ctx, name, st)
	e.auditSync(ctx, app, cluster, req, trigger, hist, ops)
	if len(errs) > 0 {
		return &st, errors.New(st.Message)
	}
	return &st, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func sortResources(r []models.ResourceStatus) {
	sort.Slice(r, func(i, j int) bool {
		a, b := r[i], r[j]
		if kindWeight(a.Kind) != kindWeight(b.Kind) {
			return kindWeight(a.Kind) < kindWeight(b.Kind)
		}
		return keyOf(a.Group, a.Kind, a.Namespace, a.Name) < keyOf(b.Group, b.Kind, b.Namespace, b.Name)
	})
}

// kindWeight orders applies: namespaces and CRDs first, workloads last.
func kindWeight(kind string) int {
	switch kind {
	case "Namespace":
		return 0
	case "CustomResourceDefinition":
		return 1
	case "StorageClass", "PriorityClass":
		return 2
	case "ServiceAccount", "ClusterRole", "Role", "ClusterRoleBinding", "RoleBinding":
		return 3
	case "ConfigMap", "Secret", "PersistentVolumeClaim", "Service":
		return 4
	case "Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob":
		return 6
	}
	return 5
}

// ---- render ----

func (e *Engine) renderApp(ctx context.Context, repo kstore.Item[models.RepoSpec], app kstore.Item[models.AppSpec], override string) ([]*unstructured.Unstructured, string, error) {
	rl := e.repoLock(repo.UID)
	rl.Lock()
	defer rl.Unlock()
	mirror, err := e.openMirror(ctx, repo)
	if err != nil {
		return nil, "", err
	}
	rev := override
	if rev == "" {
		rev = app.Spec.Revision
	}
	hash, err := resolve(mirror, rev)
	if err != nil {
		return nil, "", err
	}
	tmp, err := os.MkdirTemp("", "k8s-editor-render-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(tmp)
	if err := exportTree(mirror, plumbing.Hash(hash), tmp); err != nil {
		return nil, "", fmt.Errorf("checkout %s: %w", hash.String()[:8], err)
	}
	docs, err := Render(ctx, tmp, app.Spec)
	if err != nil {
		return nil, hash.String(), err
	}
	return docs, hash.String(), nil
}

// ---- normalise ----

var clusterKinds = map[string]bool{
	"Namespace": true, "CustomResourceDefinition": true, "ClusterRole": true, "ClusterRoleBinding": true,
	"StorageClass": true, "PersistentVolume": true, "PriorityClass": true, "IngressClass": true,
	"ValidatingWebhookConfiguration": true, "MutatingWebhookConfiguration": true, "APIService": true,
}

func (e *Engine) normalize(app kstore.Item[models.AppSpec], docs []*unstructured.Unstructured, b *bundle) ([]*planItem, error) {
	dest := app.Spec.Namespace
	crdScope := map[string]string{} // group/kind -> scope for CRDs rendered in this same sync
	for _, d := range docs {
		if d.GetKind() == "CustomResourceDefinition" {
			g, _, _ := unstructured.NestedString(d.Object, "spec", "group")
			k, _, _ := unstructured.NestedString(d.Object, "spec", "names", "kind")
			sc, _, _ := unstructured.NestedString(d.Object, "spec", "scope")
			crdScope[g+"/"+k] = sc
		}
	}
	var items []*planItem
	var violations []string
	seen := map[string]bool{}
	for _, d := range docs {
		if d.GetKind() == "" || d.GetName() == "" {
			if d.GetKind() != "" {
				violations = append(violations, d.GetKind()+" has no name")
			}
			continue
		}
		if d.GetKind() == "List" {
			continue
		}
		gvk := d.GroupVersionKind()
		it := &planItem{doc: d}
		if m, err := b.mapper.RESTMapping(gvk.GroupKind(), gvk.Version); err == nil {
			it.gvr, it.mapped = m.Resource, true
			it.namespaced = m.Scope.Name() == meta.RESTScopeNameNamespace
		} else {
			switch {
			case clusterKinds[gvk.Kind]:
				it.namespaced = false
			case crdScope[gvk.Group+"/"+gvk.Kind] == "Cluster":
				it.namespaced = false
			default:
				it.namespaced = true
			}
		}
		ns := d.GetNamespace()
		if it.namespaced {
			if ns == "" {
				ns = dest
				d.SetNamespace(dest)
			}
			if ns == e.st.Namespace() {
				violations = append(violations, fmt.Sprintf("%s/%s targets the editor's own namespace %q", gvk.Kind, d.GetName(), ns))
			} else if ns != dest && !contains(app.Spec.AllowedNamespaces, ns) {
				violations = append(violations, fmt.Sprintf("%s/%s targets namespace %q which is not the destination %q (add it to allowed namespaces to permit)", gvk.Kind, d.GetName(), ns, dest))
			}
		} else {
			d.SetNamespace("")
			ns = ""
			isDestNS := gvk.Kind == "Namespace" && d.GetName() == dest
			if gvk.Group == kstore.Group {
				violations = append(violations, fmt.Sprintf("%s/%s: the editor's own resources cannot be managed by an application", gvk.Kind, d.GetName()))
			} else if !isDestNS && !app.Spec.AllowClusterScoped {
				violations = append(violations, fmt.Sprintf("cluster-scoped %s/%s is not allowed (enable 'allow cluster-scoped resources' on the application)", gvk.Kind, d.GetName()))
			}
		}
		k := keyOf(gvk.Group, gvk.Kind, ns, d.GetName())
		if seen[k] {
			violations = append(violations, fmt.Sprintf("duplicate resource %s/%s", gvk.Kind, d.GetName()))
			continue
		}
		seen[k] = true
		// tracking metadata: both must match before this app may ever prune the object
		lbl := d.GetLabels()
		if lbl == nil {
			lbl = map[string]string{}
		}
		lbl[LabelApp] = app.Name
		d.SetLabels(lbl)
		ann := d.GetAnnotations()
		if ann == nil {
			ann = map[string]string{}
		}
		ann[AnnotationUID] = app.UID
		d.SetAnnotations(ann)
		it.res = models.ResourceStatus{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind, Namespace: ns, Name: d.GetName()}
		items = append(items, it)
	}
	if len(violations) > 0 {
		if len(violations) > 5 {
			violations = append(violations[:5], fmt.Sprintf("… and %d more", len(violations)-5))
		}
		return nil, errors.New("manifest rejected: " + strings.Join(violations, "; "))
	}
	sort.SliceStable(items, func(i, j int) bool { return kindWeight(items[i].res.Kind) < kindWeight(items[j].res.Kind) })
	return items, nil
}

func contains(ss []string, v string) bool {
	for _, s := range ss {
		if s == v {
			return true
		}
	}
	return false
}

func (it *planItem) client(b *bundle) (dynamic.ResourceInterface, error) {
	if !it.mapped {
		gvk := it.doc.GroupVersionKind()
		b.mapper.Reset()
		m, err := b.mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
		if err != nil {
			return nil, err
		}
		it.gvr, it.mapped = m.Resource, true
		it.namespaced = m.Scope.Name() == meta.RESTScopeNameNamespace
	}
	if it.namespaced {
		return b.dc.Resource(it.gvr).Namespace(it.res.Namespace), nil
	}
	return b.dc.Resource(it.gvr), nil
}

// ---- compare ----

func (e *Engine) compare(ctx context.Context, b *bundle, items []*planItem) {
	force := true
	for _, it := range items {
		ri, err := it.client(b)
		if err != nil {
			it.res.Sync, it.res.Health, it.op = "OutOfSync", HMissing, "create"
			it.res.Message = "kind not registered yet (CRD pending): " + shortErr(err)
			continue
		}
		live, getErr := ri.Get(ctx, it.res.Name, metav1.GetOptions{})
		if getErr != nil && !apierrors.IsNotFound(getErr) {
			it.res.Sync, it.res.Health, it.op = "OutOfSync", HUnknown, "update"
			it.res.Message = "dry-run failed: cannot read live object: " + shortErr(getErr)
			continue
		}
		body, _ := json.Marshal(it.doc.Object)
		merged, dryErr := ri.Patch(ctx, it.res.Name, types.ApplyPatchType, body,
			metav1.PatchOptions{FieldManager: fieldManager, Force: &force, DryRun: []string{metav1.DryRunAll}})
		if getErr != nil { // not found
			it.op, it.res.Sync, it.res.Health = "create", "Missing", HMissing
			it.diff = k8s.DiffObjects(nil, it.doc)
			it.res.Sync = "OutOfSync"
			if dryErr != nil {
				it.res.Message = "dry-run failed: " + shortErr(dryErr)
			}
			continue
		}
		it.live = live
		it.res.Health, it.res.Message = HealthOf(live)
		if dryErr != nil {
			it.op, it.res.Sync = "update", "OutOfSync"
			it.res.Message = "dry-run failed: " + shortErr(dryErr)
			continue
		}
		it.merged = merged
		if k8s.Equivalent(live, merged) {
			it.op, it.res.Sync = "none", "Synced"
		} else {
			it.op, it.res.Sync = "update", "OutOfSync"
			it.diff = k8s.DiffObjects(live, merged)
		}
	}
}

func shortErr(err error) string { return truncate(strings.ReplaceAll(err.Error(), "\n", " "), 300) }

type orphan struct {
	res  models.ResourceStatus
	gvr  schema.GroupVersionResource
	live *unstructured.Unstructured
}

// findOrphans: objects that were in the last inventory, are gone from git,
// and still carry BOTH this app's label and uid annotation.
func (e *Engine) findOrphans(ctx context.Context, b *bundle, app kstore.Item[models.AppSpec], prior models.AppStatus, items []*planItem) []orphan {
	cur := map[string]bool{}
	for _, it := range items {
		cur[keyOf(it.res.Group, it.res.Kind, it.res.Namespace, it.res.Name)] = true
	}
	var out []orphan
	for _, r := range prior.Resources {
		if cur[keyOf(r.Group, r.Kind, r.Namespace, r.Name)] || r.Message == "pruned" {
			continue
		}
		m, err := b.mapper.RESTMapping(schema.GroupKind{Group: r.Group, Kind: r.Kind}, r.Version)
		if err != nil {
			continue
		}
		var ri dynamic.ResourceInterface = b.dc.Resource(m.Resource)
		if m.Scope.Name() == meta.RESTScopeNameNamespace {
			ri = b.dc.Resource(m.Resource).Namespace(r.Namespace)
		}
		live, err := ri.Get(ctx, r.Name, metav1.GetOptions{})
		if err != nil || live.GetLabels()[LabelApp] != app.Name || live.GetAnnotations()[AnnotationUID] != app.UID {
			continue
		}
		if live.GetDeletionTimestamp() != nil {
			continue
		}
		rs := r
		rs.Sync = "OutOfSync"
		rs.Message = "no longer in git"
		rs.Health, _ = HealthOf(live)
		out = append(out, orphan{res: rs, gvr: m.Resource, live: live})
	}
	return out
}

// ---- apply ----

func (e *Engine) applyAll(ctx context.Context, b *bundle, app kstore.Item[models.AppSpec], items []*planItem, orphans []orphan, prune bool, cluster kstore.Item[models.ClusterSpec]) (applied, pruned int, errs []string) {
	force := true
	if app.Spec.CreateNamespace {
		if _, err := b.cs.CoreV1().Namespaces().Get(ctx, app.Spec.Namespace, metav1.GetOptions{}); apierrors.IsNotFound(err) {
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: app.Spec.Namespace, Labels: map[string]string{"app.kubernetes.io/managed-by": "k8s-editor"}}}
			if _, err := b.cs.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
				errs = append(errs, "create namespace: "+shortErr(err))
				return
			}
		}
	}
	var todo []*planItem
	for _, it := range items {
		if it.res.Sync != "Synced" {
			todo = append(todo, it)
		}
	}
	apply := func(it *planItem) error {
		ri, err := it.client(b)
		if err != nil {
			return err
		}
		body, _ := json.Marshal(it.doc.Object)
		_, err = ri.Patch(ctx, it.res.Name, types.ApplyPatchType, body, metav1.PatchOptions{FieldManager: fieldManager, Force: &force})
		return err
	}
	var retry []*planItem
	for _, it := range todo {
		if err := apply(it); err != nil {
			// CRD or namespace created moments ago may not be visible to discovery yet
			if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
				retry = append(retry, it)
				continue
			}
			errs = append(errs, fmt.Sprintf("%s/%s: %s", it.res.Kind, it.res.Name, shortErr(err)))
			continue
		}
		applied++
		it.res.Sync = "Synced"
	}
	if len(retry) > 0 {
		b.mapper.Reset()
		time.Sleep(2 * time.Second)
		for _, it := range retry {
			it.mapped = false
			if err := apply(it); err != nil {
				errs = append(errs, fmt.Sprintf("%s/%s: %s", it.res.Kind, it.res.Name, shortErr(err)))
				continue
			}
			applied++
			it.res.Sync = "Synced"
		}
	}
	if len(errs) > 0 || !prune {
		return
	}
	for _, o := range orphans {
		// cluster-scoped prune needs the same explicit allowance as cluster-scoped apply
		if o.res.Namespace == "" && !app.Spec.AllowClusterScoped {
			errs = append(errs, fmt.Sprintf("prune %s/%s skipped: cluster-scoped resources are not allowed for this app", o.res.Kind, o.res.Name))
			continue
		}
		if o.res.Namespace != "" && o.res.Namespace != app.Spec.Namespace && !contains(app.Spec.AllowedNamespaces, o.res.Namespace) {
			continue
		}
		var ri dynamic.ResourceInterface = b.dc.Resource(o.gvr)
		if o.res.Namespace != "" {
			ri = b.dc.Resource(o.gvr).Namespace(o.res.Namespace)
		}
		bg := metav1.DeletePropagationBackground
		if err := ri.Delete(ctx, o.res.Name, metav1.DeleteOptions{PropagationPolicy: &bg}); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, fmt.Sprintf("prune %s/%s: %s", o.res.Kind, o.res.Name, shortErr(err)))
			continue
		}
		pruned++
	}
	return
}

// refreshLive re-reads health after an apply and rebuilds the inventory
// (pruned objects drop out of it).
func (e *Engine) refreshLive(ctx context.Context, b *bundle, items []*planItem, st *models.AppStatus) {
	var res []models.ResourceStatus
	var hs []string
	for _, it := range items {
		if ri, err := it.client(b); err == nil {
			if live, err := ri.Get(ctx, it.res.Name, metav1.GetOptions{}); err == nil {
				it.res.Health, it.res.Message = HealthOf(live)
			}
		}
		it.res.Sync = "Synced"
		res = append(res, it.res)
		hs = append(hs, it.res.Health)
	}
	sortResources(res)
	st.Resources = res
	st.Health = WorstHealth(hs)
}

func (e *Engine) auditSync(ctx context.Context, app kstore.Item[models.AppSpec], cluster kstore.Item[models.ClusterSpec], req Request, trigger string, h models.SyncHistory, ops []Op) {
	base := audit.Entry{Actor: "gitops:" + app.Name, ClusterName: cluster.Name, Namespace: app.Spec.Namespace}
	cid := cluster.ID()
	base.ClusterID = &cid
	if req.Actor != nil {
		base.UserID, base.UserEmail = &req.Actor.ID, req.Actor.Email
	}
	ok := h.Result == "Succeeded"
	e0 := base
	e0.Action, e0.Resource, e0.Allowed = "gitops."+trigger+"-sync", "application/"+app.Name, ok
	e0.Reason = fmt.Sprintf("rev %s: %s", short(h.Revision), h.Message)
	if ok {
		e0.Reason = fmt.Sprintf("rev %s: %s", short(h.Revision), h.Message)
	}
	e.audits.Log(ctx, e0)
	if len(ops) > 100 {
		ops = ops[:100]
	}
	for _, o := range ops {
		x := base
		x.Action, x.Resource, x.Namespace, x.Allowed = o.Verb, o.Resource, o.Namespace, ok
		x.Name = o.Name
		e.audits.Log(ctx, x)
	}
}

func short(rev string) string {
	if len(rev) > 8 {
		return rev[:8]
	}
	return rev
}

// WebhookRefresh is called after a verified push event.
func (e *Engine) WebhookRefresh(repo string) int { return e.TriggerRepo(repo) }

// Cascade deletes every live object in the app's inventory that still
// carries its tracking label + uid annotation. Used when an app is deleted
// with "delete resources".
func (e *Engine) Cascade(ctx context.Context, name string, authorize func([]Op) error, actor *models.User) (deleted int, errs []string, err error) {
	lk := e.lock(name)
	lk.Lock()
	defer lk.Unlock()
	app, ok := e.st.Apps.Get(name)
	if !ok {
		return 0, nil, errors.New("application not found")
	}
	cluster, ok := e.st.Clusters.Get(app.Spec.Cluster)
	if !ok {
		return 0, nil, errors.New("destination cluster not found")
	}
	imp := e.identity(app, actor, cluster.ID())
	b, err := e.bundle(ctx, cluster.Spec.ContextName, imp)
	if err != nil {
		return 0, nil, err
	}
	prior := decodeStatus(app.Status)
	var targets []orphan
	var ops []Op
	for _, r := range prior.Resources {
		m, merr := b.mapper.RESTMapping(schema.GroupKind{Group: r.Group, Kind: r.Kind}, r.Version)
		if merr != nil {
			continue
		}
		var ri dynamic.ResourceInterface = b.dc.Resource(m.Resource)
		if m.Scope.Name() == meta.RESTScopeNameNamespace {
			ri = b.dc.Resource(m.Resource).Namespace(r.Namespace)
		}
		live, gerr := ri.Get(ctx, r.Name, metav1.GetOptions{})
		if gerr != nil || live.GetLabels()[LabelApp] != app.Name || live.GetAnnotations()[AnnotationUID] != app.UID {
			continue
		}
		if r.Namespace == "" && !app.Spec.AllowClusterScoped && !(r.Kind == "Namespace" && r.Name == app.Spec.Namespace) {
			continue
		}
		targets = append(targets, orphan{res: r, gvr: m.Resource, live: live})
		ops = append(ops, Op{Verb: "delete", Resource: m.Resource.Resource, Kind: r.Kind, Namespace: r.Namespace, Name: r.Name})
	}
	if authorize != nil {
		if err := authorize(ops); err != nil {
			return 0, nil, err
		}
	}
	// delete in reverse apply order (workloads before config before namespaces)
	for i := len(targets) - 1; i >= 0; i-- {
		o := targets[i]
		var ri dynamic.ResourceInterface = b.dc.Resource(o.gvr)
		if o.res.Namespace != "" {
			ri = b.dc.Resource(o.gvr).Namespace(o.res.Namespace)
		}
		bg := metav1.DeletePropagationBackground
		if derr := ri.Delete(ctx, o.res.Name, metav1.DeleteOptions{PropagationPolicy: &bg}); derr != nil && !apierrors.IsNotFound(derr) {
			errs = append(errs, fmt.Sprintf("%s/%s: %s", o.res.Kind, o.res.Name, shortErr(derr)))
			continue
		}
		deleted++
	}
	cid := cluster.ID()
	ent := audit.Entry{Actor: "gitops:" + name, ClusterID: &cid, ClusterName: cluster.Name, Action: "gitops.cascade-delete",
		Resource: "application/" + name, Namespace: app.Spec.Namespace, Allowed: len(errs) == 0, Reason: fmt.Sprintf("%d deleted, %d failed", deleted, len(errs))}
	if actor != nil {
		ent.UserID, ent.UserEmail = &actor.ID, actor.Email
	}
	e.audits.Log(ctx, ent)
	return deleted, errs, nil
}
