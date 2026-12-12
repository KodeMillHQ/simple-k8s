package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
	"github.com/kodemillhq/simple-k8s/internal/policy"
)

type storedAction struct {
	Verb      string `json:"verb"`
	Resource  string `json:"resource"`
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Replicas  *int32 `json:"replicas,omitempty"`
	Restart   bool   `json:"restart,omitempty"`
	DryRun    bool   `json:"dry_run"`
}

func (s *Server) canMutate(u *models.User, verb string) bool {
	if u == nil {
		return false
	}
	if verb == "delete" {
		return s.auth.HasPermission(u, "workloads:delete")
	}
	return s.auth.HasPermission(u, "workloads:write")
}

func (s *Server) evaluateAction(w http.ResponseWriter, r *http.Request) {
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	var body storedAction
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	if !s.canMutate(u, body.Verb) {
		s.audit(r.Context(), u, &cid, body.Verb, body.Resource, body.Namespace, false, "your role lacks permission for this action", body.DryRun)
		http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
		return
	}
	req := policy.Request{
		Verb:          body.Verb,
		Resource:      body.Resource,
		Namespace:     body.Namespace,
		ClusterScoped: body.Namespace == "",
	}
	dec, err := s.policy.Evaluate(r.Context(), u, cid, req)
	if err != nil {
		s.audit(r.Context(), u, &cid, body.Verb, body.Resource, body.Namespace, false, err.Error(), body.DryRun)
		http.Error(w, marshalErr(err), http.StatusForbidden)
		return
	}
	s.audit(r.Context(), u, &cid, body.Verb, body.Resource, body.Namespace, dec.Allowed && !dec.RequireConfirm, dec.Reason, body.DryRun)

	resp := map[string]any{"decision": dec}
	if dec.Allowed && dec.RequireConfirm && !body.DryRun {
		token, err := s.storeConfirmation(r.Context(), u.ID, cid, body)
		if err != nil {
			http.Error(w, `{"error":"confirmation"}`, http.StatusInternalServerError)
			return
		}
		resp["confirmation_token"] = token
		resp["expires_in_seconds"] = 300
	}
	writeJSON(w, resp)
}

func (s *Server) storeConfirmation(ctx context.Context, userID, clusterID uuid.UUID, body any) (string, error) {
	tokenBytes := make([]byte, 24)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", err
	}
	token := hex.EncodeToString(tokenBytes)
	payload, _ := json.Marshal(body)
	s.confirms.Put(token, pendingConfirmation{UserID: userID, ClusterID: clusterID, Payload: payload}, 5*time.Minute)
	return token, nil
}

func (s *Server) executeAction(w http.ResponseWriter, r *http.Request) {
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	var body storedAction
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	// Every refusal on this path is audited too: a client can call execute directly
	// without going through evaluate, and a blocked attempt is exactly what an audit
	// log is for.
	if !s.canMutate(u, body.Verb) {
		s.audit(r.Context(), u, &cid, body.Verb, body.Resource, body.Namespace, false, "your role lacks permission for this action", body.DryRun)
		http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
		return
	}
	dec, err := s.policy.Evaluate(r.Context(), u, cid, policy.Request{
		Verb: body.Verb, Resource: body.Resource, Namespace: body.Namespace, ClusterScoped: body.Namespace == "",
	})
	if err != nil || !dec.Allowed {
		reason := dec.Reason
		if err != nil {
			reason = err.Error()
		}
		s.audit(r.Context(), u, &cid, body.Verb, body.Resource, body.Namespace, false, reason, body.DryRun)
		http.Error(w, marshalErr(fmt.Errorf("%s", reason)), http.StatusForbidden)
		return
	}
	if dec.RequireConfirm {
		s.audit(r.Context(), u, &cid, body.Verb, body.Resource, body.Namespace, false, "confirmation required but not given", body.DryRun)
		http.Error(w, `{"error":"confirmation required"}`, http.StatusConflict)
		return
	}
	if err := s.performAction(w, r, cid, u, body); err != nil {
		return
	}
	writeJSON(w, map[string]string{"status": "completed"})
}

func (s *Server) confirmAction(w http.ResponseWriter, r *http.Request) {
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	var body struct {
		ConfirmationToken string `json:"confirmation_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	pc, ok := s.confirms.Get(body.ConfirmationToken)
	if !ok || pc.UserID != u.ID || pc.ClusterID != cid {
		s.audit(r.Context(), u, &cid, "confirm", "confirmation", "", false, "invalid or expired confirmation token", false)
		http.Error(w, `{"error":"invalid or expired confirmation"}`, http.StatusBadRequest)
		return
	}
	var action storedAction
	if err := json.Unmarshal(pc.Payload, &action); err != nil {
		http.Error(w, `{"error":"bad payload"}`, http.StatusInternalServerError)
		return
	}
	if err := s.performAction(w, r, cid, u, action); err != nil {
		return
	}
	s.confirms.Delete(body.ConfirmationToken)
	writeJSON(w, map[string]string{"status": "completed", "message": fmt.Sprintf("%s %s/%s", action.Verb, action.Kind, action.Name)})
}

func (s *Server) performAction(w http.ResponseWriter, r *http.Request, cid uuid.UUID, u *models.User, action storedAction) error {
	cluster, err := s.clusterByID(r.Context(), cid)
	if err != nil {
		http.Error(w, `{"error":"cluster"}`, http.StatusNotFound)
		return err
	}
	user, groups, _ := s.impersonate(r.Context(), u, cid)
	cs, err := s.k8s.ResolveClientset(r.Context(), cluster.ContextName, k8s.Impersonation{Username: user, Groups: groups})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return err
	}
	if err := runStoredAction(r.Context(), cs, action); err != nil {
		s.audit(r.Context(), u, &cid, action.Verb, action.Resource, action.Namespace, false, err.Error(), false)
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return err
	}
	s.audit(r.Context(), u, &cid, action.Verb, action.Resource, action.Namespace, true, "", false)
	return nil
}

func runStoredAction(ctx context.Context, cs kubernetes.Interface, action storedAction) error {
	prop := metav1.DeletePropagationForeground
	del := metav1.DeleteOptions{PropagationPolicy: &prop}
	switch {
	case action.Verb == "delete" && action.Resource == "deployments":
		return cs.AppsV1().Deployments(action.Namespace).Delete(ctx, action.Name, del)
	case action.Verb == "delete" && action.Resource == "statefulsets":
		return cs.AppsV1().StatefulSets(action.Namespace).Delete(ctx, action.Name, del)
	case action.Verb == "delete" && action.Resource == "daemonsets":
		return cs.AppsV1().DaemonSets(action.Namespace).Delete(ctx, action.Name, del)
	case action.Verb == "delete" && action.Resource == "jobs":
		return cs.BatchV1().Jobs(action.Namespace).Delete(ctx, action.Name, del)
	case action.Verb == "delete" && action.Resource == "cronjobs":
		return cs.BatchV1().CronJobs(action.Namespace).Delete(ctx, action.Name, del)
	case action.Verb == "delete" && action.Resource == "pods":
		return cs.CoreV1().Pods(action.Namespace).Delete(ctx, action.Name, del)
	case action.Restart:
		return restartWorkload(ctx, cs, action)
	case action.Replicas != nil:
		if *action.Replicas < 0 || *action.Replicas > 1000 {
			return fmt.Errorf("replicas must be between 0 and 1000")
		}
		return scaleWorkload(ctx, cs, action, *action.Replicas)
	default:
		return fmt.Errorf("unsupported action")
	}
}

func restartWorkload(ctx context.Context, cs kubernetes.Interface, action storedAction) error {
	patch := []byte(fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"%s"}}}}}`, time.Now().Format(time.RFC3339)))
	opt := metav1.PatchOptions{}
	switch action.Resource {
	case "deployments":
		_, err := cs.AppsV1().Deployments(action.Namespace).Patch(ctx, action.Name, types.StrategicMergePatchType, patch, opt)
		return err
	case "statefulsets":
		_, err := cs.AppsV1().StatefulSets(action.Namespace).Patch(ctx, action.Name, types.StrategicMergePatchType, patch, opt)
		return err
	case "daemonsets":
		_, err := cs.AppsV1().DaemonSets(action.Namespace).Patch(ctx, action.Name, types.StrategicMergePatchType, patch, opt)
		return err
	default:
		return fmt.Errorf("restart is not supported for %s", action.Resource)
	}
}

func scaleWorkload(ctx context.Context, cs kubernetes.Interface, action storedAction, replicas int32) error {
	switch action.Resource {
	case "deployments":
		scale, err := cs.AppsV1().Deployments(action.Namespace).GetScale(ctx, action.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		scale.Spec.Replicas = replicas
		_, err = cs.AppsV1().Deployments(action.Namespace).UpdateScale(ctx, action.Name, scale, metav1.UpdateOptions{})
		return err
	case "statefulsets":
		scale, err := cs.AppsV1().StatefulSets(action.Namespace).GetScale(ctx, action.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		scale.Spec.Replicas = replicas
		_, err = cs.AppsV1().StatefulSets(action.Namespace).UpdateScale(ctx, action.Name, scale, metav1.UpdateOptions{})
		return err
	default:
		return fmt.Errorf("scale is not supported for %s", action.Resource)
	}
}
