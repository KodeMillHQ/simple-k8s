package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/kodemillhq/simple-k8s/internal/advice"
	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/ephemeral"
	"github.com/kodemillhq/simple-k8s/internal/gitops"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

// bench is a server wired to a fake cluster, with an operator limited to "dev".
type bench struct {
	t     *testing.T
	srv   *Server
	st    *kstore.Store
	kube  *kubefake.Clientset
	audit *fakeAudit
	cid   string
	imp   []k8s.Impersonation // every identity a cluster connection was opened with
}

func person(email string, role string, perms ...string) *models.User {
	return &models.User{ID: uuid.New(), Email: email, Roles: []string{role}, Permissions: perms}
}

func operator() *models.User {
	return person("sam@example.com", "operator", "workloads:read", "workloads:write", "workloads:delete")
}

func newBench(t *testing.T, objs ...runtime.Object) *bench {
	srv, st := newTestServer(t)
	b := &bench{t: t, srv: srv, st: st, kube: kubefake.NewSimpleClientset(objs...), audit: &fakeAudit{}}
	srv.audits = b.audit
	srv.confirms = ephemeral.New[pendingConfirmation]()
	srv.clientset = func(_ context.Context, _ string, imp k8s.Impersonation) (kubernetes.Interface, error) {
		b.imp = append(b.imp, imp)
		return b.kube, nil
	}
	ctx := context.Background()
	cl, err := st.Clusters.Create(ctx, "prod", models.ClusterSpec{Name: "prod", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	b.cid = cl.UID
	for role, spec := range map[string]models.BindingSpec{
		"operator":       {K8sUsername: "k-operator", AllowedNamespaces: []string{"dev"}},
		"platform-admin": {K8sUsername: "k-admin"},
	} {
		spec.Cluster, spec.Role = "prod", role
		if _, err := st.Bindings.Create(ctx, kstore.BindingName("prod", role), spec); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func (b *bench) call(h http.HandlerFunc, u *models.User, body string, params ...string) (int, map[string]any) {
	b.t.Helper()
	rc := chi.NewRouteContext()
	rc.URLParams.Add("clusterID", b.cid)
	for i := 0; i+1 < len(params); i += 2 {
		rc.URLParams.Add(params[i], params[i+1])
	}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req = req.WithContext(context.WithValue(auth.WithUser(req.Context(), u), chi.RouteCtxKey, rc))
	w := httptest.NewRecorder()
	h(w, req)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func impactText(v any) string { raw, _ := json.Marshal(v); return string(raw) }

func template(image string) corev1.PodTemplateSpec {
	return corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "web"}},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: image}}}}
}

func ptr[T any](v T) *T { return &v }

// webApp is a deployment at revision 2 with revision 1 kept, one pod, a service and an ingress.
func webApp() []runtime.Object {
	sel := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}}
	d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "dev", UID: "d1"},
		Spec: appsv1.DeploymentSpec{Replicas: ptr(int32(1)), Selector: sel, Template: template("web:2")}}
	rs := func(name, rev, image string) *appsv1.ReplicaSet {
		tpl := template(image)
		tpl.Labels["pod-template-hash"] = name
		return &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "web-" + name, Namespace: "dev", Labels: tpl.Labels,
			Annotations:     map[string]string{"deployment.kubernetes.io/revision": rev},
			OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "web", UID: "d1", Controller: ptr(true)}}},
			Spec: appsv1.ReplicaSetSpec{Template: tpl}}
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web-bbb-1", Namespace: "dev", Labels: map[string]string{"app": "web", "pod-template-hash": "bbb"},
		CreationTimestamp: metav1.Now(),
		OwnerReferences:   []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web-bbb", UID: "r2", Controller: ptr(true)}}}}
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "dev"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "web"}}}
	slice := &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: "web-x", Namespace: "dev", Labels: map[string]string{"kubernetes.io/service-name": "web"}},
		Endpoints: []discoveryv1.Endpoint{{Conditions: discoveryv1.EndpointConditions{Ready: ptr(true)}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Name: "web-bbb-1"}}}}
	ing := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "dev"}, Spec: networkingv1.IngressSpec{Rules: []networkingv1.IngressRule{{Host: "shop.example.com",
		IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: "web"}}}}}}}}}}
	return []runtime.Object{d, rs("aaa", "1", "web:1"), rs("bbb", "2", "web:2"), pod, svc, slice, ing}
}

func (b *bench) image() string {
	d, err := b.kube.AppsV1().Deployments("dev").Get(context.Background(), "web", metav1.GetOptions{})
	if err != nil {
		b.t.Fatal(err)
	}
	if _, leaked := d.Spec.Template.Labels["pod-template-hash"]; leaked {
		b.t.Error("the controller's hash label must not be copied into the template")
	}
	return d.Spec.Template.Spec.Containers[0].Image
}

// The policy is evaluated on the verb, so a mislabelled action must not reach it.
func TestActionVerbCannotDodgeThePolicy(t *testing.T) {
	b := newBench(t, webApp()...)
	for _, body := range []string{
		`{"verb":"get","resource":"deployments","namespace":"dev","name":"web","replicas":0}`,
		`{"verb":"","resource":"deployments","namespace":"dev","name":"web","restart":true}`,
		`{"verb":"update","resource":"deployments","namespace":"dev","name":"web","restart":true,"replicas":0}`,
		`{"verb":"delete","resource":"deployments","namespace":"","name":"web"}`,
		`{"verb":"update","resource":"deployments","namespace":"dev","name":"web","unschedulable":true}`,
		`{"verb":"delete","resource":"nodes","name":"n1"}`,
	} {
		if code, _ := b.call(b.srv.executeAction, operator(), body); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, code)
		}
	}
	if code, _ := b.call(b.srv.executeAction, operator(), `{"verb":"update","resource":"deployments","namespace":"dev","name":"web","replicas":0}`); code != http.StatusConflict {
		t.Errorf("a correctly labelled scale must ask for confirmation, got %d", code)
	}
}

func TestConfirmationIsCheckedAgain(t *testing.T) {
	b := newBench(t, webApp()...)
	u := operator()
	restart := `{"verb":"update","resource":"deployments","namespace":"dev","name":"web","restart":true}`
	_, res := b.call(b.srv.evaluateAction, u, restart)
	confirm := `{"confirmation_token":"` + res["confirmation_token"].(string) + `"}`
	stranger := operator()
	if code, _ := b.call(b.srv.confirmAction, stranger, confirm); code != http.StatusBadRequest {
		t.Errorf("someone else's token: %d", code)
	}
	u.Permissions = []string{"workloads:read"} // demoted in the meantime
	if code, _ := b.call(b.srv.confirmAction, u, confirm); code != http.StatusForbidden {
		t.Errorf("confirm after losing the permission: %d", code)
	}
	if code, _ := b.call(b.srv.executeAction, operator(), strings.Replace(restart, `"restart"`, `"dry_run":true,"restart"`, 1)); code != http.StatusBadRequest {
		t.Errorf("execute must not claim to be a dry run: %d", code)
	}
}

func TestCordonNeedsItsOwnPermission(t *testing.T) {
	b := newBench(t, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1"}})
	body := `{"verb":"update","resource":"nodes","name":"n1","unschedulable":true}`
	if code, _ := b.call(b.srv.executeAction, operator(), body); code != http.StatusForbidden {
		t.Fatalf("operator: status %d, want 403", code)
	}
	if e := b.audit.entries[len(b.audit.entries)-1]; e.Allowed || e.Resource != "nodes" || e.Name != "n1" {
		t.Errorf("refusal not audited: %+v", e)
	}
	admin := person("ada@example.com", "platform-admin", "nodes:cordon")
	_, res := b.call(b.srv.evaluateAction, admin, body)
	if !strings.Contains(impactText(res["impact"]), "No other node can take new pods") {
		t.Errorf("cordoning the only node must be called out: %v", res["impact"])
	}
	if code, _ := b.call(b.srv.executeAction, admin, body); code != http.StatusOK {
		t.Fatalf("admin: status %d", code)
	}
	if n, _ := b.kube.CoreV1().Nodes().Get(context.Background(), "n1", metav1.GetOptions{}); !n.Spec.Unschedulable {
		t.Error("node was not cordoned")
	}
}

func TestImpactNamesWhatStopsWorking(t *testing.T) {
	b := newBench(t, webApp()...)
	_, res := b.call(b.srv.evaluateAction, operator(), `{"verb":"delete","resource":"deployments","namespace":"dev","name":"web"}`)
	text := impactText(res["impact"])
	for _, want := range []string{"Stops 1 pod ", "shop.example.com stops answering"} {
		if !strings.Contains(text, want) {
			t.Errorf("impact misses %q: %s", want, text)
		}
	}
	_, res = b.call(b.srv.evaluateAction, operator(), `{"verb":"update","resource":"deployments","namespace":"dev","name":"web","replicas":3}`)
	if text := impactText(res["impact"]); !strings.Contains(text, "from 1 to 3") || strings.Contains(text, "danger") {
		t.Errorf("scaling up is harmless: %s", text)
	}
}

// The operator is limited to "dev"; what runs elsewhere must not leak through advice.
func TestImpactAndRevisionsStayInsideTheAllowList(t *testing.T) {
	b := newBench(t, webApp()...)
	b.imp = nil
	_, res := b.call(b.srv.evaluateAction, operator(), `{"verb":"delete","resource":"deployments","namespace":"prod","name":"web"}`)
	if got := impactText(res["impact"]); got != "[]" || len(b.imp) != 0 {
		t.Errorf("impact outside the allow list: %s", got)
	}
	if code, _ := b.call(b.srv.listRevisions, operator(), "", "kind", "Deployment", "namespace", "prod", "name", "web"); code != http.StatusForbidden {
		t.Errorf("revisions outside the allow list: %d", code)
	}
}

// Groups alone are not impersonated, so saving them would grant the API's own access.
func TestMappingWithGroupsNeedsAUsername(t *testing.T) {
	b := newBench(t)
	admin := person("ada@example.com", "platform-admin", "clusters:manage")
	role, ok := b.st.Roles.Get("viewer")
	if !ok {
		t.Fatal("no viewer role")
	}
	create := func(identity string) (int, map[string]any) {
		return b.call(b.srv.createClusterBinding, admin, `{"dashboard_role_id":"`+role.UID+`",`+identity+`}`)
	}
	for _, bad := range []string{`"k8s_groups":["ops"]`, `"k8s_username":"  ","k8s_groups":["ops"]`} {
		if code, _ := create(bad); code != http.StatusBadRequest {
			t.Errorf("create %s: status %d, want 400", bad, code)
		}
	}
	code, res := create(`"k8s_username":" sam ","k8s_groups":[" ops ",""]`)
	if code != http.StatusOK || res["k8s_username"] != "sam" {
		t.Fatalf("create with a username: %d %v", code, res)
	}
	id := res["id"].(string)
	if code, _ := b.call(b.srv.updateBinding, admin, `{"k8s_username":"","k8s_groups":["ops"]}`, "bindingID", id); code != http.StatusBadRequest {
		t.Errorf("update: status %d, want 400", code)
	}
	if it, _ := b.st.Bindings.ByUID(id); it.Spec.K8sUsername != "sam" || len(it.Spec.K8sGroups) != 1 || it.Spec.K8sGroups[0] != "ops" {
		t.Errorf("stored mapping: %+v", it.Spec)
	}
}

// Looking is not doing: only refusals are logged, and as a check.
func TestEvaluateDoesNotLogAChange(t *testing.T) {
	b := newBench(t, webApp()...)
	b.call(b.srv.evaluateAction, operator(), `{"verb":"delete","resource":"deployments","namespace":"dev","name":"web"}`)
	if len(b.audit.entries) != 0 {
		t.Errorf("opening the dialog was logged as a delete: %+v", b.audit.entries)
	}
	b.call(b.srv.evaluateAction, operator(), `{"verb":"delete","resource":"deployments","namespace":"prod","name":"web"}`)
	if len(b.audit.entries) != 1 || !b.audit.entries[0].DryRun || b.audit.entries[0].Allowed {
		t.Errorf("refused check: %+v", b.audit.entries)
	}
}

func TestScalingDownWarnsAboutVolumes(t *testing.T) {
	set := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "dev"}, Spec: appsv1.StatefulSetSpec{
		Replicas: ptr(int32(3)), Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "db"}},
		VolumeClaimTemplates:                 []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "data"}}},
		PersistentVolumeClaimRetentionPolicy: &appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{WhenScaled: appsv1.DeletePersistentVolumeClaimRetentionPolicyType},
	}}
	b := newBench(t, set)
	_, res := b.call(b.srv.evaluateAction, operator(), `{"verb":"update","resource":"statefulsets","namespace":"dev","name":"db","replicas":1}`)
	if text := impactText(res["impact"]); !strings.Contains(text, "volumes of the pods that stop are deleted") {
		t.Errorf("no data-loss warning: %s", text)
	}
}

func TestUnreadableEndpointsAreReported(t *testing.T) {
	b := newBench(t, webApp()...)
	deny := func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, errors.New("forbidden") }
	b.kube.PrependReactor("list", "endpointslices", deny)
	b.kube.PrependReactor("get", "endpoints", deny)
	_, res := b.call(b.srv.evaluateAction, operator(), `{"verb":"delete","resource":"deployments","namespace":"dev","name":"web"}`)
	if text := impactText(res["impact"]); !strings.Contains(text, "could not be fully checked") {
		t.Errorf("silent about what it could not read: %s", text)
	}
}

func TestRollbackRestoresTheTemplate(t *testing.T) {
	b := newBench(t, webApp()...)
	u := operator()
	_, res := b.call(b.srv.listRevisions, u, "", "kind", "Deployment", "namespace", "dev", "name", "web")
	revs, _ := res["revisions"].([]any)
	if len(revs) != 2 || revs[0].(map[string]any)["current"] != true || !strings.Contains(revs[1].(map[string]any)["diff"].(string), `+         "image": "web:1"`) {
		t.Fatalf("revisions = %v", res)
	}
	_, res = b.call(b.srv.evaluateAction, u, `{"verb":"update","resource":"deployments","namespace":"dev","name":"web","revision":1}`)
	token, _ := res["confirmation_token"].(string)
	if code, out := b.call(b.srv.confirmAction, u, `{"confirmation_token":"`+token+`"}`); code != http.StatusOK {
		t.Fatalf("confirm: %d %v", code, out)
	}
	if got := b.image(); got != "web:1" {
		t.Errorf("image = %s, want web:1", got)
	}
	if code, _ := b.call(b.srv.confirmAction, u, `{"confirmation_token":"`+token+`"}`); code != http.StatusBadRequest {
		t.Errorf("a confirmation works once, got %d", code)
	}
}

func TestRollbackOfControllerRevisions(t *testing.T) {
	sel := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}}
	rev := func(n int64, image string) *appsv1.ControllerRevision {
		raw, _ := json.Marshal(map[string]any{"spec": map[string]any{"template": map[string]any{"$patch": "replace",
			"metadata": map[string]any{"labels": map[string]string{"app": "web"}},
			"spec":     map[string]any{"containers": []any{map[string]any{"name": "app", "image": image}}}}}})
		return &appsv1.ControllerRevision{ObjectMeta: metav1.ObjectMeta{Name: image[4:] + "-rev", Namespace: "dev", Labels: map[string]string{"app": "web"},
			OwnerReferences: []metav1.OwnerReference{{Kind: "StatefulSet", Name: "db", UID: "s1", Controller: ptr(true)}}}, Revision: n, Data: runtime.RawExtension{Raw: raw}}
	}
	b := newBench(t, &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "dev", UID: "s1"}, Spec: appsv1.StatefulSetSpec{Selector: sel, Template: template("web:2")}}, rev(1, "web:1"), rev(2, "web:2"))
	a := storedAction{Verb: "update", Resource: "statefulsets", Namespace: "dev", Name: "db", Revision: ptr(int64(1))}
	if err := b.srv.runStoredAction(context.Background(), b.kube, a); err != nil {
		t.Fatal(err)
	}
	st, _ := b.kube.AppsV1().StatefulSets("dev").Get(context.Background(), "db", metav1.GetOptions{})
	if got := st.Spec.Template.Spec.Containers[0].Image; got != "web:1" {
		t.Errorf("image = %s", got)
	}
	a.Revision = ptr(int64(9))
	if err := b.srv.runStoredAction(context.Background(), b.kube, a); err == nil {
		t.Error("an unknown revision must be refused")
	}
}

func TestRollbackOfGitManagedWorkloadIsRefused(t *testing.T) {
	objs := webApp()
	b := newBench(t)
	app, err := b.st.Apps.Create(context.Background(), "shop", models.AppSpec{Cluster: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	d := objs[0].(*appsv1.Deployment)
	d.Labels, d.Annotations = map[string]string{gitops.LabelApp: "shop"}, map[string]string{gitops.AnnotationUID: app.UID}
	b.kube = kubefake.NewSimpleClientset(objs...)
	a := storedAction{Verb: "update", Resource: "deployments", Namespace: "dev", Name: "web", Revision: ptr(int64(1))}
	if err := b.srv.runStoredAction(context.Background(), b.kube, a); err == nil || !strings.Contains(err.Error(), `"shop"`) {
		t.Errorf("err = %v", err)
	}
	if b.image() != "web:2" {
		t.Error("a refused rollback must change nothing")
	}
}

func TestAttentionGroupsAndSorts(t *testing.T) {
	now := time.Now()
	old := metav1.NewTime(now.Add(-time.Hour))
	crash := func(name string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "dev", CreationTimestamp: old, Labels: map[string]string{"pod-template-hash": "bbb"},
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web-bbb", Controller: ptr(true)}}},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "app",
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}}}
	}
	kube := kubefake.NewSimpleClientset(crash("web-bbb-1"), crash("web-bbb-2"),
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "dev", CreationTimestamp: old}, Spec: appsv1.DeploymentSpec{Replicas: ptr(int32(2))}},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "secret", Namespace: "other", CreationTimestamp: old}, Spec: appsv1.DeploymentSpec{Replicas: ptr(int32(2))}},
		&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "unused", Namespace: "dev", CreationTimestamp: old}, Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending}},
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1"}, Spec: corev1.NodeSpec{Unschedulable: true},
			Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}}})
	got := collectAttention(context.Background(), kube, []string{"dev"}, true, now).Items
	if len(got) != 2 {
		t.Fatalf("want the workload once and the node, got %+v", got)
	}
	if got[0].Kind != "Deployment" || got[0].Name != "web" || got[0].Pods != 2 || got[0].Severity != "critical" {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].Code != "Cordoned" {
		t.Errorf("second = %+v", got[1])
	}
}

// ---- change requests ----

func (b *bench) ask(u *models.User, action string) map[string]any {
	b.t.Helper()
	code, res := b.call(b.srv.createChange, u, `{"reason":"release is broken","action":`+action+`}`)
	if code != http.StatusOK {
		b.t.Fatalf("create: %d %v", code, res)
	}
	return res
}

func (b *bench) approve(u *models.User, change map[string]any) (int, map[string]any) {
	return b.call(b.srv.approveChange, u, `{"digest":"`+change["digest"].(string)+`"}`, "changeID", change["id"].(string))
}

const scaleToZero = `{"verb":"update","resource":"deployments","namespace":"dev","name":"web","replicas":0}`

func TestApprovedChangeRunsAsTheApprover(t *testing.T) {
	b := newBench(t, webApp()...)
	admin := person("ada@example.com", "platform-admin", "*")
	var scaledTo int32 = -1
	b.kube.PrependReactor("get", "deployments", func(a k8stesting.Action) (bool, runtime.Object, error) { // the fake has no scale subresource
		return a.GetSubresource() == "scale", &autoscalingv1.Scale{Spec: autoscalingv1.ScaleSpec{Replicas: 1}}, nil
	})
	b.kube.PrependReactor("update", "deployments", func(a k8stesting.Action) (bool, runtime.Object, error) {
		sc, ok := a.(k8stesting.UpdateAction).GetObject().(*autoscalingv1.Scale)
		if ok {
			scaledTo = sc.Spec.Replicas
		}
		return ok, sc, nil
	})
	change := b.ask(operator(), scaleToZero)
	b.imp = nil
	code, res := b.approve(admin, change)
	if code != http.StatusOK || res["status"].(map[string]any)["state"] != changeApplied {
		t.Fatalf("approve: %d %v", code, res)
	}
	for _, imp := range b.imp {
		if imp.Username != "k-admin" {
			t.Errorf("ran as %q, want the approver's identity", imp.Username)
		}
	}
	if scaledTo != 0 {
		t.Error("the change did not run")
	}
	if code, _ := b.approve(admin, change); code != http.StatusForbidden && code != http.StatusConflict {
		t.Errorf("a request is decided once, got %d", code)
	}
}

func TestWhoMayDecide(t *testing.T) {
	b := newBench(t, webApp()...)
	admin := person("ada@example.com", "platform-admin", "*")
	token := person("ada@example.com", "platform-admin", "*")
	token.Email, token.IsToken = "token:ci", true
	// an approver whose own role cannot touch the namespace gains nothing by approving
	outsider := person("eve@example.com", "operator", "changes:approve", "workloads:write")

	mine := b.ask(operator(), scaleToZero)
	if code, _ := b.approve(operator(), mine); code != http.StatusForbidden {
		t.Errorf("approval without the permission: %d", code)
	}
	if e := b.audit.entries[len(b.audit.entries)-1]; e.Allowed || e.Action != "change.approve" || e.UserEmail != "sam@example.com" {
		t.Errorf("refusal not audited: %+v", e)
	}
	own := b.ask(admin, scaleToZero)
	if code, _ := b.approve(admin, own); code != http.StatusForbidden {
		t.Errorf("self-approval: %d", code)
	}
	if code, _ := b.approve(token, own); code != http.StatusForbidden {
		t.Errorf("approval by an API token: %d", code)
	}
	prod := b.ask(operator(), strings.Replace(scaleToZero, `"dev"`, `"prod"`, 1))
	if code, _ := b.approve(outsider, prod); code != http.StatusForbidden {
		t.Errorf("approver outside the allow list: %d", code)
	}
	if e := b.audit.entries[len(b.audit.entries)-1]; e.Allowed || e.Action != "change.approve" {
		t.Errorf("refused approval not audited: %+v", e)
	}
	stranger := person("pat@example.com", "viewer", "workloads:read")
	logged := len(b.audit.entries)
	if code, _ := b.approve(stranger, prod); code != http.StatusNotFound || len(b.audit.entries) != logged+1 {
		t.Errorf("a stranger's attempt: status %d, audited %d times", code, len(b.audit.entries)-logged)
	}
	if code, _ := b.call(b.srv.getChange, stranger, "", "changeID", prod["id"].(string)); code != http.StatusNotFound {
		t.Errorf("a stranger can see the request: %d", code)
	}
	if code, _ := b.call(b.srv.cancelChange, admin, "", "changeID", prod["id"].(string)); code != http.StatusForbidden {
		t.Errorf("only the requester cancels: %d", code)
	}
	if _, res := b.call(b.srv.getChange, admin, "", "changeID", prod["id"].(string)); res["status"].(map[string]any)["state"] != changePending {
		t.Errorf("refusals must leave the request open: %v", res)
	}
}

func TestApprovalCoversOnlyTheReviewedContent(t *testing.T) {
	b := newBench(t, webApp()...)
	change := b.ask(operator(), scaleToZero)
	it, _ := b.st.Changes.ByUID(change["id"].(string))
	it.Spec.Action = json.RawMessage(`{"verb":"delete","resource":"deployments","namespace":"dev","name":"web"}`)
	if _, err := b.st.Changes.Update(context.Background(), it.Name, it.Spec); err != nil {
		t.Fatal(err)
	}
	if code, _ := b.approve(person("ada@example.com", "platform-admin", "*"), change); code != http.StatusConflict {
		t.Errorf("edited request approved: %d", code)
	}
}

func TestRequestsNeverStoreSecrets(t *testing.T) {
	b := newBench(t)
	manifest := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n---\napiVersion: v1\nkind: Secret\nmetadata: {name: b}\nstringData: {password: hunter2}\n"
	body, _ := json.Marshal(map[string]any{"reason": "x", "apply": map[string]any{"yaml": manifest, "indexes": []int{0}}})
	code, res := b.call(b.srv.createChange, operator(), string(body))
	if code != http.StatusBadRequest || len(b.st.Changes.List()) != 0 {
		t.Errorf("a Secret was accepted, even unselected: %d", code)
	}
	if strings.Contains(impactText(res), "hunter2") {
		t.Error("the error repeats the secret")
	}
}

func TestStrictestAdviceLevelWins(t *testing.T) {
	b := newBench(t)
	for name, spec := range map[string]models.PolicySpec{
		"everyone": {IsActive: true, Advice: map[string]string{advice.LatestTag: advice.Off, advice.MissingProbes: advice.Off}},
		"juniors":  {IsActive: true, AppliesToRoles: []string{"operator"}, Advice: map[string]string{advice.LatestTag: advice.Block}},
		"disabled": {Advice: map[string]string{advice.MissingProbes: advice.Block}},
	} {
		if _, err := b.st.Policies.Create(context.Background(), name, spec); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.srv.policy.AdviceLevels(operator()); got[advice.LatestTag] != advice.Block || got[advice.MissingProbes] != advice.Off {
		t.Errorf("operator: %v", got)
	}
	if got := b.srv.policy.AdviceLevels(person("a@x", "platform-admin")); got[advice.LatestTag] != advice.Off {
		t.Errorf("admin: %v", got)
	}
}
