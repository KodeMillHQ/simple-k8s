package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kodemillhq/simple-k8s/internal/audit"
	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

func clusterModel(it kstore.Item[models.ClusterSpec]) models.Cluster {
	src := "kubeconfig"
	if k8s.IsRemote(it.Spec.ContextName) {
		src = "stored"
	}
	return models.Cluster{Source: src, Server: it.Spec.Server, ID: it.ID(), Slug: it.Name, Name: it.Spec.Name, ContextName: it.Spec.ContextName, Description: it.Spec.Description, IsActive: it.Spec.IsActive}
}

func (s *Server) clusterByID(_ context.Context, id uuid.UUID) (*models.Cluster, error) {
	it, ok := s.st.Clusters.ByUID(id.String())
	if !ok || !it.Spec.IsActive {
		return nil, fmt.Errorf("cluster not found")
	}
	c := clusterModel(it)
	return &c, nil
}

func (s *Server) clusterNameByID(id uuid.UUID) string {
	if it, ok := s.st.Clusters.ByUID(id.String()); ok {
		return it.Name
	}
	return ""
}

func (s *Server) listClusterModels() []models.Cluster {
	out := []models.Cluster{}
	for _, it := range s.st.Clusters.List() {
		if it.Spec.IsActive {
			out = append(out, clusterModel(it))
		}
	}
	return out
}

func (s *Server) listClusters(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.listClusterModels())
}

func (s *Server) upsertCluster(ctx context.Context, name, contextName, desc string) (models.Cluster, error) {
	crName := kstore.Slug(name)
	if crName == "" {
		return models.Cluster{}, fmt.Errorf("invalid cluster name")
	}
	spec := models.ClusterSpec{Name: name, ContextName: contextName, Description: desc, IsActive: true}
	it, err := s.st.Clusters.Create(ctx, crName, spec)
	if kstore.IsAlreadyExists(err) {
		it, err = s.st.Clusters.Update(ctx, crName, spec)
	}
	if err != nil {
		return models.Cluster{}, err
	}
	return clusterModel(it), nil
}

// renameCluster changes only the name shown on the website. The kubeconfig
// context and the stable slug (used by applications and bindings) are untouched.
func (s *Server) renameCluster(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	it, ok := s.st.Clusters.ByUID(id.String())
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	var body struct {
		Name        string  `json:"name"`
		Description *string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 64 {
		http.Error(w, `{"error":"name must be 1-64 characters"}`, http.StatusBadRequest)
		return
	}
	for _, other := range s.st.Clusters.List() {
		if other.Name != it.Name && other.Spec.IsActive && strings.EqualFold(other.Spec.Name, name) {
			http.Error(w, marshalErr(fmt.Errorf("another cluster is already called %q", name)), http.StatusConflict)
			return
		}
	}
	old := it.Spec.Name
	it.Spec.Name = name
	if body.Description != nil {
		it.Spec.Description = *body.Description
	}
	updated, err := s.st.Clusters.Update(r.Context(), it.Name, it.Spec)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, &id, "rename", "cluster/"+old+" -> "+name, "", true, "", false)
	writeJSON(w, clusterModel(updated))
}

func (s *Server) createCluster(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string `json:"name"`
		ContextName string `json:"context_name"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	c, err := s.upsertCluster(r.Context(), body.Name, body.ContextName, body.Description)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	writeJSON(w, c)
}

// ---- audit ----

func (s *Server) audit(ctx context.Context, u *models.User, clusterID *uuid.UUID, action, resource, ns string, allowed bool, reason string, dry bool) {
	s.auditObject(ctx, u, clusterID, action, resource, ns, "", allowed, reason, dry)
}

// auditObject is audit for an action on one named cluster object.
func (s *Server) auditObject(ctx context.Context, u *models.User, clusterID *uuid.UUID, action, resource, ns, name string, allowed bool, reason string, dry bool) {
	e := audit.Entry{Actor: "system", Action: action, Resource: resource, Namespace: ns, Name: name, Allowed: allowed, Reason: reason, DryRun: dry, ClusterID: clusterID}
	if u != nil {
		e.UserID, e.UserEmail, e.Actor = &u.ID, u.Email, "user"
		if u.IsToken {
			e.Actor = u.Email
		}
	}
	if clusterID != nil {
		e.ClusterName = s.clusterNameByID(*clusterID)
	}
	if s.audits == nil { // not configured (tests); the previous nil *audit.Logger was a no-op too
		return
	}
	s.audits.Log(ctx, e)
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	out, err := s.audits.List(r.Context(), 300)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusInternalServerError)
		return
	}
	writeJSON(w, out)
}

// ---- users ----

type userDTO struct {
	ID          uuid.UUID         `json:"id"`
	Name        string            `json:"name"`
	Email       string            `json:"email"`
	DisplayName string            `json:"display_name"`
	IsActive    bool              `json:"is_active"`
	Roles       []string          `json:"roles"`
	Groups      []string          `json:"groups"`
	AppGrants   []models.AppGrant `json:"app_grants"`
	Permissions []string          `json:"permissions"`
	SSO         bool              `json:"sso"`
}

func (s *Server) userDTO(it kstore.Item[models.UserSpec]) userDTO {
	eff := s.auth.BuildUser(it)
	d := userDTO{ID: it.ID(), Name: it.Name, Email: it.Spec.Email, DisplayName: it.Spec.DisplayName, IsActive: it.Spec.IsActive,
		Roles: nz(it.Spec.Roles), Groups: nz(it.Spec.Groups), AppGrants: it.Spec.AppGrants, Permissions: eff.Permissions, SSO: it.Spec.OIDCSub != ""}
	if d.AppGrants == nil {
		d.AppGrants = []models.AppGrant{}
	}
	return d
}

func nz(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *Server) listUsers(w http.ResponseWriter, _ *http.Request) {
	out := []userDTO{}
	for _, it := range s.st.Users.List() {
		out = append(out, s.userDTO(it))
	}
	writeJSON(w, out)
}

func (s *Server) validateRoles(roles []string) error {
	for _, r := range roles {
		if _, ok := s.st.Roles.Get(r); !ok {
			return fmt.Errorf("unknown role %q", r)
		}
	}
	return nil
}

// canGrantRoles prevents privilege escalation: you can only hand out roles
// whose permissions you already hold.
func (s *Server) canGrantRoles(actor *models.User, roles []string) error {
	if actor == nil {
		return nil
	}
	for _, rn := range roles {
		role, ok := s.st.Roles.Get(rn)
		if !ok {
			continue
		}
		for _, p := range role.Spec.Permissions {
			if !s.auth.HasPermission(actor, p) {
				return fmt.Errorf("you cannot assign role %q: it includes %q which you do not hold", rn, p)
			}
		}
	}
	return nil
}

// dominates: the actor may only modify (or reset the password of, or delete) a
// user whose effective permissions — before AND after the change — the actor
// already holds. Otherwise users:manage is a path to platform-admin.
func (s *Server) dominates(actor *models.User, old, updated models.UserSpec, name, uid string) error {
	if actor == nil {
		return nil
	}
	for _, spec := range []models.UserSpec{old, updated} {
		t := s.auth.BuildUser(kstore.Item[models.UserSpec]{Name: name, UID: uid, Spec: spec})
		perms := append([]string(nil), t.Permissions...)
		for _, ps := range t.AppPermissions {
			perms = append(perms, ps...)
		}
		for _, p := range perms {
			if !s.auth.HasPermission(actor, p) {
				return fmt.Errorf("you cannot modify this user: they hold %q, which you do not", p)
			}
		}
	}
	return nil
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email       string   `json:"email"`
		DisplayName string   `json:"display_name"`
		Password    string   `json:"password"`
		Roles       []string `json:"roles"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if len(body.Roles) == 0 {
		body.Roles = []string{"viewer"}
	}
	if err := s.validateRoles(body.Roles); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	actorU, _ := auth.UserFromContext(r.Context())
	if err := s.canGrantRoles(actorU, body.Roles); err != nil {
		http.Error(w, marshalErr(err), http.StatusForbidden)
		return
	}
	if _, err := s.auth.Register(r.Context(), body.Email, body.DisplayName, body.Password, body.Roles); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	it, _ := s.st.Users.Get(kstore.UserName(body.Email))
	actor, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), actor, nil, "create", "user/"+body.Email, "", true, "", false)
	writeJSON(w, s.userDTO(it))
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Users.ByUID(chi.URLParam(r, "userID"))
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	var body struct {
		DisplayName *string            `json:"display_name"`
		IsActive    *bool              `json:"is_active"`
		Roles       *[]string          `json:"roles"`
		Groups      *[]string          `json:"groups"`
		AppGrants   *[]models.AppGrant `json:"app_grants"`
		Password    string             `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	actor, _ := auth.UserFromContext(r.Context())
	spec := it.Spec
	if body.DisplayName != nil {
		spec.DisplayName = *body.DisplayName
	}
	if body.IsActive != nil {
		if !*body.IsActive && actor != nil && actor.ID == it.ID() {
			http.Error(w, `{"error":"you cannot disable your own account"}`, http.StatusBadRequest)
			return
		}
		spec.IsActive = *body.IsActive
	}
	if body.Roles != nil {
		if err := s.validateRoles(*body.Roles); err != nil {
			http.Error(w, marshalErr(err), http.StatusBadRequest)
			return
		}
		if err := s.canGrantRoles(actor, *body.Roles); err != nil {
			http.Error(w, marshalErr(err), http.StatusForbidden)
			return
		}
		spec.Roles = *body.Roles
	}
	if body.Groups != nil {
		spec.Groups = *body.Groups
	}
	if body.AppGrants != nil {
		for _, g := range *body.AppGrants {
			if _, ok := s.st.Roles.Get(g.Role); !ok {
				http.Error(w, marshalErr(fmt.Errorf("unknown role %q", g.Role)), http.StatusBadRequest)
				return
			}
			if _, ok := s.st.Apps.Get(g.App); !ok && g.App != "*" {
				http.Error(w, marshalErr(fmt.Errorf("unknown application %q", g.App)), http.StatusBadRequest)
				return
			}
		}
		var grantRoles []string
		for _, g := range *body.AppGrants {
			grantRoles = append(grantRoles, g.Role)
		}
		if err := s.canGrantRoles(actor, grantRoles); err != nil {
			http.Error(w, marshalErr(err), http.StatusForbidden)
			return
		}
		spec.AppGrants = *body.AppGrants
	}
	if err := s.dominates(actor, it.Spec, spec, it.Name, it.UID); err != nil {
		http.Error(w, marshalErr(err), http.StatusForbidden)
		return
	}
	// guard: never remove the last user able to manage users
	if body.Roles != nil || body.IsActive != nil {
		if !s.anotherAdminExists(it.Name, spec) {
			http.Error(w, `{"error":"this would leave no active user able to manage users"}`, http.StatusConflict)
			return
		}
	}
	updated, err := s.st.Users.Update(r.Context(), it.Name, spec)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	if body.Password != "" {
		if err := s.auth.SetPassword(r.Context(), it.Name, body.Password); err != nil {
			http.Error(w, marshalErr(err), http.StatusInternalServerError)
			return
		}
	}
	s.audit(r.Context(), actor, nil, "update", "user/"+it.Spec.Email, "", true, "", false)
	writeJSON(w, s.userDTO(updated))
}

func (s *Server) anotherAdminExists(changing string, newSpec models.UserSpec) bool {
	for _, u := range s.st.Users.List() {
		spec := u.Spec
		if u.Name == changing {
			spec = newSpec
		}
		if !spec.IsActive {
			continue
		}
		if s.auth.HasPermission(s.auth.BuildUser(kstore.Item[models.UserSpec]{Name: u.Name, UID: u.UID, Spec: spec}), "users:manage") {
			return true
		}
	}
	return false
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Users.ByUID(chi.URLParam(r, "userID"))
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	actor, _ := auth.UserFromContext(r.Context())
	if actor != nil && actor.ID == it.ID() {
		http.Error(w, `{"error":"you cannot delete your own account"}`, http.StatusBadRequest)
		return
	}
	if err := s.dominates(actor, it.Spec, it.Spec, it.Name, it.UID); err != nil {
		http.Error(w, marshalErr(err), http.StatusForbidden)
		return
	}
	dead := it.Spec
	dead.IsActive = false
	if !s.anotherAdminExists(it.Name, dead) {
		http.Error(w, `{"error":"this would leave no active user able to manage users"}`, http.StatusConflict)
		return
	}
	if err := s.st.Users.Delete(r.Context(), it.Name); err != nil {
		http.Error(w, marshalErr(err), http.StatusInternalServerError)
		return
	}
	_ = s.st.DeleteSecret(r.Context(), kstore.UserSecretName(it.Name))
	s.audit(r.Context(), actor, nil, "delete", "user/"+it.Spec.Email, "", true, "", false)
	w.WriteHeader(http.StatusNoContent)
}

// ---- roles ----

type roleDTO struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	IsSystem    bool      `json:"is_system"`
	Permissions []string  `json:"permissions"`
	OIDCGroups  []string  `json:"oidc_groups"`
}

func roleToDTO(it kstore.Item[models.RoleSpec]) roleDTO {
	return roleDTO{ID: it.ID(), Name: it.Name, Description: it.Spec.Description, IsSystem: it.Spec.IsSystem,
		Permissions: nz(it.Spec.Permissions), OIDCGroups: nz(it.Spec.OIDCGroups)}
}

func (s *Server) listDashboardRoles(w http.ResponseWriter, _ *http.Request) {
	out := []roleDTO{}
	for _, it := range s.st.Roles.List() {
		out = append(out, roleToDTO(it))
	}
	writeJSON(w, out)
}

func (s *Server) listPermissionCatalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, auth.Catalog)
}

func validRoleName(n string) bool { return n != "" && kstore.Slug(n) == n && len(n) <= 63 }

func (s *Server) checkPerms(perms []string) error {
	for _, p := range perms {
		if !auth.ValidPermission(p) {
			return fmt.Errorf("unknown permission %q", p)
		}
	}
	return nil
}

func (s *Server) createRole(w http.ResponseWriter, r *http.Request) {
	var body roleDTO
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if !validRoleName(body.Name) {
		http.Error(w, `{"error":"role name must be lowercase letters, digits, '-' or '.'"}`, http.StatusBadRequest)
		return
	}
	if err := s.checkPerms(body.Permissions); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	// a custom role can never exceed what its creator holds
	actor, _ := auth.UserFromContext(r.Context())
	for _, p := range body.Permissions {
		if actor != nil && !s.auth.HasPermission(actor, p) && !(strings.HasSuffix(p, "*") && s.auth.HasPermission(actor, "*")) {
			http.Error(w, marshalErr(fmt.Errorf("you cannot grant %q: you do not hold it", p)), http.StatusForbidden)
			return
		}
	}
	it, err := s.st.Roles.Create(r.Context(), body.Name, models.RoleSpec{Description: body.Description, Permissions: body.Permissions, OIDCGroups: body.OIDCGroups})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	s.audit(r.Context(), actor, nil, "create", "role/"+body.Name, "", true, "", false)
	writeJSON(w, roleToDTO(it))
}

func (s *Server) updateRole(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Roles.ByUID(chi.URLParam(r, "roleID"))
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	var body roleDTO
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if err := s.checkPerms(body.Permissions); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	actor, _ := auth.UserFromContext(r.Context())
	if it.Spec.IsSystem && it.Name == "platform-admin" {
		http.Error(w, `{"error":"platform-admin cannot be modified"}`, http.StatusBadRequest)
		return
	}
	for _, p := range append(append([]string(nil), body.Permissions...), it.Spec.Permissions...) {
		if actor != nil && !s.auth.HasPermission(actor, p) {
			http.Error(w, marshalErr(fmt.Errorf("you cannot change this role: it involves %q, which you do not hold", p)), http.StatusForbidden)
			return
		}
	}
	spec := it.Spec
	spec.Description, spec.Permissions, spec.OIDCGroups = body.Description, body.Permissions, body.OIDCGroups
	updated, err := s.st.Roles.Update(r.Context(), it.Name, spec)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	s.audit(r.Context(), actor, nil, "update", "role/"+it.Name, "", true, "", false)
	writeJSON(w, roleToDTO(updated))
}

func (s *Server) deleteRole(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Roles.ByUID(chi.URLParam(r, "roleID"))
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	if it.Spec.IsSystem {
		http.Error(w, `{"error":"built-in roles cannot be deleted"}`, http.StatusBadRequest)
		return
	}
	for _, u := range s.st.Users.List() {
		for _, rn := range u.Spec.Roles {
			if rn == it.Name {
				http.Error(w, marshalErr(fmt.Errorf("role is still assigned to %s", u.Spec.Email)), http.StatusConflict)
				return
			}
		}
		for _, g := range u.Spec.AppGrants {
			if g.Role == it.Name {
				http.Error(w, marshalErr(fmt.Errorf("role is still granted to %s on app %s", u.Spec.Email, g.App)), http.StatusConflict)
				return
			}
		}
	}
	for _, b := range s.st.Bindings.List() {
		if b.Spec.Role == it.Name {
			_ = s.st.Bindings.Delete(r.Context(), b.Name)
		}
	}
	if err := s.st.Roles.Delete(r.Context(), it.Name); err != nil {
		http.Error(w, marshalErr(err), http.StatusInternalServerError)
		return
	}
	actor, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), actor, nil, "delete", "role/"+it.Name, "", true, "", false)
	w.WriteHeader(http.StatusNoContent)
}

// ---- API tokens ----

type tokenDTO struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Owner     string    `json:"owner"`
	Roles     []string  `json:"roles"`
	ExpiresAt string    `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Server) listTokens(w http.ResponseWriter, _ *http.Request) {
	out := []tokenDTO{}
	for _, t := range s.st.Tokens.List() {
		out = append(out, tokenDTO{ID: t.ID(), Name: t.Spec.Name, Owner: t.Spec.Owner, Roles: nz(t.Spec.Roles), ExpiresAt: t.Spec.ExpiresAt, CreatedAt: t.CreatedAt})
	}
	writeJSON(w, out)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string   `json:"name"`
		Roles       []string `json:"roles"`
		ExpiresDays int      `json:"expires_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || kstore.Slug(body.Name) == "" {
		http.Error(w, `{"error":"name required"}`, http.StatusBadRequest)
		return
	}
	if len(body.Roles) == 0 {
		http.Error(w, `{"error":"at least one role required"}`, http.StatusBadRequest)
		return
	}
	if err := s.validateRoles(body.Roles); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	actor, _ := auth.UserFromContext(r.Context())
	if actor != nil && actor.IsToken {
		http.Error(w, `{"error":"API tokens cannot create other tokens"}`, http.StatusForbidden)
		return
	}
	// a token can never carry more than its creator holds
	for _, rn := range body.Roles {
		role, _ := s.st.Roles.Get(rn)
		for _, p := range role.Spec.Permissions {
			if actor != nil && !s.auth.HasPermission(actor, p) {
				http.Error(w, marshalErr(fmt.Errorf("role %q includes %q which you do not hold", rn, p)), http.StatusForbidden)
				return
			}
		}
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	plain := auth.TokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	spec := models.TokenSpec{Name: kstore.Slug(body.Name), Roles: body.Roles, TokenHash: kstore.HashToken(plain)}
	if actor != nil {
		spec.Owner = actor.Email
	}
	if body.ExpiresDays > 0 {
		spec.ExpiresAt = time.Now().Add(time.Duration(body.ExpiresDays) * 24 * time.Hour).UTC().Format(time.RFC3339)
	}
	it, err := s.st.Tokens.Create(r.Context(), "t-"+spec.Name, spec)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	s.audit(r.Context(), actor, nil, "create", "token/"+spec.Name, "", true, "", false)
	writeJSON(w, map[string]any{"token": plain, "info": tokenDTO{ID: it.ID(), Name: spec.Name, Owner: spec.Owner, Roles: spec.Roles, ExpiresAt: spec.ExpiresAt, CreatedAt: it.CreatedAt}})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Tokens.ByUID(chi.URLParam(r, "tokenID"))
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	if err := s.st.Tokens.Delete(r.Context(), it.Name); err != nil {
		http.Error(w, marshalErr(err), http.StatusInternalServerError)
		return
	}
	actor, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), actor, nil, "delete", "token/"+it.Spec.Name, "", true, "", false)
	w.WriteHeader(http.StatusNoContent)
}

func auditEntryWebhook(repo string, n int) audit.Entry {
	return audit.Entry{Actor: "webhook:" + repo, Action: "gitops.webhook", Resource: "repository/" + repo, Allowed: true, Reason: fmt.Sprintf("refreshing %d application(s)", n)}
}
