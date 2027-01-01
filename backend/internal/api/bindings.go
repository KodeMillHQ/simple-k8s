package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

type bindingDTO struct {
	ID                uuid.UUID `json:"id"`
	ClusterID         uuid.UUID `json:"cluster_id"`
	DashboardRoleID   uuid.UUID `json:"dashboard_role_id"`
	DashboardRoleName string    `json:"dashboard_role_name"`
	K8sUsername       string    `json:"k8s_username"`
	K8sGroups         []string  `json:"k8s_groups"`
	AllowedNamespaces []string  `json:"allowed_namespaces"`
	DenyClusterScoped bool      `json:"deny_cluster_scoped"`
}

func (s *Server) bindingToDTO(it kstore.Item[models.BindingSpec]) bindingDTO {
	d := bindingDTO{ID: it.ID(), DashboardRoleName: it.Spec.Role, K8sUsername: it.Spec.K8sUsername,
		K8sGroups: nz(it.Spec.K8sGroups), AllowedNamespaces: nz(it.Spec.AllowedNamespaces), DenyClusterScoped: it.Spec.DenyClusterScoped}
	if c, ok := s.st.Clusters.Get(it.Spec.Cluster); ok {
		d.ClusterID = c.ID()
	}
	if r, ok := s.st.Roles.Get(it.Spec.Role); ok {
		d.DashboardRoleID = r.ID()
	}
	return d
}

// k8sIdentity cleans up the Kubernetes identity of a mapping. Kubernetes cannot
// impersonate groups without a user, so such a mapping would silently act with
// the API's own credentials.
func k8sIdentity(username string, groups []string) (string, []string, error) {
	username = strings.TrimSpace(username)
	clean := []string{}
	for _, g := range groups {
		if g = strings.TrimSpace(g); g != "" {
			clean = append(clean, g)
		}
	}
	if username == "" && len(clean) > 0 {
		return "", nil, errors.New("Enter a Kubernetes username. Groups without a username are ignored, and people would act with the dashboard's own access.")
	}
	return username, clean, nil
}

func (s *Server) listClusterBindings(w http.ResponseWriter, r *http.Request) {
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	cl, ok := s.st.Clusters.ByUID(cid.String())
	out := []bindingDTO{}
	if ok {
		for _, b := range s.st.Bindings.List() {
			if b.Spec.Cluster == cl.Name {
				out = append(out, s.bindingToDTO(b))
			}
		}
	}
	writeJSON(w, out)
}

func (s *Server) createClusterBinding(w http.ResponseWriter, r *http.Request) {
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	var body struct {
		DashboardRoleID   uuid.UUID `json:"dashboard_role_id"`
		K8sUsername       string    `json:"k8s_username"`
		K8sGroups         []string  `json:"k8s_groups"`
		AllowedNamespaces []string  `json:"allowed_namespaces"`
		DenyClusterScoped bool      `json:"deny_cluster_scoped"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	username, groups, err := k8sIdentity(body.K8sUsername, body.K8sGroups)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cl, ok := s.st.Clusters.ByUID(cid.String())
	role, ok2 := s.st.Roles.ByUID(body.DashboardRoleID.String())
	if !ok || !ok2 {
		http.Error(w, `{"error":"unknown cluster or role"}`, http.StatusBadRequest)
		return
	}
	it, err := s.st.Bindings.Create(r.Context(), kstore.BindingName(cl.Name, role.Name), models.BindingSpec{
		Cluster: cl.Name, Role: role.Name, K8sUsername: username, K8sGroups: groups,
		AllowedNamespaces: body.AllowedNamespaces, DenyClusterScoped: body.DenyClusterScoped,
	})
	if err != nil {
		http.Error(w, marshalErr(fmt.Errorf("create binding: %w", err)), http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, &cid, "create", "binding/"+role.Name, "", true, "", false)
	writeJSON(w, s.bindingToDTO(it))
}

func (s *Server) bindingByUID(uid string) (kstore.Item[models.BindingSpec], bool) {
	return s.st.Bindings.ByUID(uid)
}

func (s *Server) updateBinding(w http.ResponseWriter, r *http.Request) {
	it, ok := s.bindingByUID(chi.URLParam(r, "bindingID"))
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	var body struct {
		K8sUsername       string   `json:"k8s_username"`
		K8sGroups         []string `json:"k8s_groups"`
		AllowedNamespaces []string `json:"allowed_namespaces"`
		DenyClusterScoped bool     `json:"deny_cluster_scoped"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	username, groups, err := k8sIdentity(body.K8sUsername, body.K8sGroups)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	spec := it.Spec
	spec.K8sUsername, spec.K8sGroups, spec.AllowedNamespaces, spec.DenyClusterScoped =
		username, groups, body.AllowedNamespaces, body.DenyClusterScoped
	updated, err := s.st.Bindings.Update(r.Context(), it.Name, spec)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "update", "binding/"+it.Spec.Role, "", true, "", false)
	writeJSON(w, s.bindingToDTO(updated))
}

func (s *Server) deleteBinding(w http.ResponseWriter, r *http.Request) {
	it, ok := s.bindingByUID(chi.URLParam(r, "bindingID"))
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.st.Bindings.Delete(r.Context(), it.Name); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "delete", "binding/"+it.Spec.Role, "", true, "", false)
	w.WriteHeader(http.StatusNoContent)
}
