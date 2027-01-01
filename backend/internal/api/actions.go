package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
	"github.com/kodemillhq/simple-k8s/internal/policy"
)

// storedAction is one change to one object. Exactly one operation is set:
// delete (by verb), restart, scale, rollback or cordon/uncordon.
type storedAction struct {
	Verb      string `json:"verb"`
	Resource  string `json:"resource"`
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Replicas  *int32 `json:"replicas,omitempty"`
	Restart   bool   `json:"restart,omitempty"`
	// Revision rolls the workload back to this earlier revision.
	Revision *int64 `json:"revision,omitempty"`
	// Unschedulable cordons (true) or uncordons (false) a node.
	Unschedulable *bool `json:"unschedulable,omitempty"`
	DryRun        bool  `json:"dry_run"`
}

const maxReplicas = 1000

var (
	deletableResources = map[string]bool{"deployments": true, "statefulsets": true, "daemonsets": true, "jobs": true, "cronjobs": true, "pods": true}
	rolloutResources   = map[string]bool{"deployments": true, "statefulsets": true, "daemonsets": true}
	scalableResources  = map[string]bool{"deployments": true, "statefulsets": true}
)

// validate ties the verb to what the action really does. The safety policy is
// evaluated on the verb, so a client must not be able to label a scale "get".
func (a storedAction) validate() error {
	if a.Name == "" {
		return errors.New("name is required")
	}
	ops := 0
	for _, set := range []bool{a.Restart, a.Replicas != nil, a.Revision != nil, a.Unschedulable != nil} {
		if set {
			ops++
		}
	}
	if a.Verb == "delete" {
		if ops != 0 || !deletableResources[a.Resource] {
			return errors.New("unsupported action")
		}
	} else if a.Verb != "update" || ops != 1 {
		return errors.New("unsupported action: use verb \"delete\", or \"update\" with exactly one of restart, replicas, revision or unschedulable")
	}
	switch {
	case (a.Restart || a.Revision != nil) && !rolloutResources[a.Resource]:
		return fmt.Errorf("not supported for %s", a.Resource)
	case a.Replicas != nil && !scalableResources[a.Resource]:
		return fmt.Errorf("scale is not supported for %s", a.Resource)
	case a.Replicas != nil && (*a.Replicas < 0 || *a.Replicas > maxReplicas):
		return fmt.Errorf("replicas must be between 0 and %d", maxReplicas)
	case (a.Unschedulable != nil) != (a.Resource == "nodes"):
		return fmt.Errorf("not supported for %s", a.Resource)
	case a.Resource == "nodes" && a.Namespace != "":
		return errors.New("nodes have no namespace")
	case a.Resource != "nodes" && a.Namespace == "":
		return errors.New("namespace is required")
	}
	return nil
}

// permission is the dashboard permission the action needs.
func (a storedAction) permission() string {
	switch {
	case a.Resource == "nodes":
		return "nodes:cordon"
	case a.Verb == "delete":
		return "workloads:delete"
	default:
		return "workloads:write"
	}
}

func (a storedAction) policyRequest() policy.Request {
	return policy.Request{Verb: a.Verb, Resource: a.Resource, Namespace: a.Namespace, ClusterScoped: a.Namespace == ""}
}

func (s *Server) canMutate(u *models.User, a storedAction) bool {
	return u != nil && s.auth.HasPermission(u, a.permission())
}

func (s *Server) auditAction(ctx context.Context, u *models.User, cid uuid.UUID, a storedAction, allowed bool, reason string) {
	s.auditObject(ctx, u, &cid, a.Verb, a.Resource, a.Namespace, a.Name, allowed, reason, a.DryRun)
}

// readAction decodes and validates the request body of evaluate and execute.
func readAction(w http.ResponseWriter, r *http.Request) (uuid.UUID, storedAction, bool) {
	var body storedAction
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid id")
		return cid, body, false
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body")
		return cid, body, false
	}
	if err := body.validate(); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return cid, body, false
	}
	return cid, body, true
}

func (s *Server) evaluateAction(w http.ResponseWriter, r *http.Request) {
	cid, body, ok := readAction(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	// Evaluating changes nothing, so only refusals are audited, marked as a dry run.
	// The change itself is audited when it runs.
	checked := body
	checked.DryRun = true
	if !s.canMutate(u, body) {
		s.auditAction(r.Context(), u, cid, checked, false, noPermission)
		jsonErr(w, http.StatusForbidden, noPermission)
		return
	}
	dec, err := s.policy.Evaluate(r.Context(), u, cid, body.policyRequest())
	if err != nil {
		s.auditAction(r.Context(), u, cid, checked, false, err.Error())
		http.Error(w, marshalErr(err), http.StatusForbidden)
		return
	}
	if !dec.Allowed {
		s.auditAction(r.Context(), u, cid, checked, false, dec.Reason)
	}

	resp := map[string]any{"decision": dec, "impact": s.actionImpact(r.Context(), u, cid, body)}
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
	cid, body, ok := readAction(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	if body.DryRun { // it would run for real and be audited as a dry run
		jsonErr(w, http.StatusBadRequest, "execute has no dry run; use evaluate")
		return
	}
	// Every refusal on this path is audited too: a client can call execute directly
	// without going through evaluate, and a blocked attempt is exactly what an audit
	// log is for.
	if status, err := s.authorizeAction(r.Context(), u, cid, body, false); err != nil {
		http.Error(w, marshalErr(err), status)
		return
	}
	if status, err := s.performAction(r.Context(), cid, u, body); err != nil {
		http.Error(w, marshalErr(err), status)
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
	if ok && pc.UserID == u.ID && pc.ClusterID == cid {
		_, ok = s.confirms.Take(body.ConfirmationToken) // single use, even for two requests at once
	} else {
		ok = false // someone else's token stays valid for its owner
	}
	if !ok {
		s.audit(r.Context(), u, &cid, "confirm", "confirmation", "", false, "invalid or expired confirmation token", false)
		http.Error(w, `{"error":"invalid or expired confirmation"}`, http.StatusBadRequest)
		return
	}
	var action storedAction
	if err := json.Unmarshal(pc.Payload, &action); err != nil {
		http.Error(w, `{"error":"bad payload"}`, http.StatusInternalServerError)
		return
	}
	if err := action.validate(); err != nil { // for example a token issued for a manifest
		jsonErr(w, http.StatusBadRequest, "invalid or expired confirmation")
		return
	}
	// access may have been taken away since the confirmation was issued
	if status, err := s.authorizeAction(r.Context(), u, cid, action, true); err != nil {
		http.Error(w, marshalErr(err), status)
		return
	}
	if status, err := s.performAction(r.Context(), cid, u, action); err != nil {
		http.Error(w, marshalErr(err), status)
		return
	}
	writeJSON(w, map[string]string{"status": "completed", "message": fmt.Sprintf("%s %s/%s", action.Verb, action.Kind, action.Name)})
}

const noPermission = "your role lacks permission for this action"

// authorizeAction checks the dashboard permission and the safety policy, and
// audits a refusal. confirmed means a person has already confirmed this change.
func (s *Server) authorizeAction(ctx context.Context, u *models.User, cid uuid.UUID, a storedAction, confirmed bool) (int, error) {
	if !s.canMutate(u, a) {
		s.auditAction(ctx, u, cid, a, false, noPermission)
		return http.StatusForbidden, errors.New(noPermission)
	}
	dec, err := s.policy.Evaluate(ctx, u, cid, a.policyRequest())
	if err == nil && !dec.Allowed {
		err = errors.New(dec.Reason)
	}
	if err != nil {
		s.auditAction(ctx, u, cid, a, false, err.Error())
		return http.StatusForbidden, err
	}
	if dec.RequireConfirm && !confirmed {
		s.auditAction(ctx, u, cid, a, false, "confirmation required but not given")
		return http.StatusConflict, errors.New("confirmation required")
	}
	return http.StatusOK, nil
}

// performAction runs an authorized action as the user's Kubernetes identity and
// audits the outcome. On error it also returns the HTTP status to answer with.
func (s *Server) performAction(ctx context.Context, cid uuid.UUID, u *models.User, action storedAction) (int, error) {
	cs, err := s.userClientset(ctx, u, cid)
	if err == nil {
		err = s.runStoredAction(ctx, cs, action)
	}
	if err != nil {
		s.auditAction(ctx, u, cid, action, false, err.Error())
		return http.StatusBadGateway, err
	}
	s.auditAction(ctx, u, cid, action, true, "")
	return http.StatusOK, nil
}

// userClientset is a client for the cluster acting as the user's mapped identity.
func (s *Server) userClientset(ctx context.Context, u *models.User, cid uuid.UUID) (kubernetes.Interface, error) {
	cluster, err := s.clusterByID(ctx, cid)
	if err != nil {
		return nil, errors.New("cluster not found")
	}
	user, groups, err := s.impersonate(ctx, u, cid)
	if err != nil {
		return nil, err
	}
	return s.clientset(ctx, cluster.ContextName, k8s.Impersonation{Username: user, Groups: groups})
}

func (s *Server) runStoredAction(ctx context.Context, cs kubernetes.Interface, action storedAction) error {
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
	case action.Revision != nil:
		return s.rollbackWorkload(ctx, cs, action)
	case action.Unschedulable != nil:
		patch := []byte(fmt.Sprintf(`{"spec":{"unschedulable":%t}}`, *action.Unschedulable))
		_, err := cs.CoreV1().Nodes().Patch(ctx, action.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		return err
	case action.Replicas != nil:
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

// scaleWorkload retries on a conflict: the controller updates the object all the
// time while a rollout is going on, which is often just when people scale.
func scaleWorkload(ctx context.Context, cs kubernetes.Interface, action storedAction, replicas int32) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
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
	})
}
