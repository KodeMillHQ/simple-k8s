package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/kodemillhq/simple-k8s/internal/audit"
	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/ephemeral"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

type fakeAudit struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (f *fakeAudit) Log(_ context.Context, e audit.Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, e)
}
func (f *fakeAudit) List(context.Context, int) ([]models.AuditLog, error) { return nil, nil }

// Every refusal on the direct execute/evaluate path must leave an audit entry:
// a client can call execute without evaluating first, and a blocked attempt is
// exactly what the log is for.
func TestRefusedActionsAreAudited(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()
	fa := &fakeAudit{}
	srv.audits = fa
	srv.confirms = ephemeral.New[pendingConfirmation]()

	cl, err := st.Clusters.Create(ctx, "prod", models.ClusterSpec{Name: "prod", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Bindings.Create(ctx, kstore.BindingName("prod", "operator"), models.BindingSpec{
		Cluster: "prod", Role: "operator", AllowedNamespaces: []string{"dev"},
	}); err != nil {
		t.Fatal(err)
	}
	operator := &models.User{Email: "sam@example.com", Roles: []string{"operator"}, Permissions: []string{"workloads:read", "workloads:write", "workloads:delete"}}
	viewer := &models.User{Email: "pat@example.com", Roles: []string{"viewer"}, Permissions: []string{"workloads:read"}}

	call := func(h http.HandlerFunc, u *models.User, body string) int {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		rc := chi.NewRouteContext()
		rc.URLParams.Add("clusterID", cl.ID().String())
		req = req.WithContext(context.WithValue(auth.WithUser(req.Context(), u), chi.RouteCtxKey, rc))
		w := httptest.NewRecorder()
		h(w, req)
		return w.Code
	}

	cases := []struct {
		name   string
		h      http.HandlerFunc
		user   *models.User
		body   string
		status int
		reason string
	}{
		{"execute without permission", srv.executeAction, viewer, `{"verb":"delete","resource":"deployments","namespace":"dev","name":"x"}`, http.StatusForbidden, "lacks permission"},
		{"evaluate without permission", srv.evaluateAction, viewer, `{"verb":"delete","resource":"deployments","namespace":"dev","name":"x"}`, http.StatusForbidden, "lacks permission"},
		{"execute outside the namespace allow list", srv.executeAction, operator, `{"verb":"delete","resource":"deployments","namespace":"prod","name":"x"}`, http.StatusForbidden, "allow list"},
		{"execute skipping the confirmation step", srv.executeAction, operator, `{"verb":"delete","resource":"deployments","namespace":"dev","name":"x"}`, http.StatusConflict, "confirmation"},
	}
	for _, c := range cases {
		before := len(fa.entries)
		if got := call(c.h, c.user, c.body); got != c.status {
			t.Fatalf("%s: status = %d, want %d", c.name, got, c.status)
		}
		if len(fa.entries) != before+1 {
			t.Fatalf("%s: %d audit entries written, want 1", c.name, len(fa.entries)-before)
		}
		e := fa.entries[len(fa.entries)-1]
		if e.Allowed || !strings.Contains(e.Reason, c.reason) || e.UserEmail != c.user.Email || e.Name != "x" {
			t.Errorf("%s: audit entry = %+v", c.name, e)
		}
	}
}
