package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/gitops"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

// Saved credentials: SSH keys or username+password/token that repositories can
// reference instead of each carrying its own. Secret material is write-only.

type credentialDTO struct {
	ID                  uuid.UUID `json:"id"`
	Name                string    `json:"name"`
	Type                string    `json:"type"`
	Username            string    `json:"username"`
	Description         string    `json:"description"`
	InsecureSkipHostKey bool      `json:"insecure_skip_host_key"`
	HasKnownHosts       bool      `json:"has_known_hosts"`
	UsedBy              []string  `json:"used_by"`
}

func (s *Server) credToDTO(it kstore.Item[models.CredentialSpec]) credentialDTO {
	d := credentialDTO{ID: it.ID(), Name: it.Name, Type: it.Spec.Type, Username: it.Spec.Username,
		Description: it.Spec.Description, InsecureSkipHostKey: it.Spec.InsecureSkipHostKey, UsedBy: []string{}}
	for _, r := range s.st.Repos.List() {
		if r.Spec.Credential == it.Name {
			d.UsedBy = append(d.UsedBy, r.Name)
		}
	}
	return d
}

func (s *Server) listCredentials(w http.ResponseWriter, r *http.Request) {
	out := []credentialDTO{}
	for _, it := range s.st.Creds.List() {
		d := s.credToDTO(it)
		if sec, err := s.st.GetSecret(r.Context(), gitops.CredSecretName(it.Name)); err == nil {
			d.HasKnownHosts = sec["known_hosts"] != ""
		}
		out = append(out, d)
	}
	writeJSON(w, out)
}

type credentialBody struct {
	Name                string `json:"name"`
	Type                string `json:"type"`
	Username            string `json:"username"`
	Description         string `json:"description"`
	InsecureSkipHostKey bool   `json:"insecure_skip_host_key"`
	Password            string `json:"password"` // password or access token
	SSHPrivateKey       string `json:"ssh_private_key"`
	SSHPassphrase       string `json:"ssh_passphrase"`
	KnownHosts          string `json:"known_hosts"`
}

func (b *credentialBody) merge(old map[string]string) (map[string]string, error) {
	sec := map[string]string{}
	for k, v := range old {
		sec[k] = v
	}
	switch b.Type {
	case "https":
		for _, k := range []string{"ssh_private_key", "ssh_passphrase", "known_hosts"} {
			delete(sec, k)
		}
		if b.Password != "" {
			sec["token"] = b.Password
		}
		if sec["token"] == "" {
			return nil, fmt.Errorf("a password or access token is required")
		}
	case "ssh":
		delete(sec, "token")
		if b.SSHPrivateKey != "" {
			sec["ssh_private_key"] = strings.TrimSpace(b.SSHPrivateKey) + "\n"
		}
		if b.SSHPassphrase != "" {
			sec["ssh_passphrase"] = b.SSHPassphrase
		}
		if b.KnownHosts != "" {
			sec["known_hosts"] = b.KnownHosts
		}
		if sec["ssh_private_key"] == "" {
			return nil, fmt.Errorf("an SSH private key is required")
		}
		if err := gitops.ValidateSSHKey(sec["ssh_private_key"], sec["ssh_passphrase"]); err != nil {
			return nil, err
		}
		if sec["known_hosts"] == "" && !b.InsecureSkipHostKey {
			return nil, fmt.Errorf("provide a known_hosts entry (ssh-keyscan -t ed25519 <host>) or explicitly skip host key verification")
		}
	default:
		return nil, fmt.Errorf("type must be https or ssh")
	}
	return sec, nil
}

func (s *Server) createCredential(w http.ResponseWriter, r *http.Request) {
	var b credentialBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
		jsonErr(w, 400, "invalid body")
		return
	}
	name := kstore.Slug(b.Name)
	if name == "" {
		jsonErr(w, 400, "name required")
		return
	}
	sec, err := b.merge(nil)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	it, err := s.st.Creds.Create(r.Context(), name, models.CredentialSpec{Type: b.Type, Username: b.Username, Description: b.Description, InsecureSkipHostKey: b.InsecureSkipHostKey})
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	if err := s.st.PutSecret(r.Context(), gitops.CredSecretName(name), sec); err != nil {
		_ = s.st.Creds.Delete(r.Context(), name)
		jsonErr(w, 500, "store credential: "+err.Error())
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "create", "credential/"+name, "", true, "", false)
	writeJSON(w, s.credToDTO(it))
}

func (s *Server) updateCredential(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Creds.ByUID(chi.URLParam(r, "credID"))
	if !ok {
		jsonErr(w, 404, "not found")
		return
	}
	var b credentialBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
		jsonErr(w, 400, "invalid body")
		return
	}
	if b.Type == "" {
		b.Type = it.Spec.Type
	}
	// changing the type invalidates the old secret material
	old, _ := s.st.GetSecret(r.Context(), gitops.CredSecretName(it.Name))
	if b.Type != it.Spec.Type {
		old = nil
	}
	sec, err := b.merge(old)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	spec := models.CredentialSpec{Type: b.Type, Username: b.Username, Description: b.Description, InsecureSkipHostKey: b.InsecureSkipHostKey}
	updated, err := s.st.Creds.Update(r.Context(), it.Name, spec)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	if err := s.st.PutSecret(r.Context(), gitops.CredSecretName(it.Name), sec); err != nil {
		jsonErr(w, 500, "store credential: "+err.Error())
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "update", "credential/"+it.Name, "", true, "", false)
	writeJSON(w, s.credToDTO(updated))
}

func (s *Server) deleteCredential(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Creds.ByUID(chi.URLParam(r, "credID"))
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if d := s.credToDTO(it); len(d.UsedBy) > 0 {
		jsonErr(w, 409, "still used by repositories: "+strings.Join(d.UsedBy, ", "))
		return
	}
	if err := s.st.Creds.Delete(r.Context(), it.Name); err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	_ = s.st.DeleteSecret(r.Context(), gitops.CredSecretName(it.Name))
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "delete", "credential/"+it.Name, "", true, "", false)
	w.WriteHeader(http.StatusNoContent)
}
