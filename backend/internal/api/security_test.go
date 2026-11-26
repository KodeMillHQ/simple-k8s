package api

import (
	"context"
	"github.com/go-chi/chi/v5"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
	"github.com/kodemillhq/simple-k8s/internal/policy"
)

func newTestServer(t *testing.T) (*Server, *kstore.Store) {
	st := kstore.NewFake(t)
	ctx := context.Background()
	if err := auth.Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	svc := auth.NewService(st, "s")
	return &Server{st: st, auth: svc, policy: policy.NewEngine(st)}, st
}

func TestValidateAppBoundsIdentityAndNamespace(t *testing.T) {
	ctx := context.Background()
	s, st := newTestServer(t)
	_, _ = st.Repos.Create(ctx, "r", models.RepoSpec{URL: "https://x/y", Type: "none"})
	_, _ = st.Clusters.Create(ctx, "prod", models.ClusterSpec{Name: "prod", IsActive: true})
	_, _ = st.Bindings.Create(ctx, kstore.BindingName("prod", "operator"), models.BindingSpec{
		Cluster: "prod", Role: "operator", K8sGroups: []string{"operators"}, AllowedNamespaces: []string{"dev"}})

	// an app manager who is NOT an admin (operator + apps:manage via a custom role)
	_, _ = st.Roles.Create(ctx, "app-mgr", models.RoleSpec{Permissions: []string{"apps:manage"}})
	mgr := &models.User{Roles: []string{"operator", "app-mgr"}, Permissions: []string{"apps:manage", "apps:sync", "apps:read"}}

	base := func() models.AppSpec {
		return models.AppSpec{Repo: "r", Cluster: "prod", Namespace: "dev", Source: models.SourceSpec{Type: "yaml"}}
	}

	// escalation attempt: impersonate system:masters
	evil := base()
	evil.SyncIdentity = models.SyncIdentity{Groups: []string{"system:masters"}}
	if err := s.validateApp(ctx, mgr, &evil, nil); err == nil || !strings.Contains(err.Error(), "own Kubernetes identity") {
		t.Fatalf("system:masters must be refused, got %v", err)
	}
	// namespace outside the actor's allow list
	kube := base()
	kube.Namespace = "kube-system"
	if err := s.validateApp(ctx, mgr, &kube, nil); err == nil || !strings.Contains(err.Error(), "allowed namespaces") {
		t.Fatalf("kube-system must be refused, got %v", err)
	}
	// empty identity defaults to the actor's own binding identity
	ok := base()
	if err := s.validateApp(ctx, mgr, &ok, nil); err != nil {
		t.Fatalf("own identity should pass: %v", err)
	}
	if len(ok.SyncIdentity.Groups) != 1 || ok.SyncIdentity.Groups[0] != "operators" {
		t.Fatalf("identity not defaulted: %+v", ok.SyncIdentity)
	}
	// switching an existing app to API credentials / another identity on update
	prev := ok
	upd := ok
	upd.SyncIdentity = models.SyncIdentity{Username: "cluster-admin"}
	if err := s.validateApp(ctx, mgr, &upd, &prev); err == nil {
		t.Fatal("changing identity must be refused")
	}
	// a manager with no binding on the cluster cannot create at all
	nobody := &models.User{Roles: []string{"app-mgr"}, Permissions: []string{"apps:manage"}}
	n := base()
	if err := s.validateApp(ctx, nobody, &n, nil); err == nil {
		t.Fatal("no binding must be refused")
	}
	// admins are unrestricted
	admin := &models.User{Roles: []string{"platform-admin"}, Permissions: []string{"*"}}
	a := base()
	a.SyncIdentity = models.SyncIdentity{Groups: []string{"anything"}}
	if err := s.validateApp(ctx, admin, &a, nil); err != nil {
		t.Fatalf("admin: %v", err)
	}
}

func TestUserManagerCannotTakeOverMorePrivilegedUsers(t *testing.T) {
	ctx := context.Background()
	s, st := newTestServer(t)
	_, _ = st.Roles.Create(ctx, "people-mgr", models.RoleSpec{Permissions: []string{"users:manage"}})
	// a group an admin mapped to a powerful role
	adminRole, _ := st.Roles.Get("platform-admin")
	_ = adminRole
	opRole, _ := st.Roles.Get("operator")
	opRole.Spec.OIDCGroups = []string{"sre"}
	_, _ = st.Roles.Update(ctx, "operator", opRole.Spec)

	mgrItem, _ := st.Users.Create(ctx, "mgr", models.UserSpec{Email: "m@x", IsActive: true, Roles: []string{"people-mgr"}})
	mgr := s.auth.BuildUser(mgrItem)
	adminItem, _ := st.Users.Create(ctx, "adm", models.UserSpec{Email: "a@x", IsActive: true, Roles: []string{"platform-admin"}})

	// reset password / edit / delete a platform-admin
	if err := s.dominates(mgr, adminItem.Spec, adminItem.Spec, adminItem.Name, adminItem.UID); err == nil {
		t.Fatal("people-mgr must not be able to modify a platform-admin")
	}
	// self-escalation through a group mapped to a role with more permissions
	newSpec := mgrItem.Spec
	newSpec.Groups = []string{"sre"}
	if err := s.dominates(mgr, mgrItem.Spec, newSpec, mgrItem.Name, mgrItem.UID); err == nil {
		t.Fatal("joining a group that maps to operator must be refused (mgr lacks workloads:write)")
	}
	// harmless edit of a peer with equal/lower privileges is fine
	peer, _ := st.Users.Create(ctx, "peer", models.UserSpec{Email: "p@x", IsActive: true, Roles: []string{"people-mgr"}})
	if err := s.dominates(mgr, peer.Spec, peer.Spec, peer.Name, peer.UID); err != nil {
		t.Fatalf("equal-privilege edit should pass: %v", err)
	}
	// and an admin can modify anyone
	adm := s.auth.BuildUser(adminItem)
	if err := s.dominates(adm, mgrItem.Spec, newSpec, mgrItem.Name, mgrItem.UID); err != nil {
		t.Fatalf("admin should dominate: %v", err)
	}
}

func TestTokenDiesWithItsOwner(t *testing.T) {
	ctx := context.Background()
	_, st := newTestServer(t)
	svc := auth.NewService(st, "s")
	u, _ := svc.Register(ctx, "owner@x", "Owner", "pw", []string{"viewer"})
	plain := auth.TokenPrefix + "abc"
	_, _ = st.Tokens.Create(ctx, "t-ci", models.TokenSpec{Name: "ci", Owner: "owner@x", Roles: []string{"viewer"}, TokenHash: kstore.HashToken(plain)})
	_ = u
	// the middleware path: build via a request
	if _, err := tokenAuth(svc, plain); err != nil {
		t.Fatalf("token should work while owner is active: %v", err)
	}
	it, _ := st.Users.Get(kstore.UserName("owner@x"))
	it.Spec.IsActive = false
	_, _ = st.Users.Update(ctx, it.Name, it.Spec)
	if _, err := tokenAuth(svc, plain); err == nil {
		t.Fatal("token must stop working when its owner is disabled")
	}
	_ = st.Users.Delete(ctx, it.Name)
	if _, err := tokenAuth(svc, plain); err == nil {
		t.Fatal("token must stop working when its owner is deleted")
	}
}

func tokenAuth(svc *auth.Service, plain string) (*models.User, error) {
	return svc.AuthenticateToken(plain)
}

func TestCredentialValidation(t *testing.T) {
	bad := credentialBody{Type: "ssh", SSHPrivateKey: "not a key", InsecureSkipHostKey: true}
	if _, err := bad.merge(nil); err == nil {
		t.Fatal("garbage SSH key must be rejected at save time")
	}
	nopw := credentialBody{Type: "https"}
	if _, err := nopw.merge(nil); err == nil {
		t.Fatal("https credential needs a password/token")
	}
	keep := credentialBody{Type: "https"}
	sec, err := keep.merge(map[string]string{"token": "old"})
	if err != nil || sec["token"] != "old" {
		t.Fatalf("update without a new secret must keep the old one: %v %v", sec, err)
	}
	if _, err := (&credentialBody{Type: "weird"}).merge(nil); err == nil {
		t.Fatal("unknown type accepted")
	}
}

func TestCredentialAcceptsRealSSHKey(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", dir+"/k").CombinedOutput(); err != nil {
		t.Skipf("ssh-keygen unavailable: %v %s", err, out)
	}
	key, _ := os.ReadFile(dir + "/k")
	b := credentialBody{Type: "ssh", SSHPrivateKey: string(key), KnownHosts: "github.com ssh-ed25519 AAAA"}
	if _, err := b.merge(nil); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if _, err := (&credentialBody{Type: "ssh", SSHPrivateKey: string(key)}).merge(nil); err == nil {
		t.Fatal("ssh without known_hosts and without explicit skip must be rejected")
	}
}

func TestRenameClusterKeepsContextAndSlug(t *testing.T) {
	ctx := context.Background()
	s, st := newTestServer(t)
	a, _ := st.Clusters.Create(ctx, "default", models.ClusterSpec{Name: "default", ContextName: "default", IsActive: true})
	_, _ = st.Clusters.Create(ctx, "other", models.ClusterSpec{Name: "Staging", ContextName: "other", IsActive: true})
	call := func(body string) *httptest.ResponseRecorder {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("clusterID", a.UID)
		req := httptest.NewRequest("PUT", "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
		w := httptest.NewRecorder()
		s.renameCluster(w, req)
		return w
	}
	if w := call(`{"name":"Production"}`); w.Code != 200 {
		t.Fatalf("rename failed: %d %s", w.Code, w.Body)
	}
	got, _ := st.Clusters.Get("default") // CR name (slug) is unchanged
	if got.Spec.Name != "Production" || got.Spec.ContextName != "default" {
		t.Fatalf("unexpected spec after rename: %+v", got.Spec)
	}
	if w := call(`{"name":"staging"}`); w.Code != 409 {
		t.Fatalf("duplicate display name must conflict, got %d", w.Code)
	}
	if w := call(`{"name":"  "}`); w.Code != 400 {
		t.Fatalf("blank name must be rejected, got %d", w.Code)
	}
}

func TestBuildAPIResources(t *testing.T) {
	lists := []*metav1.APIResourceList{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{
			{Name: "services", Kind: "Service", Namespaced: true, ShortNames: []string{"svc"}, Verbs: []string{"get", "list", "create"}},
			{Name: "secrets", Kind: "Secret", Namespaced: true, Verbs: []string{"get", "list"}},
			{Name: "pods/log", Kind: "Pod", Namespaced: true, Verbs: []string{"get"}},
			{Name: "bindings", Kind: "Binding", Namespaced: true, Verbs: []string{"create"}},
			{Name: "nodes", Kind: "Node", Verbs: []string{"get", "list"}},
		}},
		{GroupVersion: "apps/v1", APIResources: []metav1.APIResource{
			{Name: "deployments", Kind: "Deployment", Namespaced: true, ShortNames: []string{"deploy"}, Verbs: []string{"get", "list"}},
		}},
		{GroupVersion: "autoscaling/v2", APIResources: []metav1.APIResource{
			{Name: "horizontalpodautoscalers", Kind: "HorizontalPodAutoscaler", Namespaced: true, ShortNames: []string{"hpa"}, Verbs: []string{"get", "list"}},
		}},
		{GroupVersion: "autoscaling/v1", APIResources: []metav1.APIResource{ // older duplicate of the same type
			{Name: "horizontalpodautoscalers", Kind: "HorizontalPodAutoscaler", Namespaced: true, Verbs: []string{"get", "list"}},
		}},
	}
	got := buildAPIResources(lists)
	byKind := map[string]apiResourceDTO{}
	for _, g := range got {
		byKind[g.Kind] = g
	}
	for _, bad := range []string{"Secret", "Binding"} {
		if _, ok := byKind[bad]; ok {
			t.Errorf("%s must be filtered out", bad)
		}
	}
	if len(got) != 4 { // Service, Node, Deployment, HPA (once)
		t.Fatalf("expected 4 types, got %d: %+v", len(got), got)
	}
	if h := byKind["HorizontalPodAutoscaler"]; h.APIVersion != "autoscaling/v2" || h.ShortNames[0] != "hpa" || !h.Namespaced {
		t.Errorf("preferred version / short names wrong: %+v", h)
	}
	if byKind["Node"].Namespaced || byKind["Deployment"].Group != "apps" || byKind["Service"].ShortNames[0] != "svc" {
		t.Errorf("scope/group wrong: %+v", byKind)
	}
}
