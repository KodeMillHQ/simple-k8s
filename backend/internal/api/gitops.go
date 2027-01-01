package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/gitops"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
	"github.com/kodemillhq/simple-k8s/internal/policy"
)

func jsonErr(w http.ResponseWriter, code int, msg string) {
	http.Error(w, marshalErr(errors.New(msg)), code)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------------------------------------------------------------- repos

type repoDTO struct {
	ID                  uuid.UUID         `json:"id"`
	Name                string            `json:"name"`
	URL                 string            `json:"url"`
	Type                string            `json:"type"`
	Username            string            `json:"username"`
	Credential          string            `json:"credential"`
	Description         string            `json:"description"`
	InsecureSkipHostKey bool              `json:"insecure_skip_host_key"`
	HasCredentials      bool              `json:"has_credentials"`
	HasWebhookSecret    bool              `json:"has_webhook_secret"`
	WebhookPath         string            `json:"webhook_path"`
	Status              models.RepoStatus `json:"status"`
	Apps                []string          `json:"apps"`
	WebhookSecret       string            `json:"webhook_secret,omitempty"` // only on create / rotate
}

func (s *Server) repoToDTO(ctx context.Context, it kstore.Item[models.RepoSpec]) repoDTO {
	d := repoDTO{ID: it.ID(), Name: it.Name, URL: it.Spec.URL, Type: it.Spec.Type, Username: it.Spec.Username,
		Description: it.Spec.Description, InsecureSkipHostKey: it.Spec.InsecureSkipHostKey,
		WebhookPath: "/api/v1/webhooks/" + it.Name, Apps: []string{}}
	if len(it.Status) > 0 {
		_ = json.Unmarshal(it.Status, &d.Status)
	}
	d.Credential = it.Spec.Credential
	if sec, err := s.st.GetSecret(ctx, gitops.SecretName(it.Name)); err == nil {
		d.HasCredentials = sec["token"] != "" || sec["ssh_private_key"] != ""
		d.HasWebhookSecret = sec["webhook_secret"] != ""
	}
	if it.Spec.Credential != "" {
		d.HasCredentials = true
		if c, ok := s.st.Creds.Get(it.Spec.Credential); ok {
			d.Type = c.Spec.Type
		}
	}
	for _, a := range s.st.Apps.List() {
		if a.Spec.Repo == it.Name {
			d.Apps = append(d.Apps, a.Name)
		}
	}
	return d
}

func (s *Server) listRepos(w http.ResponseWriter, r *http.Request) {
	out := []repoDTO{}
	for _, it := range s.st.Repos.List() {
		out = append(out, s.repoToDTO(r.Context(), it))
	}
	writeJSON(w, out)
}

type repoBody struct {
	Name                string `json:"name"`
	URL                 string `json:"url"`
	Type                string `json:"type"`
	Username            string `json:"username"`
	Credential          string `json:"credential"`
	Description         string `json:"description"`
	InsecureSkipHostKey bool   `json:"insecure_skip_host_key"`
	Token               string `json:"token"`
	SSHPrivateKey       string `json:"ssh_private_key"`
	SSHPassphrase       string `json:"ssh_passphrase"`
	KnownHosts          string `json:"known_hosts"`
	ClearCredentials    bool   `json:"clear_credentials"`
	RotateWebhookSecret bool   `json:"rotate_webhook_secret"`
}

func (s *Server) validateRepoBody(b *repoBody) error {
	if b.Credential != "" {
		c, ok := s.st.Creds.Get(b.Credential)
		if !ok {
			return fmt.Errorf("unknown saved credential %q", b.Credential)
		}
		b.Type = c.Spec.Type
		b.Token, b.SSHPrivateKey, b.SSHPassphrase, b.KnownHosts, b.Username = "", "", "", "", ""
		b.InsecureSkipHostKey = false
	}
	return b.validate()
}

func (b *repoBody) validate() error {
	if err := gitops.ValidateRepoURL(b.URL); err != nil {
		return err
	}
	switch b.Type {
	case "", "none":
		b.Type = "none"
	case "https", "ssh":
	default:
		return fmt.Errorf("type must be none, https or ssh")
	}
	if b.Type == "ssh" || strings.HasPrefix(b.URL, "git@") || strings.HasPrefix(b.URL, "ssh://") {
		if b.Type != "ssh" {
			return fmt.Errorf("ssh URLs need credential type ssh")
		}
	}
	return nil
}

func (s *Server) saveRepoSecret(ctx context.Context, name string, b repoBody, existing map[string]string, rotate bool) (map[string]string, error) {
	sec := map[string]string{}
	for k, v := range existing {
		sec[k] = v
	}
	if b.ClearCredentials {
		delete(sec, "token")
		delete(sec, "ssh_private_key")
		delete(sec, "ssh_passphrase")
		delete(sec, "known_hosts")
	}
	if b.Token != "" {
		sec["token"] = b.Token
	}
	if b.SSHPrivateKey != "" {
		sec["ssh_private_key"] = b.SSHPrivateKey
	}
	if b.SSHPassphrase != "" {
		sec["ssh_passphrase"] = b.SSHPassphrase
	}
	if b.KnownHosts != "" {
		sec["known_hosts"] = b.KnownHosts
	}
	if sec["webhook_secret"] == "" || rotate {
		sec["webhook_secret"] = randHex(24)
	}
	return sec, s.st.PutSecret(ctx, gitops.SecretName(name), sec)
}

func (s *Server) createRepo(w http.ResponseWriter, r *http.Request) {
	var b repoBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
		jsonErr(w, 400, "invalid body")
		return
	}
	if err := s.validateRepoBody(&b); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	name := kstore.Slug(b.Name)
	if name == "" {
		jsonErr(w, 400, "name required")
		return
	}
	spec := models.RepoSpec{URL: strings.TrimSpace(b.URL), Type: b.Type, Username: b.Username, Credential: b.Credential, Description: b.Description, InsecureSkipHostKey: b.InsecureSkipHostKey}
	it, err := s.st.Repos.Create(r.Context(), name, spec)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	sec, err := s.saveRepoSecret(r.Context(), name, b, nil, false)
	if err != nil {
		_ = s.st.Repos.Delete(r.Context(), name)
		jsonErr(w, 500, "store credentials: "+err.Error())
		return
	}
	s.gitops.TestRepo(r.Context(), name)
	it, _ = s.st.Repos.Get(name)
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "create", "repository/"+name, "", true, "", false)
	d := s.repoToDTO(r.Context(), it)
	d.WebhookSecret = sec["webhook_secret"]
	writeJSON(w, d)
}

func (s *Server) updateRepo(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Repos.ByUID(chi.URLParam(r, "repoID"))
	if !ok {
		jsonErr(w, 404, "not found")
		return
	}
	var b repoBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
		jsonErr(w, 400, "invalid body")
		return
	}
	if b.Type == "" {
		b.Type = it.Spec.Type
	}
	if b.URL == "" {
		b.URL = it.Spec.URL
	}
	if err := s.validateRepoBody(&b); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	spec := models.RepoSpec{URL: strings.TrimSpace(b.URL), Type: b.Type, Username: b.Username, Credential: b.Credential, Description: b.Description, InsecureSkipHostKey: b.InsecureSkipHostKey}
	if _, err := s.st.Repos.Update(r.Context(), it.Name, spec); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	existing, _ := s.st.GetSecret(r.Context(), gitops.SecretName(it.Name))
	sec, err := s.saveRepoSecret(r.Context(), it.Name, b, existing, b.RotateWebhookSecret)
	if err != nil {
		jsonErr(w, 500, "store credentials: "+err.Error())
		return
	}
	s.gitops.TestRepo(r.Context(), it.Name)
	cur, _ := s.st.Repos.Get(it.Name)
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "update", "repository/"+it.Name, "", true, "", false)
	d := s.repoToDTO(r.Context(), cur)
	if b.RotateWebhookSecret {
		d.WebhookSecret = sec["webhook_secret"]
	}
	writeJSON(w, d)
}

func (s *Server) deleteRepo(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Repos.ByUID(chi.URLParam(r, "repoID"))
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	for _, a := range s.st.Apps.List() {
		if a.Spec.Repo == it.Name {
			jsonErr(w, 409, fmt.Sprintf("application %q still uses this repository", a.Name))
			return
		}
	}
	if err := s.st.Repos.Delete(r.Context(), it.Name); err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	_ = s.st.DeleteSecret(r.Context(), gitops.SecretName(it.Name))
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "delete", "repository/"+it.Name, "", true, "", false)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testRepoHandler(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Repos.ByUID(chi.URLParam(r, "repoID"))
	if !ok {
		jsonErr(w, 404, "not found")
		return
	}
	writeJSON(w, s.gitops.TestRepo(r.Context(), it.Name))
}

// ---------------------------------------------------------------- webhook

// receiveWebhook is intentionally outside the JWT middleware: it
// authenticates the sender with the repo's HMAC secret / token.
func (s *Server) receiveWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		jsonErr(w, 400, "bad body")
		return
	}
	repo := chi.URLParam(r, "repoName")
	if err := s.gitops.VerifyWebhook(r.Context(), repo, r.Header, body); err != nil {
		jsonErr(w, 401, "invalid signature")
		return
	}
	n := s.gitops.WebhookRefresh(repo)
	s.audits.Log(r.Context(), auditEntryWebhook(repo, n))
	writeJSON(w, map[string]int{"triggered": n})
}

// ---------------------------------------------------------------- apps

type appDTO struct {
	ID     uuid.UUID        `json:"id"`
	Name   string           `json:"name"`
	Spec   models.AppSpec   `json:"spec"`
	Status models.AppStatus `json:"status"`
	// effective permissions of the caller on this app
	Can map[string]bool `json:"can"`
}

func (s *Server) appToDTO(u *models.User, it kstore.Item[models.AppSpec]) appDTO {
	d := appDTO{ID: it.ID(), Name: it.Name, Spec: it.Spec, Can: map[string]bool{}}
	if len(it.Status) > 0 {
		_ = json.Unmarshal(it.Status, &d.Status)
	}
	if d.Status.Sync == "" {
		d.Status.Sync, d.Status.Health = "Unknown", "Unknown"
	}
	for _, p := range []string{"apps:read", "apps:sync", "apps:manage"} {
		d.Can[p] = s.auth.HasAppPermission(u, it.Name, p)
	}
	return d
}

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	out := []appDTO{}
	for _, it := range s.st.Apps.List() {
		if s.auth.HasAppPermission(u, it.Name, "apps:read") {
			out = append(out, s.appToDTO(u, it))
		}
	}
	writeJSON(w, out)
}

// appFor loads the app named in the URL and checks a (possibly app-scoped) permission.
func (s *Server) appFor(w http.ResponseWriter, r *http.Request, perm string) (kstore.Item[models.AppSpec], *models.User, bool) {
	u, _ := auth.UserFromContext(r.Context())
	it, ok := s.st.Apps.Get(chi.URLParam(r, "appName"))
	if !ok || !s.auth.HasAppPermission(u, it.Name, "apps:read") {
		jsonErr(w, 404, "application not found") // do not leak existence
		return it, u, false
	}
	if !s.auth.HasAppPermission(u, it.Name, perm) {
		jsonErr(w, 403, "forbidden")
		return it, u, false
	}
	return it, u, true
}

func (s *Server) getApp(w http.ResponseWriter, r *http.Request) {
	it, u, ok := s.appFor(w, r, "apps:read")
	if !ok {
		return
	}
	writeJSON(w, s.appToDTO(u, it))
}

type appBody struct {
	Name string         `json:"name"`
	Spec models.AppSpec `json:"spec"`
}

func sameIdentity(a, b models.SyncIdentity) bool {
	if a.Username != b.Username || len(a.Groups) != len(b.Groups) {
		return false
	}
	set := map[string]bool{}
	for _, g := range a.Groups {
		set[g] = true
	}
	for _, g := range b.Groups {
		if !set[g] {
			return false
		}
	}
	return true
}

func (s *Server) validateApp(ctx context.Context, u *models.User, spec *models.AppSpec, prev *models.AppSpec) error {
	spec.Path = strings.TrimSpace(spec.Path)
	if _, ok := s.st.Repos.Get(spec.Repo); !ok {
		return fmt.Errorf("unknown repository %q", spec.Repo)
	}
	cl, ok := s.st.Clusters.Get(spec.Cluster)
	if !ok || !cl.Spec.IsActive {
		return fmt.Errorf("unknown destination cluster %q", spec.Cluster)
	}
	if kstore.Slug(spec.Namespace) != spec.Namespace || spec.Namespace == "" {
		return fmt.Errorf("namespace must be a valid DNS label")
	}
	if spec.Namespace == s.st.Namespace() {
		return fmt.Errorf("the editor's own namespace cannot be an application destination")
	}
	switch spec.Source.Type {
	case "", "yaml", "kustomize", "helm":
		if spec.Source.Type == "" {
			spec.Source.Type = "yaml"
		}
	default:
		return fmt.Errorf("source type must be yaml, kustomize or helm")
	}
	if strings.Contains(spec.Path, "..") {
		return fmt.Errorf("path must stay inside the repository")
	}
	if spec.Sync.IntervalSeconds != 0 && spec.Sync.IntervalSeconds < 30 {
		return fmt.Errorf("poll interval must be at least 30 seconds")
	}
	if !spec.Sync.Automated && spec.Sync.SelfHeal {
		return fmt.Errorf("self-heal requires automated sync")
	}

	admin := s.auth.HasPermission(u, "clusters:manage")
	if admin {
		return nil
	}
	// Non-admins: picking the identity an app runs as, and where it deploys,
	// are privileged choices. They are bounded by the actor's OWN cluster
	// binding, otherwise "sync identity: group system:masters" is a
	// cluster-admin escalation (auto-sync does not re-check the actor).
	cid := cl.ID()
	bu, bg, _ := s.policy.K8sIdentity(ctx, u, cid)
	mine := models.SyncIdentity{Username: bu, Groups: bg}
	hasBinding := bu != "" || len(bg) > 0
	idChanged := prev == nil || !sameIdentity(spec.SyncIdentity, prev.SyncIdentity)
	destChanged := prev == nil || prev.Cluster != spec.Cluster || prev.Namespace != spec.Namespace
	empty := spec.SyncIdentity.Username == "" && len(spec.SyncIdentity.Groups) == 0
	if empty && hasBinding {
		spec.SyncIdentity = mine // default to the actor's own identity
		idChanged = prev == nil || !sameIdentity(spec.SyncIdentity, prev.SyncIdentity)
	}
	if empty && !hasBinding {
		return fmt.Errorf("you have no Kubernetes identity mapping on cluster %q; ask an administrator to create or change this application", spec.Cluster)
	}
	if idChanged && !(hasBinding && sameIdentity(spec.SyncIdentity, mine)) {
		return fmt.Errorf("you may only deploy as your own Kubernetes identity on this cluster; ask an administrator to use a different one")
	}
	if destChanged {
		if !hasBinding {
			return fmt.Errorf("you have no Kubernetes identity mapping on cluster %q", spec.Cluster)
		}
		if allowed := s.policy.AllowedNamespaces(ctx, u, cid); len(allowed) > 0 && !contains(allowed, spec.Namespace) {
			return fmt.Errorf("namespace %q is not in your allowed namespaces", spec.Namespace)
		}
	}
	prevCluster, prevAllowNS := false, []string(nil)
	if prev != nil {
		prevCluster, prevAllowNS = prev.AllowClusterScoped, prev.AllowedNamespaces
	}
	if spec.AllowClusterScoped && !prevCluster {
		return fmt.Errorf("allowing cluster-scoped resources requires clusters:manage")
	}
	if len(spec.AllowedNamespaces) > len(prevAllowNS) {
		return fmt.Errorf("widening allowed namespaces requires clusters:manage")
	}
	return nil
}

func contains(ss []string, v string) bool {
	for _, s := range ss {
		if s == v {
			return true
		}
	}
	return false
}

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	var b appBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
		jsonErr(w, 400, "invalid body")
		return
	}
	name := kstore.Slug(b.Name)
	if name == "" || len(name) > 63 {
		jsonErr(w, 400, "name must be a valid DNS label")
		return
	}
	if err := s.validateApp(r.Context(), u, &b.Spec, nil); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	it, err := s.st.Apps.Create(r.Context(), name, b.Spec)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	_ = s.st.Apps.SetStatus(r.Context(), name, models.AppStatus{Sync: "Unknown", Health: "Unknown", Message: "waiting for first sync"})
	s.gitops.Trigger(name)
	s.audit(r.Context(), u, nil, "create", "application/"+name, b.Spec.Namespace, true, "", false)
	it, _ = s.st.Apps.Get(name)
	writeJSON(w, s.appToDTO(u, it))
}

func (s *Server) updateApp(w http.ResponseWriter, r *http.Request) {
	it, u, ok := s.appFor(w, r, "apps:manage")
	if !ok {
		return
	}
	var b appBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&b); err != nil {
		jsonErr(w, 400, "invalid body")
		return
	}
	prev := it.Spec
	if err := s.validateApp(r.Context(), u, &b.Spec, &prev); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	if _, err := s.st.Apps.Update(r.Context(), it.Name, b.Spec); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	s.gitops.Trigger(it.Name)
	s.audit(r.Context(), u, nil, "update", "application/"+it.Name, b.Spec.Namespace, true, "", false)
	cur, _ := s.st.Apps.Get(it.Name)
	writeJSON(w, s.appToDTO(u, cur))
}

func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) {
	it, u, ok := s.appFor(w, r, "apps:manage")
	if !ok {
		return
	}
	resp := map[string]any{"deleted_resources": 0}
	if r.URL.Query().Get("cascade") == "true" {
		if r.URL.Query().Get("confirm") != it.Name {
			jsonErr(w, 400, "type the application name in 'confirm' to delete its resources")
			return
		}
		cluster, _ := s.st.Clusters.Get(it.Spec.Cluster)
		n, errs, err := s.gitops.Cascade(r.Context(), it.Name, s.authorizeOps(r.Context(), u, cluster.ID(), "", it.Name, "", nil, true), u)
		if err != nil {
			status := 400
			var cr *confirmRequired
			if !errors.As(err, &cr) {
				status = 403
			}
			jsonErr(w, status, err.Error())
			return
		}
		resp["deleted_resources"], resp["errors"] = n, errs
		if len(errs) > 0 {
			writeJSON(w, resp)
			return // keep the app so the user can retry
		}
	}
	if err := s.st.Apps.Delete(r.Context(), it.Name); err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	s.removeAppGrants(r.Context(), it.Name)
	s.audit(r.Context(), u, nil, "delete", "application/"+it.Name, it.Spec.Namespace, true, "", false)
	writeJSON(w, resp)
}

func (s *Server) removeAppGrants(ctx context.Context, app string) {
	for _, usr := range s.st.Users.List() {
		var keep []models.AppGrant
		changed := false
		for _, g := range usr.Spec.AppGrants {
			if g.App == app {
				changed = true
				continue
			}
			keep = append(keep, g)
		}
		if changed {
			usr.Spec.AppGrants = keep
			_, _ = s.st.Users.Update(ctx, usr.Name, usr.Spec)
		}
	}
}

// confirmRequired is returned by authorizeOps when policy asks for confirmation.
type confirmRequired struct{ msg string }

func (c *confirmRequired) Error() string { return c.msg }

// authorizeOps evaluates the safety policy for the acting user against every
// change a sync is about to make. require_confirm needs a valid single-use token.
func (s *Server) authorizeOps(ctx context.Context, u *models.User, clusterID uuid.UUID, token, app, rev string, prune *bool, typedConfirm bool) func([]gitops.Op) error {
	return func(ops []gitops.Op) error {
		needConfirm := false
		for _, op := range ops {
			dec, err := s.policy.Evaluate(ctx, u, clusterID, policy.Request{Verb: op.Verb, Resource: op.Resource, Namespace: op.Namespace, ClusterScoped: op.Namespace == ""})
			if err != nil || !dec.Allowed {
				reason := dec.Reason
				if err != nil {
					reason = err.Error()
				}
				s.auditObject(ctx, u, &clusterID, op.Verb, op.Resource, op.Namespace, op.Name, false, reason, false)
				return fmt.Errorf("blocked by policy: %s %s/%s: %s", op.Verb, op.Kind, op.Name, reason)
			}
			if dec.RequireConfirm {
				needConfirm = true
			}
		}
		if !needConfirm || typedConfirm { // typedConfirm: the caller already made the user type the app name
			return nil
		}
		want := syncConfirmPayload(app, rev, prune)
		if token != "" {
			if pc, ok := s.confirms.Get(token); ok && pc.UserID == u.ID && pc.ClusterID == clusterID && string(pc.Payload) == want {
				s.confirms.Delete(token)
				return nil
			}
			return &confirmRequired{msg: "confirmation is invalid or expired"}
		}
		return &confirmRequired{msg: "policy requires confirmation before this change"}
	}
}

func syncConfirmPayload(app, rev string, prune *bool) string {
	p := "default"
	if prune != nil {
		p = strconv.FormatBool(*prune)
	}
	b, _ := json.Marshal(map[string]string{"type": "app-sync", "app": app, "rev": rev, "prune": p})
	return string(b)
}

type syncBody struct {
	Revision          string `json:"revision"`
	Prune             *bool  `json:"prune"`
	ConfirmationToken string `json:"confirmation_token"`
}

func (s *Server) syncApp(w http.ResponseWriter, r *http.Request) {
	s.runManual(w, r, "sync")
}

func (s *Server) rollbackApp(w http.ResponseWriter, r *http.Request) {
	s.runManual(w, r, "rollback")
}

func (s *Server) runManual(w http.ResponseWriter, r *http.Request, mode string) {
	it, u, ok := s.appFor(w, r, "apps:sync")
	if !ok {
		return
	}
	var b syncBody
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&b)
	cluster, _ := s.st.Clusters.Get(it.Spec.Cluster)
	cid := cluster.ID()
	if mode == "rollback" {
		st := decodeAppStatus(it.Status)
		found := false
		for _, h := range st.History {
			if h.Result == "Succeeded" && h.Revision == b.Revision {
				found = true
			}
		}
		if !found {
			jsonErr(w, 400, "revision is not in this application's successful sync history")
			return
		}
	}
	rev := b.Revision
	req := gitops.Request{Mode: mode, Revision: rev, Actor: u, Prune: b.Prune, PauseAuto: mode == "rollback",
		Authorize: s.authorizeOps(r.Context(), u, cid, b.ConfirmationToken, it.Name, rev, b.Prune, false)}
	// the sync itself must not die with the HTTP request
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 6*time.Minute)
	defer cancel()
	st, err := s.gitops.Reconcile(ctx, it.Name, req)
	var cr *confirmRequired
	if errors.As(err, &cr) {
		if b.ConfirmationToken != "" {
			jsonErr(w, 400, cr.msg)
			return
		}
		token := randHex(24)
		s.confirms.Put(token, pendingConfirmation{UserID: u.ID, ClusterID: cid, Payload: json.RawMessage(syncConfirmPayload(it.Name, rev, b.Prune))}, 5*time.Minute)
		writeJSON(w, map[string]any{"require_confirm": true, "confirmation_token": token, "expires_in_seconds": 300,
			"confirmation_msg": "Safety policy requires confirmation before this " + mode + " changes the cluster"})
		return
	}
	if err != nil && st == nil {
		code := 400
		if errors.Is(err, gitops.ErrBusy) {
			code = 409
		} else if strings.HasPrefix(err.Error(), "blocked by policy") {
			code = 403
		}
		jsonErr(w, code, err.Error())
		return
	}
	cur, _ := s.st.Apps.Get(it.Name)
	d := s.appToDTO(u, cur)
	if st != nil {
		d.Status = *st
	}
	out := map[string]any{"app": d}
	if err != nil {
		out["error"] = err.Error()
	}
	writeJSON(w, out)
}

func decodeAppStatus(raw json.RawMessage) models.AppStatus {
	var st models.AppStatus
	_ = json.Unmarshal(raw, &st)
	return st
}

func (s *Server) refreshApp(w http.ResponseWriter, r *http.Request) {
	it, u, ok := s.appFor(w, r, "apps:sync")
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Minute)
	defer cancel()
	st, err := s.gitops.Reconcile(ctx, it.Name, gitops.Request{Mode: "refresh", Actor: u})
	if errors.Is(err, gitops.ErrBusy) {
		jsonErr(w, 409, err.Error())
		return
	}
	cur, _ := s.st.Apps.Get(it.Name)
	d := s.appToDTO(u, cur)
	if st != nil {
		d.Status = *st
	}
	writeJSON(w, d)
}

func (s *Server) appDiff(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.appFor(w, r, "apps:read")
	if !ok {
		return
	}
	writeJSON(w, s.gitops.Diffs(it.Name))
}

func (s *Server) appTree(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.appFor(w, r, "apps:read")
	if !ok {
		return
	}
	nodes, err := s.gitops.Tree(r.Context(), it.Name)
	if err != nil {
		jsonErr(w, 502, err.Error())
		return
	}
	writeJSON(w, nodes)
}

func (s *Server) appPods(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.appFor(w, r, "apps:read")
	if !ok {
		return
	}
	pods, err := s.gitops.Pods(r.Context(), it.Name)
	if err != nil {
		jsonErr(w, 502, err.Error())
		return
	}
	writeJSON(w, pods)
}

func (s *Server) appEvents(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.appFor(w, r, "apps:read")
	if !ok {
		return
	}
	ev, err := s.gitops.Events(r.Context(), it.Name)
	if err != nil {
		jsonErr(w, 502, err.Error())
		return
	}
	writeJSON(w, ev)
}

func startStream(w http.ResponseWriter, contentType string) (func(), bool) {
	flush, ok := gitops.FlusherOf(w)
	if !ok {
		jsonErr(w, 500, "streaming unsupported")
		return nil, false
	}
	beginStream(w, contentType, flush)
	return flush, true
}

func beginStream(w http.ResponseWriter, contentType string, flush func()) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flush()
}

func (s *Server) appEventStream(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.appFor(w, r, "apps:read")
	if !ok {
		return
	}
	flush, ok := startStream(w, "application/x-ndjson")
	if !ok {
		return
	}
	_ = s.gitops.StreamEvents(r.Context(), it.Name, w, flush)
}

func (s *Server) appLogs(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.appFor(w, r, "apps:read")
	if !ok {
		return
	}
	q := r.URL.Query()
	tail, _ := strconv.ParseInt(q.Get("tail"), 10, 64)
	opts := gitops.LogOptions{Pod: q.Get("pod"), Container: q.Get("container"), Namespace: q.Get("namespace"),
		Follow: q.Get("follow") == "true", Previous: q.Get("previous") == "true", Tail: tail}
	if opts.Pod == "" {
		jsonErr(w, 400, "pod is required")
		return
	}
	flush, ok := gitops.FlusherOf(w)
	if !ok {
		jsonErr(w, 500, "streaming unsupported")
		return
	}
	started := false
	opts.OnStart = func() {
		started = true
		beginStream(w, "text/plain; charset=utf-8", flush)
	}
	if err := s.gitops.StreamLogs(r.Context(), it.Name, opts, w, flush); err != nil {
		if !started {
			jsonErr(w, 400, err.Error())
			return
		}
		fmt.Fprintf(w, "\n[error] %v\n", err)
		flush()
	}
}

func (s *Server) appResource(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.appFor(w, r, "apps:read")
	if !ok {
		return
	}
	q := r.URL.Query()
	d, err := s.gitops.Detail(r.Context(), it.Name, q.Get("kind"), q.Get("namespace"), q.Get("name"))
	if err != nil {
		code := 502
		if strings.Contains(err.Error(), "does not belong") || strings.Contains(err.Error(), "not available") {
			code = 404
		}
		jsonErr(w, code, err.Error())
		return
	}
	writeJSON(w, d)
}
