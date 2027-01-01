// Package kstore keeps all control-plane state (users, roles, clusters,
// bindings, policies, repositories, applications) in Kubernetes custom
// resources of group k8seditor.io, read through shared informers.
package kstore

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"

	"github.com/kodemillhq/simple-k8s/internal/models"
)

const (
	Group   = "k8seditor.io"
	Version = "v1"
)

type Kind struct{ Plural, Singular, Kind string }

var (
	KUsers    = Kind{"editorusers", "editoruser", "EditorUser"}
	KRoles    = Kind{"editorroles", "editorrole", "EditorRole"}
	KTokens   = Kind{"editortokens", "editortoken", "EditorToken"}
	KClusters = Kind{"editorclusters", "editorcluster", "EditorCluster"}
	KBindings = Kind{"clusterbindings", "clusterbinding", "ClusterBinding"}
	KPolicies = Kind{"safetypolicies", "safetypolicy", "SafetyPolicy"}
	KCreds    = Kind{"editorcredentials", "editorcredential", "EditorCredential"}
	KRepos    = Kind{"repositories", "repository", "Repository"}
	KApps     = Kind{"applications", "application", "Application"}
	KChanges  = Kind{"changerequests", "changerequest", "ChangeRequest"}
	allKinds  = []Kind{KUsers, KRoles, KTokens, KClusters, KBindings, KPolicies, KCreds, KRepos, KApps, KChanges}
)

func (k Kind) GVR() schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: Group, Version: Version, Resource: k.Plural}
}

type Store struct {
	dyn  dynamic.Interface
	core kubernetes.Interface
	ns   string // namespace for Secrets / ConfigMaps

	inf map[string]cache.SharedIndexInformer

	Users    *Repo[models.UserSpec]
	Roles    *Repo[models.RoleSpec]
	Tokens   *Repo[models.TokenSpec]
	Clusters *Repo[models.ClusterSpec]
	Bindings *Repo[models.BindingSpec]
	Policies *Repo[models.PolicySpec]
	Creds    *Repo[models.CredentialSpec]
	Repos    *Repo[models.RepoSpec]
	Apps     *Repo[models.AppSpec]
	Changes  *Repo[models.ChangeRequestSpec]
}

// New builds a store over the home cluster. It does not touch the cluster
// until Start is called.
func New(cfg *rest.Config, namespace string) (*Store, error) {
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	core, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return NewWithClients(dyn, core, namespace), nil
}

func NewWithClients(dyn dynamic.Interface, core kubernetes.Interface, namespace string) *Store {
	s := &Store{dyn: dyn, core: core, ns: namespace, inf: map[string]cache.SharedIndexInformer{}}
	s.Users = newRepo[models.UserSpec](s, KUsers)
	s.Roles = newRepo[models.RoleSpec](s, KRoles)
	s.Tokens = newRepo[models.TokenSpec](s, KTokens)
	s.Clusters = newRepo[models.ClusterSpec](s, KClusters)
	s.Bindings = newRepo[models.BindingSpec](s, KBindings)
	s.Policies = newRepo[models.PolicySpec](s, KPolicies)
	s.Creds = newRepo[models.CredentialSpec](s, KCreds)
	s.Repos = newRepo[models.RepoSpec](s, KRepos)
	s.Apps = newRepo[models.AppSpec](s, KApps)
	s.Changes = newRepo[models.ChangeRequestSpec](s, KChanges)
	return s
}

func (s *Store) Namespace() string { return s.ns }

// Start installs CRDs + namespace, starts informers and waits for sync.
func (s *Store) Start(ctx context.Context, installCRDs bool) error {
	if installCRDs {
		if err := s.ensureCRDs(ctx); err != nil {
			return fmt.Errorf("install CRDs: %w", err)
		}
	}
	if err := s.ensureNamespace(ctx); err != nil {
		return fmt.Errorf("ensure namespace %s: %w", s.ns, err)
	}
	factory := dynamicinformer.NewFilteredDynamicSharedInformerFactory(s.dyn, 0, metav1.NamespaceAll, nil)
	for _, k := range allKinds {
		inf := factory.ForResource(k.GVR()).Informer()
		if err := inf.AddIndexers(cache.Indexers{"uid": func(obj any) ([]string, error) {
			u, ok := obj.(*unstructured.Unstructured)
			if !ok {
				return nil, nil
			}
			return []string{string(u.GetUID())}, nil
		}}); err != nil {
			return err
		}
		s.inf[k.Plural] = inf
	}
	factory.Start(ctx.Done())
	syncCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for plural, inf := range s.inf {
		if !cache.WaitForCacheSync(syncCtx.Done(), inf.HasSynced) {
			return fmt.Errorf("informer %s did not sync (are the CRDs installed and RBAC granted?)", plural)
		}
	}
	return nil
}

func (s *Store) ensureNamespace(ctx context.Context) error {
	_, err := s.core.CoreV1().Namespaces().Get(ctx, s.ns, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	_, err = s.core.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: s.ns}}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

func (s *Store) ensureCRDs(ctx context.Context) error {
	crdGVR := schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
	for _, k := range allKinds {
		crd := crdFor(k)
		body, _ := json.Marshal(crd.Object)
		force := true
		if _, err := s.dyn.Resource(crdGVR).Patch(ctx, crd.GetName(), types.ApplyPatchType, body,
			metav1.PatchOptions{FieldManager: "k8s-editor", Force: &force}); err != nil {
			return fmt.Errorf("%s: %w", crd.GetName(), err)
		}
	}
	for _, k := range allKinds {
		name := k.Plural + "." + Group
		err := wait.PollUntilContextTimeout(ctx, 500*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
			u, err := s.dyn.Resource(crdGVR).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return false, nil
			}
			conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
			for _, c := range conds {
				m, _ := c.(map[string]any)
				if m["type"] == "Established" && m["status"] == "True" {
					return true, nil
				}
			}
			return false, nil
		})
		if err != nil {
			return fmt.Errorf("CRD %s not established: %w", name, err)
		}
	}
	return nil
}

func crdFor(k Kind) *unstructured.Unstructured {
	preserve := map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata":   map[string]any{"name": k.Plural + "." + Group},
		"spec": map[string]any{
			"group": Group,
			"scope": "Cluster",
			"names": map[string]any{"plural": k.Plural, "singular": k.Singular, "kind": k.Kind, "listKind": k.Kind + "List"},
			"versions": []any{map[string]any{
				"name": Version, "served": true, "storage": true,
				"subresources": map[string]any{"status": map[string]any{}},
				"schema": map[string]any{"openAPIV3Schema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"spec": preserve, "status": preserve},
				}},
			}},
		},
	}}
}

// ---- Secrets & settings (never served through the informer cache) ----

func (s *Store) GetSecret(ctx context.Context, name string) (map[string]string, error) {
	sec, err := s.core.CoreV1().Secrets(s.ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for k, v := range sec.Data {
		out[k] = string(v)
	}
	return out, nil
}

func (s *Store) PutSecret(ctx context.Context, name string, data map[string]string) error {
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: s.ns, Labels: map[string]string{"app.kubernetes.io/managed-by": "k8s-editor"}},
		Type:       corev1.SecretTypeOpaque,
	}
	withData(sec, data)
	_, err := s.core.CoreV1().Secrets(s.ns).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = s.core.CoreV1().Secrets(s.ns).Create(ctx, sec, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	_, err = s.core.CoreV1().Secrets(s.ns).Update(ctx, sec, metav1.UpdateOptions{})
	return err
}

func withData(sec *corev1.Secret, data map[string]string) *corev1.Secret {
	sec.StringData = nil
	sec.Data = map[string][]byte{}
	for k, v := range data {
		sec.Data[k] = []byte(v)
	}
	return sec
}

func (s *Store) DeleteSecret(ctx context.Context, name string) error {
	err := s.core.CoreV1().Secrets(s.ns).Delete(ctx, name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

const settingsCM = "k8s-editor-settings"

func (s *Store) GetSetting(ctx context.Context, key string) (string, bool) {
	cm, err := s.core.CoreV1().ConfigMaps(s.ns).Get(ctx, settingsCM, metav1.GetOptions{})
	if err != nil {
		return "", false
	}
	v, ok := cm.Data[key]
	return v, ok
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	cms := s.core.CoreV1().ConfigMaps(s.ns)
	cm, err := cms.Get(ctx, settingsCM, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: settingsCM, Namespace: s.ns},
			Data:       map[string]string{key: value},
		}, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[key] = value
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

// ---- generic typed repository ----

type Item[T any] struct {
	Name      string
	UID       string
	Spec      T
	Status    json.RawMessage
	CreatedAt time.Time
	// ResourceVersion is for optimistic locking, see SetStatusAt.
	ResourceVersion string
}

func (i Item[T]) ID() uuid.UUID {
	id, _ := uuid.Parse(i.UID)
	return id
}

type Repo[T any] struct {
	s    *Store
	kind Kind
}

func newRepo[T any](s *Store, k Kind) *Repo[T] { return &Repo[T]{s: s, kind: k} }

func (r *Repo[T]) informer() cache.SharedIndexInformer { return r.s.inf[r.kind.Plural] }

func (r *Repo[T]) decode(u *unstructured.Unstructured) Item[T] {
	it := Item[T]{Name: u.GetName(), UID: string(u.GetUID()), ResourceVersion: u.GetResourceVersion(), CreatedAt: u.GetCreationTimestamp().Time}
	if raw, err := json.Marshal(u.Object["spec"]); err == nil {
		_ = json.Unmarshal(raw, &it.Spec)
	}
	if st, ok := u.Object["status"]; ok {
		it.Status, _ = json.Marshal(st)
	}
	return it
}

func (r *Repo[T]) List() []Item[T] {
	inf := r.informer()
	if inf == nil {
		return nil
	}
	objs := inf.GetStore().List()
	out := make([]Item[T], 0, len(objs))
	for _, o := range objs {
		if u, ok := o.(*unstructured.Unstructured); ok {
			out = append(out, r.decode(u))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Repo[T]) Get(name string) (Item[T], bool) {
	inf := r.informer()
	if inf == nil {
		return Item[T]{}, false
	}
	o, exists, _ := inf.GetStore().GetByKey(name)
	if !exists {
		return Item[T]{}, false
	}
	u, ok := o.(*unstructured.Unstructured)
	if !ok {
		return Item[T]{}, false
	}
	return r.decode(u), true
}

func (r *Repo[T]) ByUID(uid string) (Item[T], bool) {
	inf := r.informer()
	if inf == nil || uid == "" {
		return Item[T]{}, false
	}
	objs, err := inf.GetIndexer().ByIndex("uid", uid)
	if err != nil || len(objs) == 0 {
		return Item[T]{}, false
	}
	u, ok := objs[0].(*unstructured.Unstructured)
	if !ok {
		return Item[T]{}, false
	}
	return r.decode(u), true
}

func toMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(raw, &m)
}

func (r *Repo[T]) Create(ctx context.Context, name string, spec T) (Item[T], error) {
	m, err := toMap(spec)
	if err != nil {
		return Item[T]{}, err
	}
	u := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": Group + "/" + Version,
		"kind":       r.kind.Kind,
		"metadata":   map[string]any{"name": name},
		"spec":       m,
	}}
	out, err := r.s.dyn.Resource(r.kind.GVR()).Create(ctx, u, metav1.CreateOptions{FieldManager: "k8s-editor"})
	if err != nil {
		return Item[T]{}, err
	}
	_ = r.informer().GetStore().Add(out)
	return r.decode(out), nil
}

func (r *Repo[T]) Update(ctx context.Context, name string, spec T) (Item[T], error) {
	m, err := toMap(spec)
	if err != nil {
		return Item[T]{}, err
	}
	patch, _ := json.Marshal([]map[string]any{{"op": "add", "path": "/spec", "value": m}})
	out, err := r.s.dyn.Resource(r.kind.GVR()).Patch(ctx, name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: "k8s-editor"})
	if err != nil {
		return Item[T]{}, err
	}
	_ = r.informer().GetStore().Update(out)
	return r.decode(out), nil
}

func (r *Repo[T]) SetStatus(ctx context.Context, name string, status any) error {
	return r.SetStatusAt(ctx, name, "", status)
}

// SetStatusAt is SetStatus that fails with a conflict when the object is no
// longer at resourceVersion. An empty version skips that check.
func (r *Repo[T]) SetStatusAt(ctx context.Context, name, resourceVersion string, status any) error {
	m, err := toMap(status)
	if err != nil {
		return err
	}
	ops := []map[string]any{{"op": "add", "path": "/status", "value": m}}
	if resourceVersion != "" {
		ops = append(ops, map[string]any{"op": "add", "path": "/metadata/resourceVersion", "value": resourceVersion})
	}
	patch, _ := json.Marshal(ops)
	out, err := r.s.dyn.Resource(r.kind.GVR()).Patch(ctx, name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: "k8s-editor"}, "status")
	if err != nil {
		return err
	}
	_ = r.informer().GetStore().Update(out)
	return nil
}

func (r *Repo[T]) Delete(ctx context.Context, name string) error {
	err := r.s.dyn.Resource(r.kind.GVR()).Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if o, exists, _ := r.informer().GetStore().GetByKey(name); exists {
		_ = r.informer().GetStore().Delete(o)
	}
	return nil
}

func IsAlreadyExists(err error) bool { return apierrors.IsAlreadyExists(err) }
func IsNotFound(err error) bool      { return apierrors.IsNotFound(err) }
func IsConflict(err error) bool      { return apierrors.IsConflict(err) }
