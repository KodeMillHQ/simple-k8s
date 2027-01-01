package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/transport/spdy"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/policy"
)

func (s *Server) execPod(w http.ResponseWriter, r *http.Request) {
	cid, ns, name, ok := podPath(w, r)
	if !ok {
		return
	}
	var body struct {
		Container         string   `json:"container"`
		Command           []string `json:"command"`
		ConfirmationToken string   `json:"confirmation_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Command) == 0 || len(body.Command) > 8 {
		http.Error(w, `{"error":"provide 1 to 8 command arguments"}`, http.StatusBadRequest)
		return
	}
	for _, arg := range body.Command {
		if len(arg) == 0 || len(arg) > 200 {
			http.Error(w, `{"error":"each argument must be 1 to 200 characters"}`, http.StatusBadRequest)
			return
		}
	}
	u, _ := auth.UserFromContext(r.Context())
	dec, err := s.policy.Evaluate(r.Context(), u, cid, policy.Request{
		Verb: "create", Resource: "pods/exec", Namespace: ns,
	})
	if err != nil || !dec.Allowed {
		reason := dec.Reason
		if err != nil {
			reason = err.Error()
		}
		http.Error(w, marshalErr(fmt.Errorf("%s", reason)), http.StatusForbidden)
		return
	}
	if body.ConfirmationToken == "" {
		token, err := s.storeConfirmation(r.Context(), u.ID, cid, map[string]any{
			"verb": "create", "resource": "pods/exec", "namespace": ns, "kind": "Pod", "name": name,
			"container": body.Container, "command": body.Command,
		})
		if err != nil {
			http.Error(w, `{"error":"confirmation"}`, http.StatusInternalServerError)
			return
		}
		msg := dec.ConfirmationMsg
		if msg == "" {
			msg = "This runs once inside the container and stops after 20 seconds. It is not a shell."
		}
		writeJSON(w, map[string]any{"require_confirm": true, "confirmation_token": token, "message": msg})
		return
	}
	if body.ConfirmationToken != "" {
		if err := s.consumeExecToken(r, cid, u.ID, body.ConfirmationToken, ns, name, body.Container, body.Command); err != nil {
			http.Error(w, marshalErr(err), http.StatusBadRequest)
			return
		}
	}
	cluster, err := s.clusterByID(r.Context(), cid)
	if err != nil {
		http.Error(w, `{"error":"cluster"}`, http.StatusNotFound)
		return
	}
	user, groups, _ := s.impersonate(r.Context(), u, cid)
	cs, cfg, err := s.k8s.Clientset(r.Context(), cluster.ContextName, k8s.Impersonation{Username: user, Groups: groups})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return
	}
	req := cs.CoreV1().RESTClient().Post().Resource("pods").Namespace(ns).Name(name).SubResource("exec")
	req.VersionedParams(&corev1.PodExecOptions{
		Container: body.Container,
		Command:   body.Command,
		Stdout:    true,
		Stderr:    true,
	}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(cfg, http.MethodPost, req.URL())
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	stdout, stderr := &capBuffer{max: 256 * 1024}, &capBuffer{max: 64 * 1024}
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: stdout, Stderr: stderr})
	s.auditObject(r.Context(), u, &cid, "create", "pods/exec", ns, name, err == nil, errString(err), false)
	if err != nil && stdout.Len() == 0 && stderr.Len() == 0 {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return
	}
	writeJSON(w, map[string]string{"stdout": stdout.String(), "stderr": stderr.String(), "error": errString(err)})
}

func (s *Server) startPortForward(w http.ResponseWriter, r *http.Request) {
	cid, ns, name, ok := podPath(w, r)
	if !ok {
		return
	}
	var body struct {
		Port              int    `json:"port"`
		TTLSeconds        int    `json:"ttl_seconds"`
		ConfirmationToken string `json:"confirmation_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Port < 1 || body.Port > 65535 {
		http.Error(w, `{"error":"port is required"}`, http.StatusBadRequest)
		return
	}
	if body.TTLSeconds <= 0 || body.TTLSeconds > 900 {
		body.TTLSeconds = 600
	}
	u, _ := auth.UserFromContext(r.Context())
	dec, err := s.policy.Evaluate(r.Context(), u, cid, policy.Request{
		Verb: "create", Resource: "pods/portforward", Namespace: ns,
	})
	if err != nil || !dec.Allowed {
		reason := dec.Reason
		if err != nil {
			reason = err.Error()
		}
		http.Error(w, marshalErr(fmt.Errorf("%s", reason)), http.StatusForbidden)
		return
	}
	if body.ConfirmationToken == "" {
		token, err := s.storeConfirmation(r.Context(), u.ID, cid, map[string]any{
			"verb": "create", "resource": "pods/portforward", "namespace": ns, "name": name, "port": body.Port,
		})
		if err != nil {
			http.Error(w, `{"error":"confirmation"}`, http.StatusInternalServerError)
			return
		}
		msg := dec.ConfirmationMsg
		if msg == "" {
			msg = "This opens 127.0.0.1 on this machine for a limited time. It is not reachable from other hosts."
		}
		writeJSON(w, map[string]any{"require_confirm": true, "confirmation_token": token, "message": msg})
		return
	}
	if err := s.consumeForwardToken(r, cid, u.ID, body.ConfirmationToken, ns, name, body.Port); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	cluster, err := s.clusterByID(r.Context(), cid)
	if err != nil {
		http.Error(w, `{"error":"cluster"}`, http.StatusNotFound)
		return
	}
	user, groups, _ := s.impersonate(r.Context(), u, cid)
	cs, cfg, err := s.k8s.Clientset(r.Context(), cluster.ContextName, k8s.Impersonation{Username: user, Groups: groups})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return
	}
	transport, upgrader, err := spdy.RoundTripperFor(cfg)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return
	}
	req := cs.CoreV1().RESTClient().Post().Resource("pods").Namespace(ns).Name(name).SubResource("portforward")
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, req.URL())
	stop := make(chan struct{})
	ready := make(chan struct{})
	fw, err := portforward.NewOnAddresses(dialer, []string{"127.0.0.1"}, []string{fmt.Sprintf("0:%d", body.Port)}, stop, ready, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return
	}
	go func() { _ = fw.ForwardPorts() }()
	select {
	case <-ready:
	case <-time.After(8 * time.Second):
		close(stop)
		http.Error(w, `{"error":"port-forward did not become ready"}`, http.StatusGatewayTimeout)
		return
	}
	ports, err := fw.GetPorts()
	if err != nil || len(ports) == 0 {
		close(stop)
		http.Error(w, `{"error":"no local port"}`, http.StatusBadGateway)
		return
	}
	id := newToken()
	expires := time.Now().Add(time.Duration(body.TTLSeconds) * time.Second)
	s.forwards.mu.Lock()
	s.forwards.items[id] = &forwardSession{userID: u.ID, clusterID: cid, stop: stop, localPort: int(ports[0].Local), expires: expires}
	s.forwards.mu.Unlock()
	time.AfterFunc(time.Duration(body.TTLSeconds)*time.Second, func() { _, _ = s.endForward(id, u.ID) })
	s.auditObject(r.Context(), u, &cid, "create", "pods/portforward", ns, name, true, "", false)
	writeJSON(w, map[string]any{
		"session_id":    id,
		"local_address": fmt.Sprintf("127.0.0.1:%d", ports[0].Local),
		"expires_at":    expires.Format(time.RFC3339),
		"pod_port":      body.Port,
	})
}

func (s *Server) stopPortForward(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	id := chi.URLParam(r, "sessionID")
	session, ok := s.endForward(id, u.ID)
	if !ok {
		http.Error(w, `{"error":"session not found"}`, http.StatusNotFound)
		return
	}
	s.audit(r.Context(), u, &session.clusterID, "delete", "pods/portforward", "", true, "", false)
	writeJSON(w, map[string]string{"status": "stopped"})
}

func (s *Server) endForward(id string, userID uuid.UUID) (*forwardSession, bool) {
	s.forwards.mu.Lock()
	defer s.forwards.mu.Unlock()
	session, ok := s.forwards.items[id]
	if !ok || session.userID != userID {
		return nil, false
	}
	close(session.stop)
	delete(s.forwards.items, id)
	return session, true
}

func podPath(w http.ResponseWriter, r *http.Request) (uuid.UUID, string, string, bool) {
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return uuid.Nil, "", "", false
	}
	return cid, chi.URLParam(r, "namespace"), chi.URLParam(r, "name"), true
}

func (s *Server) consumeExecToken(r *http.Request, cid, userID uuid.UUID, token, ns, name, container string, command []string) error {
	raw, err := s.takeToken(r, cid, userID, token)
	if err != nil {
		return err
	}
	var payload struct {
		Namespace string   `json:"namespace"`
		Name      string   `json:"name"`
		Container string   `json:"container"`
		Command   []string `json:"command"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("bad confirmation")
	}
	if payload.Namespace != ns || payload.Name != name || payload.Container != container || len(payload.Command) != len(command) {
		return fmt.Errorf("confirmation does not match this command")
	}
	for i := range command {
		if payload.Command[i] != command[i] {
			return fmt.Errorf("confirmation does not match this command")
		}
	}
	return nil
}

func (s *Server) consumeForwardToken(r *http.Request, cid, userID uuid.UUID, token, ns, name string, port int) error {
	raw, err := s.takeToken(r, cid, userID, token)
	if err != nil {
		return err
	}
	var payload struct {
		Resource  string `json:"resource"`
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Port      int    `json:"port"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("bad confirmation")
	}
	if payload.Resource != "pods/portforward" || payload.Namespace != ns || payload.Name != name || payload.Port != port {
		return fmt.Errorf("confirmation does not match this port-forward")
	}
	return nil
}

func (s *Server) takeToken(r *http.Request, cid, userID uuid.UUID, token string) (json.RawMessage, error) {
	pc, ok := s.confirms.Take(token)
	if !ok || pc.UserID != userID || pc.ClusterID != cid {
		return nil, fmt.Errorf("invalid or expired confirmation")
	}
	return pc.Payload, nil
}

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type capBuffer struct {
	buf bytes.Buffer
	max int
}

func (c *capBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remain := c.max - c.buf.Len()
	if remain > 0 {
		chunk := p
		if len(chunk) > remain {
			chunk = chunk[:remain]
		}
		_, _ = c.buf.Write(chunk)
	}
	return n, nil
}

func (c *capBuffer) Len() int       { return c.buf.Len() }
func (c *capBuffer) String() string { return c.buf.String() }

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
