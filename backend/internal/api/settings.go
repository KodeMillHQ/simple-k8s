package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

type clusterAccessSettings struct {
	KubeconfigPath     string           `json:"kubeconfig_path"`
	KubeconfigExists   bool             `json:"kubeconfig_exists"`
	ContextCount       int              `json:"context_count"`
	Contexts           []string         `json:"contexts"`
	LoadError          string           `json:"load_error,omitempty"`
	RegisteredClusters []models.Cluster `json:"registered_clusters"`
}

func (s *Server) getClusterAccessSettings(w http.ResponseWriter, r *http.Request) {
	path := s.k8s.KubeconfigPath()
	_, err := os.Stat(path)
	exists := path != "" && err == nil
	ctxs := s.k8s.ListContexts()
	loadErr := ""
	if path != "" && !exists {
		loadErr = "kubeconfig file not found"
	} else if len(ctxs) == 0 && path != "" && exists {
		loadErr = "no contexts in kubeconfig (try Reload)"
	}
	clusters := s.listClusterModels()
	writeJSON(w, clusterAccessSettings{
		KubeconfigPath:     path,
		KubeconfigExists:   exists,
		ContextCount:       len(ctxs),
		Contexts:           ctxs,
		LoadError:          loadErr,
		RegisteredClusters: clusters,
	})
}

func (s *Server) updateKubeconfigPath(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	path := expandHome(body.Path)
	if path == "" {
		http.Error(w, `{"error":"path required"}`, http.StatusBadRequest)
		return
	}
	if _, err := os.Stat(path); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	if err := s.k8s.SetKubeconfigPath(path); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	if err := s.st.SetSetting(r.Context(), "kubeconfig_path", path); err != nil {
		http.Error(w, marshalErr(err), http.StatusInternalServerError)
		return
	}
	s.getClusterAccessSettings(w, r)
}

func (s *Server) reloadKubeconfig(w http.ResponseWriter, r *http.Request) {
	if err := s.k8s.Reload(); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	s.getClusterAccessSettings(w, r)
}

func (s *Server) registerContextAsCluster(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ContextName string `json:"context_name"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if body.ContextName == "" {
		http.Error(w, `{"error":"context_name required"}`, http.StatusBadRequest)
		return
	}
	found := false
	for _, c := range s.k8s.ListContexts() {
		if c == body.ContextName {
			found = true
			break
		}
	}
	if !found {
		http.Error(w, `{"error":"unknown context — reload kubeconfig in Settings"}`, http.StatusBadRequest)
		return
	}
	name := body.Name
	if name == "" {
		name = body.ContextName
	}
	cluster, err := s.upsertCluster(r.Context(), name, body.ContextName, body.Description)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	writeJSON(w, cluster)
}

func (s *Server) deleteCluster(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	it, ok := s.st.Clusters.ByUID(id.String())
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	for _, a := range s.st.Apps.List() {
		if a.Spec.Cluster == it.Name {
			http.Error(w, marshalErr(fmt.Errorf("application %q still deploys to this cluster", a.Name)), http.StatusConflict)
			return
		}
	}
	u, _ := auth.UserFromContext(r.Context())
	if k8s.IsRemote(it.Spec.ContextName) {
		// credentials added in the UI are removed together with the cluster
		for _, b := range s.st.Bindings.List() {
			if b.Spec.Cluster == it.Name {
				_ = s.st.Bindings.Delete(r.Context(), b.Name)
			}
		}
		if err := s.st.Clusters.Delete(r.Context(), it.Name); err != nil {
			http.Error(w, marshalErr(err), http.StatusBadRequest)
			return
		}
		_ = s.st.DeleteSecret(r.Context(), clusterSecretName(it.Name))
		s.k8s.ForgetRemote(it.Name)
		s.audit(r.Context(), u, &id, "delete", "cluster/"+it.Spec.Name, "", true, "stored credentials removed", false)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	it.Spec.IsActive = false
	if _, err := s.st.Clusters.Update(r.Context(), it.Name, it.Spec); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	s.audit(r.Context(), u, &id, "delete", "cluster/"+it.Spec.Name, "", true, "", false)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testContext(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ContextName string `json:"context_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	h, err := s.k8s.Health(r.Context(), body.ContextName, k8s.Impersonation{})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return
	}
	writeJSON(w, h)
}

func expandHome(path string) string {
	if len(path) >= 2 && path[:2] == "~/" {
		home, _ := os.UserHomeDir()
		if home != "" {
			return home + path[1:]
		}
	}
	return path
}
