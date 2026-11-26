//go:build e2e

package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
	"github.com/kodemillhq/simple-k8s/internal/policy"
)

type gitRepo struct {
	t    *testing.T
	dir  string
	repo *git.Repository
}

func newGitRepo(t *testing.T) *gitRepo {
	dir := t.TempDir()
	r, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	return &gitRepo{t: t, dir: dir, repo: r}
}

func (g *gitRepo) write(rel, body string) {
	p := filepath.Join(g.dir, rel)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if body == "" {
		_ = os.Remove(p)
		return
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		g.t.Fatal(err)
	}
}

func (g *gitRepo) commit(msg string) string {
	w, _ := g.repo.Worktree()
	if _, err := w.Add("."); err != nil {
		g.t.Fatal(err)
	}
	// removed files
	st, _ := w.Status()
	for f, s := range st {
		if s.Worktree == git.Deleted {
			_, _ = w.Remove(f)
		}
	}
	h, err := w.Commit(msg, &git.CommitOptions{Author: &object.Signature{Name: "t", Email: "t@t", When: time.Now()}})
	if err != nil {
		g.t.Fatal(err)
	}
	return h.String()
}

type env struct {
	ctx context.Context
	st  *kstore.Store
	e   *Engine
	cs  kubernetes.Interface
}

func setup(t *testing.T) *env {
	kc := os.Getenv("E2E_KUBECONFIG")
	if kc == "" {
		t.Skip("E2E_KUBECONFIG not set")
	}
	allowLocal = true
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg, _, err := k8s.HomeConfig(kc, "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := kstore.New(cfg, "k8s-editor-e2e")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Start(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := auth.Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	km, err := k8s.NewManager(kc)
	if err != nil {
		t.Fatal(err)
	}
	e := New(st, km, policy.NewEngine(st), nil, t.TempDir())
	rc, _ := clientcmd.BuildConfigFromFlags("", kc)
	cs, _ := kubernetes.NewForConfig(rc)
	if _, err := st.Clusters.Get("local"); false {
		_ = err
	}
	if _, ok := st.Clusters.Get("local"); !ok {
		if _, err := st.Clusters.Create(ctx, "local", models.ClusterSpec{Name: "local", ContextName: "default", IsActive: true}); err != nil {
			t.Fatal(err)
		}
	}
	return &env{ctx: ctx, st: st, e: e, cs: cs}
}

func (v *env) addRepo(t *testing.T, name, dir string) {
	if _, err := v.st.Repos.Create(v.ctx, name, models.RepoSpec{URL: dir, Type: "none"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = v.st.Repos.Delete(context.Background(), name) })
}

func (v *env) addApp(t *testing.T, name string, spec models.AppSpec) {
	spec.Cluster = "local"
	if _, err := v.st.Apps.Create(v.ctx, name, spec); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = v.st.Apps.Delete(context.Background(), name)
		_ = v.cs.CoreV1().Namespaces().Delete(context.Background(), spec.Namespace, metav1.DeleteOptions{})
	})
}

func (v *env) status(name string) models.AppStatus {
	it, _ := v.st.Apps.Get(name)
	return decodeStatus(it.Status)
}

func (v *env) cm(ns, name string) (string, bool) {
	c, err := v.cs.CoreV1().ConfigMaps(ns).Get(v.ctx, name, metav1.GetOptions{})
	if err != nil {
		return "", false
	}
	return c.Data["k"], true
}

const cmYAML = `apiVersion: v1
kind: ConfigMap
metadata:
  name: cfg
data:
  k: "%s"
`

func cmDoc(val string) string { return strings.Replace(cmYAML, "%s", val, 1) }

const svcYAML = `apiVersion: v1
kind: Service
metadata:
  name: web
spec:
  selector: {app: web}
  ports: [{port: 80}]
`

func TestE2EYAMLSyncPruneDriftRollback(t *testing.T) {
	v := setup(t)
	g := newGitRepo(t)
	g.write("app/cm.yaml", cmDoc("one"))
	g.write("app/svc.yaml", svcYAML)
	rev1 := g.commit("v1")
	v.addRepo(t, "yamlrepo", g.dir)
	v.addApp(t, "yamlapp", models.AppSpec{Repo: "yamlrepo", Path: "app", Namespace: "e2e-yaml", CreateNamespace: true,
		Source: models.SourceSpec{Type: "yaml"}, Sync: models.SyncPolicy{Automated: false, Prune: true}})

	// refresh only: nothing applied, OutOfSync
	st, err := v.e.Reconcile(v.ctx, "yamlapp", Request{Mode: "refresh"})
	if err != nil || st.Sync != "OutOfSync" || st.Revision != rev1 {
		t.Fatalf("refresh: %+v %v", st, err)
	}
	if _, ok := v.cm("e2e-yaml", "cfg"); ok {
		t.Fatal("refresh must not apply")
	}
	if len(v.e.Diffs("yamlapp")) != 2 {
		t.Fatalf("expected 2 diffs, got %d", len(v.e.Diffs("yamlapp")))
	}

	// manual sync (authorize hook sees both creates)
	var seen []Op
	st, err = v.e.Reconcile(v.ctx, "yamlapp", Request{Mode: "sync", Authorize: func(ops []Op) error { seen = ops; return nil }})
	if err != nil || st.Sync != "Synced" || st.SyncedRevision != rev1 {
		t.Fatalf("sync: %+v %v", st, err)
	}
	if len(seen) != 2 || seen[0].Verb != "create" {
		t.Fatalf("authorize ops: %+v", seen)
	}
	if val, _ := v.cm("e2e-yaml", "cfg"); val != "one" {
		t.Fatalf("cm = %q", val)
	}
	if len(st.History) != 1 || st.History[0].Result != "Succeeded" || st.History[0].Trigger != "manual" {
		t.Fatalf("history: %+v", st.History)
	}
	// tracking metadata present
	c, _ := v.cs.CoreV1().ConfigMaps("e2e-yaml").Get(v.ctx, "cfg", metav1.GetOptions{})
	if c.Labels[LabelApp] != "yamlapp" || c.Annotations[AnnotationUID] == "" {
		t.Fatalf("tracking metadata missing: %v %v", c.Labels, c.Annotations)
	}

	// second refresh is Synced (no spurious drift from SSA dry-run compare)
	st, _ = v.e.Reconcile(v.ctx, "yamlapp", Request{Mode: "refresh"})
	if st.Sync != "Synced" {
		t.Fatalf("expected Synced, got %s: %+v", st.Sync, st.Resources)
	}

	// authorize denial blocks the sync and leaves the cluster alone
	g.write("app/cm.yaml", cmDoc("two"))
	g.write("app/svc.yaml", "") // removed from git
	rev2 := g.commit("v2")
	if _, err := v.e.Reconcile(v.ctx, "yamlapp", Request{Mode: "sync", Authorize: func([]Op) error { return os.ErrPermission }}); err == nil {
		t.Fatal("authorize error must abort")
	}
	if val, _ := v.cm("e2e-yaml", "cfg"); val != "one" {
		t.Fatal("denied sync must not apply")
	}

	// turn on auto + prune: the poll applies the change and prunes the service
	it, _ := v.st.Apps.Get("yamlapp")
	it.Spec.Sync = models.SyncPolicy{Automated: true, Prune: true, SelfHeal: true}
	_, _ = v.st.Apps.Update(v.ctx, "yamlapp", it.Spec)
	st, err = v.e.Reconcile(v.ctx, "yamlapp", Request{Mode: "auto"})
	if err != nil || st.SyncedRevision != rev2 {
		t.Fatalf("auto: %+v %v", st, err)
	}
	if val, _ := v.cm("e2e-yaml", "cfg"); val != "two" {
		t.Fatalf("auto-sync did not apply: %q", val)
	}
	if _, err := v.cs.CoreV1().Services("e2e-yaml").Get(v.ctx, "web", metav1.GetOptions{}); err == nil {
		t.Fatal("service should have been pruned")
	}

	// drift + self-heal
	c, _ = v.cs.CoreV1().ConfigMaps("e2e-yaml").Get(v.ctx, "cfg", metav1.GetOptions{})
	c.Data["k"] = "tampered"
	if _, err := v.cs.CoreV1().ConfigMaps("e2e-yaml").Update(v.ctx, c, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	st, err = v.e.Reconcile(v.ctx, "yamlapp", Request{Mode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if val, _ := v.cm("e2e-yaml", "cfg"); val != "two" {
		t.Fatalf("self-heal did not revert: %q (status %+v)", val, st)
	}

	// an unrelated object (no tracking metadata) with the same name as a pruned one is never deleted
	// rollback to rev1: pauses auto-sync, restores v1
	st, err = v.e.Reconcile(v.ctx, "yamlapp", Request{Mode: "rollback", Revision: rev1, PauseAuto: true})
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if val, _ := v.cm("e2e-yaml", "cfg"); val != "one" {
		t.Fatalf("rollback: cm=%q", val)
	}
	it, _ = v.st.Apps.Get("yamlapp")
	if it.Spec.Sync.Automated {
		t.Fatal("rollback must pause auto-sync")
	}
	if st.SyncedRevision != rev1 || st.History[0].Trigger != "rollback" {
		t.Fatalf("status after rollback: %+v", st)
	}
	// with auto paused the poll does not undo the rollback
	_, _ = v.e.Reconcile(v.ctx, "yamlapp", Request{Mode: "auto"})
	if val, _ := v.cm("e2e-yaml", "cfg"); val != "one" {
		t.Fatalf("poll undid rollback: %q", val)
	}

	// observability
	nodes, err := v.e.Tree(v.ctx, "yamlapp")
	if err != nil || len(nodes) == 0 {
		t.Fatalf("tree: %v %v", nodes, err)
	}
	if _, err := v.e.Events(v.ctx, "yamlapp"); err != nil {
		t.Fatal(err)
	}
	d, err := v.e.Detail(v.ctx, "yamlapp", "ConfigMap", "e2e-yaml", "cfg")
	if err != nil || !strings.Contains(d.YAML, "k: one") || strings.Contains(d.YAML, "managedFields") {
		t.Fatalf("detail: %v %+v", err, d)
	}
	if _, err := v.e.Detail(v.ctx, "yamlapp", "ConfigMap", "kube-system", "kube-root-ca.crt"); err == nil {
		t.Fatal("detail must refuse objects outside the application")
	}

	// cascade
	n, errs, err := v.e.Cascade(v.ctx, "yamlapp", nil, nil)
	if err != nil || len(errs) > 0 || n == 0 {
		t.Fatalf("cascade: %d %v %v", n, errs, err)
	}
	if _, ok := v.cm("e2e-yaml", "cfg"); ok {
		t.Fatal("cascade left the configmap")
	}
}

func TestE2EGuardrails(t *testing.T) {
	v := setup(t)
	g := newGitRepo(t)
	g.write("bad/other-ns.yaml", strings.Replace(cmDoc("x"), "name: cfg", "name: cfg\n  namespace: kube-system", 1))
	g.write("cluster/role.yaml", "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata:\n  name: e2e-test-role\nrules: []\n")
	g.write("editor/own.yaml", strings.Replace(cmDoc("x"), "name: cfg", "name: cfg\n  namespace: k8s-editor-e2e", 1))
	g.write("escape/x.yaml", cmDoc("x"))
	g.commit("bad")
	v.addRepo(t, "badrepo", g.dir)
	cases := map[string]struct {
		path, want   string
		allowCluster bool
	}{
		"g-otherns": {"bad", "not the destination", false},
		"g-cluster": {"cluster", "cluster-scoped", false},
		"g-editor":  {"editor", "editor's own namespace", false},
		"g-escape":  {"../../etc", "escapes", false},
	}
	for name, c := range cases {
		v.addApp(t, name, models.AppSpec{Repo: "badrepo", Path: c.path, Namespace: "e2e-guard-" + name, Source: models.SourceSpec{Type: "yaml"}})
		st, err := v.e.Reconcile(v.ctx, name, Request{Mode: "sync"})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want error containing %q, got %v (%+v)", name, c.want, err, st)
		}
	}
	if _, err := v.cs.RbacV1().ClusterRoles().Get(v.ctx, "e2e-test-role", metav1.GetOptions{}); err == nil {
		t.Fatal("cluster role was applied despite guardrail")
	}
	// allowing cluster-scoped makes it through
	v.addApp(t, "g-cluster-ok", models.AppSpec{Repo: "badrepo", Path: "cluster", Namespace: "e2e-guard-ok", AllowClusterScoped: true, Source: models.SourceSpec{Type: "yaml"}})
	t.Cleanup(func() {
		_ = v.cs.RbacV1().ClusterRoles().Delete(context.Background(), "e2e-test-role", metav1.DeleteOptions{})
	})
	if _, err := v.e.Reconcile(v.ctx, "g-cluster-ok", Request{Mode: "sync"}); err != nil {
		t.Fatalf("allowed cluster-scoped: %v", err)
	}
}

func TestE2EKustomizeAndHelm(t *testing.T) {
	v := setup(t)
	g := newGitRepo(t)
	g.write("kust/kustomization.yaml", "resources: [cm.yaml]\nnamePrefix: pre-\nlabels:\n- pairs: {tier: be}\n")
	g.write("kust/cm.yaml", cmDoc("kv"))
	g.write("remote/kustomization.yaml", "resources:\n- https://github.com/foo/bar//base?ref=v1\n")
	g.write("chart/Chart.yaml", "apiVersion: v2\nname: demo\nversion: 0.1.0\n")
	g.write("chart/values.yaml", "val: default\n")
	g.write("chart/values-prod.yaml", "val: fromfile\n")
	g.write("chart/templates/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-cfg\n  namespace: {{ .Release.Namespace }}\ndata:\n  k: {{ .Values.val | quote }}\n")
	g.commit("k+h")
	v.addRepo(t, "khrepo", g.dir)

	v.addApp(t, "kapp", models.AppSpec{Repo: "khrepo", Path: "kust", Namespace: "e2e-kust", CreateNamespace: true, Source: models.SourceSpec{Type: "kustomize"}})
	if st, err := v.e.Reconcile(v.ctx, "kapp", Request{Mode: "sync"}); err != nil || st.Sync != "Synced" {
		t.Fatalf("kustomize: %v %+v", err, st)
	}
	c, err := v.cs.CoreV1().ConfigMaps("e2e-kust").Get(v.ctx, "pre-cfg", metav1.GetOptions{})
	if err != nil || c.Labels["tier"] != "be" {
		t.Fatalf("kustomize output wrong: %v %+v", err, c)
	}

	v.addApp(t, "rapp", models.AppSpec{Repo: "khrepo", Path: "remote", Namespace: "e2e-remote", Source: models.SourceSpec{Type: "kustomize"}})
	if _, err := v.e.Reconcile(v.ctx, "rapp", Request{Mode: "sync"}); err == nil || !strings.Contains(err.Error(), "remote kustomize") {
		t.Fatalf("remote base must be rejected: %v", err)
	}

	v.addApp(t, "happ", models.AppSpec{Repo: "khrepo", Path: "chart", Namespace: "e2e-helm", CreateNamespace: true,
		Source: models.SourceSpec{Type: "helm", ReleaseName: "rel", ValueFiles: []string{"values-prod.yaml"}, Values: "extra: 1\n"}})
	if st, err := v.e.Reconcile(v.ctx, "happ", Request{Mode: "sync"}); err != nil || st.Sync != "Synced" {
		t.Fatalf("helm: %v %+v", err, st)
	}
	if val, ok := v.cm("e2e-helm", "rel-cfg"); !ok || val != "fromfile" {
		t.Fatalf("helm values: %q %v", val, ok)
	}
}
