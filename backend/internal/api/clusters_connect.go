package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

// Adding clusters from the UI. The credentials are validated, reduced to the
// minimum (see k8s.SanitizeKubeconfig) and stored as a Secret in the home
// cluster, so adding a cluster needs no file on the API host.

func clusterSecretName(slug string) string { return "cluster-" + slug }

// RemoteKubeconfig is the loader the client manager uses for "secret:<slug>" clusters.
func (s *Server) RemoteKubeconfig(ctx context.Context, slug string) ([]byte, error) {
	sec, err := s.st.GetSecret(ctx, clusterSecretName(slug))
	if err != nil {
		return nil, err
	}
	if sec["kubeconfig"] == "" {
		return nil, errors.New("no stored kubeconfig")
	}
	return []byte(sec["kubeconfig"]), nil
}

type connectBody struct {
	Name                  string `json:"name"`
	Description           string `json:"description"`
	Mode                  string `json:"mode"` // kubeconfig | token
	Kubeconfig            string `json:"kubeconfig"`
	Context               string `json:"context"`
	Server                string `json:"server"`
	Token                 string `json:"token"`
	CA                    string `json:"ca"`
	InsecureSkipTLSVerify bool   `json:"insecure_skip_tls_verify"`
	TestOnly              bool   `json:"test_only"`
}

// build turns the form into a vetted single-context kubeconfig.
func (b connectBody) build() (raw []byte, server string, err error) {
	switch b.Mode {
	case "kubeconfig":
		if strings.TrimSpace(b.Kubeconfig) == "" {
			return nil, "", errors.New("paste a kubeconfig")
		}
		return k8s.SanitizeKubeconfig([]byte(b.Kubeconfig), b.Context, b.InsecureSkipTLSVerify)
	case "token":
		raw, err = k8s.KubeconfigFromToken(b.Server, b.Token, b.CA, b.InsecureSkipTLSVerify)
		return raw, strings.TrimSpace(b.Server), err
	}
	return nil, "", errors.New("mode must be kubeconfig or token")
}

func writeNeedContext(w http.ResponseWriter, e *k8s.NeedContextError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": e.Error(), "contexts": e.Contexts})
}

func (s *Server) inspectKubeconfig(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Kubeconfig string `json:"kubeconfig"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
		jsonErr(w, 400, "invalid body")
		return
	}
	ctxs, current, err := k8s.InspectKubeconfig([]byte(b.Kubeconfig))
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	writeJSON(w, map[string]any{"contexts": ctxs, "current": current})
}

// probe validates the connection with a deadline.
func (s *Server) probe(ctx context.Context, raw []byte) (*k8s.Probe, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return k8s.ProbeKubeconfig(ctx, raw)
}

func (s *Server) connectCluster(w http.ResponseWriter, r *http.Request) {
	var b connectBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
		jsonErr(w, 400, "invalid body")
		return
	}
	raw, server, err := b.build()
	var need *k8s.NeedContextError
	if errors.As(err, &need) {
		writeNeedContext(w, need)
		return
	}
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	p, err := s.probe(r.Context(), raw)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	if b.TestOnly {
		writeJSON(w, map[string]any{"ok": true, "probe": p, "server": server})
		return
	}
	name := strings.TrimSpace(b.Name)
	slug := kstore.Slug(name)
	if slug == "" || len(name) > 64 {
		jsonErr(w, 400, "give the cluster a name (1-64 characters)")
		return
	}
	if _, exists := s.st.Clusters.Get(slug); exists {
		jsonErr(w, 409, fmt.Sprintf("a cluster named %q already exists; rename it or update its credentials instead", name))
		return
	}
	for _, other := range s.st.Clusters.List() {
		if other.Spec.IsActive && strings.EqualFold(other.Spec.Name, name) {
			jsonErr(w, 409, fmt.Sprintf("another cluster is already called %q", name))
			return
		}
	}
	if err := s.st.PutSecret(r.Context(), clusterSecretName(slug), map[string]string{"kubeconfig": string(raw)}); err != nil {
		jsonErr(w, 500, "store credentials: "+err.Error())
		return
	}
	it, err := s.st.Clusters.Create(r.Context(), slug, models.ClusterSpec{
		Name: name, ContextName: k8s.RemotePrefix + slug, Description: b.Description, IsActive: true, Server: server,
	})
	if err != nil {
		_ = s.st.DeleteSecret(r.Context(), clusterSecretName(slug))
		jsonErr(w, 400, err.Error())
		return
	}
	s.k8s.ForgetRemote(slug)
	u, _ := auth.UserFromContext(r.Context())
	id := it.ID()
	s.audit(r.Context(), u, &id, "create", "cluster/"+name, "", true, "stored credentials", false)
	writeJSON(w, map[string]any{"cluster": clusterModel(it), "probe": p})
}

// updateClusterCredentials rotates the stored credentials of a UI-added cluster.
func (s *Server) updateClusterCredentials(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		jsonErr(w, 400, "invalid id")
		return
	}
	it, ok := s.st.Clusters.ByUID(id.String())
	if !ok {
		jsonErr(w, 404, "not found")
		return
	}
	if !k8s.IsRemote(it.Spec.ContextName) {
		jsonErr(w, 400, "this cluster uses a kubeconfig context on the API host; change it in the kubeconfig instead")
		return
	}
	var b connectBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
		jsonErr(w, 400, "invalid body")
		return
	}
	raw, server, err := b.build()
	var need *k8s.NeedContextError
	if errors.As(err, &need) {
		writeNeedContext(w, need)
		return
	}
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	p, err := s.probe(r.Context(), raw)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	if b.TestOnly {
		writeJSON(w, map[string]any{"ok": true, "probe": p, "server": server})
		return
	}
	if err := s.st.PutSecret(r.Context(), clusterSecretName(it.Name), map[string]string{"kubeconfig": string(raw)}); err != nil {
		jsonErr(w, 500, "store credentials: "+err.Error())
		return
	}
	it.Spec.Server = server
	updated, err := s.st.Clusters.Update(r.Context(), it.Name, it.Spec)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	s.k8s.ForgetRemote(it.Name)
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, &id, "update", "cluster/"+it.Spec.Name+" credentials", "", true, "", false)
	writeJSON(w, map[string]any{"cluster": clusterModel(updated), "probe": p})
}
