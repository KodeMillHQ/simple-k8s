package policy

import (
	"context"
	"testing"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

func TestBindingsAndRules(t *testing.T) {
	ctx := context.Background()
	st := kstore.NewFake(t)
	if err := auth.Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	cl, err := st.Clusters.Create(ctx, "prod", models.ClusterSpec{Name: "prod", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.Bindings.Create(ctx, kstore.BindingName("prod", "operator"), models.BindingSpec{
		Cluster: "prod", Role: "operator", K8sGroups: []string{"ops"}, AllowedNamespaces: []string{"dev"}, DenyClusterScoped: true,
	})
	e := NewEngine(st)
	op := &models.User{Roles: []string{"operator"}}

	if u, g, _ := e.K8sIdentity(ctx, op, cl.ID()); u != "" || len(g) != 1 || g[0] != "ops" {
		t.Errorf("identity = %q %v", u, g)
	}
	d, _ := e.Evaluate(ctx, op, cl.ID(), Request{Verb: "update", Resource: "configmaps", Namespace: "prod"})
	if d.Allowed {
		t.Error("namespace outside allow list must be denied")
	}
	d, _ = e.Evaluate(ctx, op, cl.ID(), Request{Verb: "delete", Resource: "nodes", ClusterScoped: true})
	if d.Allowed {
		t.Error("cluster-scoped must be denied")
	}
	d, _ = e.Evaluate(ctx, op, cl.ID(), Request{Verb: "update", Resource: "deployments", Namespace: "dev"})
	if !d.Allowed || !d.RequireConfirm {
		t.Errorf("deployment update should need confirmation: %+v", d)
	}
	admin := &models.User{Roles: []string{"platform-admin"}}
	d, _ = e.Evaluate(ctx, admin, cl.ID(), Request{Verb: "delete", Resource: "nodes", ClusterScoped: true})
	if !d.Allowed || d.RequireConfirm {
		t.Errorf("guardrails apply to viewer/operator only: %+v", d)
	}
}
