package auth

import (
	"context"
	"testing"

	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

func TestRegisterLoginPermissions(t *testing.T) {
	ctx := context.Background()
	st := kstore.NewFake(t)
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, "secret")
	if svc.UserCount() != 0 {
		t.Fatal("expected no users")
	}
	admin, err := svc.Register(ctx, "Admin@Example.com", "Admin", "pw", []string{"platform-admin"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Register(ctx, "admin@example.com", "dup", "pw", nil); err == nil {
		t.Fatal("duplicate email (case-insensitive) must conflict")
	}
	if _, _, err := svc.Login(ctx, "admin@example.com", "bad"); err == nil {
		t.Fatal("bad password accepted")
	}
	tok, u, err := svc.Login(ctx, "admin@example.com", "pw")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := svc.ParseToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.UserFromClaims(ctx, claims)
	if err != nil || got.ID != admin.ID || u.ID != admin.ID {
		t.Fatalf("claims lookup: %v", err)
	}
	for _, p := range []string{"apps:sync", "users:manage", "anything:goes"} {
		if !svc.HasPermission(got, p) {
			t.Errorf("platform-admin should hold %s via wildcard", p)
		}
	}

	viewer, _ := svc.Register(ctx, "v@example.com", "V", "pw", []string{"viewer"})
	if svc.HasPermission(viewer, "apps:sync") || !svc.HasPermission(viewer, "apps:read") {
		t.Error("viewer permissions wrong")
	}
	// per-app grant
	it, _ := st.Users.Get(kstore.UserName("v@example.com"))
	it.Spec.AppGrants = []models.AppGrant{{App: "shop", Role: "operator"}}
	it, _ = st.Users.Update(ctx, it.Name, it.Spec)
	v2 := svc.BuildUser(it)
	if !svc.HasAppPermission(v2, "shop", "apps:sync") {
		t.Error("scoped sync on shop should be allowed")
	}
	if svc.HasAppPermission(v2, "other", "apps:sync") {
		t.Error("scoped grant must not leak to other apps")
	}
	// group -> role mapping
	role, _ := st.Roles.Get("operator")
	role.Spec.OIDCGroups = []string{"sre"}
	_, _ = st.Roles.Update(ctx, "operator", role.Spec)
	it.Spec.Groups = []string{"sre"}
	it, _ = st.Users.Update(ctx, it.Name, it.Spec)
	if !svc.HasPermission(svc.BuildUser(it), "apps:sync") {
		t.Error("group-mapped role should grant apps:sync")
	}
}

func TestPermMatch(t *testing.T) {
	cases := []struct {
		held, want string
		ok         bool
	}{{"*", "x:y", true}, {"apps:*", "apps:sync", true}, {"apps:*", "repos:read", false}, {"apps:read", "apps:sync", false}, {"apps:read", "apps:read", true}}
	for _, c := range cases {
		if permMatch(c.held, c.want) != c.ok {
			t.Errorf("permMatch(%q,%q) != %v", c.held, c.want, c.ok)
		}
	}
}
