package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/restmapper"

	"github.com/kodemillhq/simple-k8s/internal/advice"
	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
	"github.com/kodemillhq/simple-k8s/internal/policy"
)

type applyBody struct {
	YAML              string `json:"yaml"`
	Indexes           []int  `json:"indexes"`
	DefaultNamespace  string `json:"default_namespace"`
	ConfirmationToken string `json:"confirmation_token"`
}

var errHandled = errors.New("handled")

// previewedDoc is the dry-run result of one document with what the rules say about it.
type previewedDoc struct {
	k8s.ApplyDocument
	Policy policy.Decision `json:"policy"`
	Advice []advice.Advice `json:"advice"`
}

func (d previewedDoc) request() policy.Request {
	verb := "create"
	if d.Operation == "update" {
		verb = "update"
	}
	return policy.Request{Verb: verb, Resource: kindToResource(d.Kind), Namespace: d.Namespace, ClusterScoped: d.Namespace == ""}
}

// applyPlan is a manifest checked against the cluster and the rules, ready to send.
type applyPlan struct {
	docs    []*unstructured.Unstructured
	indexes []int
	dc      dynamic.Interface
	mapper  *restmapper.DeferredDiscoveryRESTMapper
	preview []previewedDoc
}

// planApply dry-runs the chosen documents as the user and evaluates policy and advice.
func (s *Server) planApply(ctx context.Context, u *models.User, cluster *models.Cluster, body applyBody) (*applyPlan, error) {
	docs, indexes, err := prepareApplyDocs(body)
	if err != nil {
		return nil, &applyError{http.StatusBadRequest, err}
	}
	user, groups, err := s.impersonate(ctx, u, cluster.ID)
	if err != nil {
		return nil, &applyError{http.StatusForbidden, err}
	}
	dc, mapper, err := s.k8s.DynamicClient(ctx, cluster.ContextName, k8s.Impersonation{Username: user, Groups: groups})
	if err != nil {
		return nil, err
	}
	k8s.ApplyDefaultNamespace(mapper, docs, body.DefaultNamespace)
	plan := &applyPlan{docs: docs, indexes: indexes, dc: dc, mapper: mapper}
	levels := s.policy.AdviceLevels(u)
	for i, p := range k8s.PreviewApply(ctx, dc, mapper, docs) {
		p.Index = indexes[i]
		d := previewedDoc{ApplyDocument: p}
		if d.Policy, err = s.policy.Evaluate(ctx, u, cluster.ID, d.request()); err != nil {
			d.Policy.Allowed = false
		}
		// Judge the object as it would be stored: an update may send only a few
		// fields. Without that result an update cannot be judged, and it is refused anyway.
		if p.Result != nil {
			d.Advice = advice.Check(p.Result, levels)
		} else if p.Operation == "create" {
			d.Advice = advice.Check(docs[i], levels)
		}
		plan.preview = append(plan.preview, d)
	}
	return plan, nil
}

// authorizeApply refuses the plan when a rule denies a document, its dry run
// fails or a blocking check fires, and audits the refusal. It reports whether a
// confirmation is still needed.
func (s *Server) authorizeApply(ctx context.Context, u *models.User, cid uuid.UUID, plan *applyPlan) (needConfirm bool, err error) {
	refuse := func(d previewedDoc, status int, reason string) error {
		req := d.request()
		s.auditObject(ctx, u, &cid, req.Verb, req.Resource, req.Namespace, d.Name, false, reason, false)
		return &applyError{status, errors.New(reason)}
	}
	for _, d := range plan.preview { // policy first: its answer matters more than a failed dry run
		if !d.Policy.Allowed {
			return false, refuse(d, http.StatusForbidden, d.Policy.Reason)
		}
		needConfirm = needConfirm || d.Policy.RequireConfirm
	}
	for _, d := range plan.preview {
		if !d.DryRunOK {
			msg := d.Error
			if msg == "" {
				msg = "dry-run failed"
			}
			return false, refuse(d, http.StatusConflict, fmt.Sprintf("%s/%s: %s", d.Kind, d.Name, msg))
		}
		if a, blocked := advice.Blocked(d.Advice); blocked {
			return false, refuse(d, http.StatusForbidden, fmt.Sprintf("%s/%s is blocked by a manifest check. %s %s", d.Kind, d.Name, a.Message, a.Fix))
		}
	}
	return needConfirm, nil
}

// runApply sends the documents and audits each one.
func (s *Server) runApply(ctx context.Context, u *models.User, cid uuid.UUID, plan *applyPlan) []k8s.ApplyDocument {
	results := k8s.ApplyDocuments(ctx, plan.dc, plan.mapper, plan.docs)
	for i, res := range results {
		results[i].Index = plan.indexes[i]
		s.auditObject(ctx, u, &cid, res.Operation, kindToResource(res.Kind), res.Namespace, res.Name, res.Error == "", res.Error, false)
	}
	return results
}

// applyError carries the HTTP status a refused or invalid apply should answer with.
type applyError struct {
	status int
	err    error
}

func (e *applyError) Error() string { return e.err.Error() }

func writeApplyError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	var ae *applyError
	if errors.As(err, &ae) {
		status = ae.status
	}
	http.Error(w, marshalErr(err), status)
}

// readApply decodes the request and builds the plan; it has answered when ok is false.
func (s *Server) readApply(w http.ResponseWriter, r *http.Request) (body applyBody, u *models.User, cluster *models.Cluster, plan *applyPlan, ok bool) {
	u, _ = auth.UserFromContext(r.Context())
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	if cluster, err = s.clusterByID(r.Context(), cid); err != nil {
		jsonErr(w, http.StatusNotFound, "not found")
		return
	}
	if plan, err = s.planApply(r.Context(), u, cluster, body); err != nil {
		writeApplyError(w, err)
		return
	}
	return body, u, cluster, plan, true
}

func (s *Server) previewYAML(w http.ResponseWriter, r *http.Request) {
	if _, _, _, plan, ok := s.readApply(w, r); ok {
		writeJSON(w, map[string]any{"documents": plan.preview})
	}
}

func (s *Server) applyYAML(w http.ResponseWriter, r *http.Request) {
	body, u, cluster, plan, ok := s.readApply(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	needConfirm, err := s.authorizeApply(ctx, u, cluster.ID, plan)
	if err != nil {
		writeApplyError(w, err)
		return
	}
	if needConfirm && body.ConfirmationToken == "" {
		token, err := s.storeYAMLConfirmation(ctx, u.ID, cluster.ID, body)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, "confirmation")
			return
		}
		writeJSON(w, map[string]any{
			"require_confirm":    true,
			"confirmation_token": token,
			"expires_in_seconds": 300,
			"confirmation_msg":   "Policy requires confirmation before applying this manifest",
		})
		return
	}
	if needConfirm {
		if err := s.consumeYAMLConfirmation(ctx, u.ID, cluster.ID, body.ConfirmationToken, body); err != nil {
			s.audit(ctx, u, &cluster.ID, "confirm", "confirmation", "", false, err.Error(), false)
			http.Error(w, marshalErr(err), http.StatusBadRequest)
			return
		}
	}
	writeJSON(w, map[string]any{"documents": s.runApply(ctx, u, cluster.ID, plan)})
}

func (s *Server) getObjectYAML(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	apiVersion, kind, name := q.Get("api_version"), q.Get("kind"), q.Get("name")
	namespace := q.Get("namespace")
	if apiVersion == "" || kind == "" || name == "" {
		http.Error(w, `{"error":"api_version, kind, and name are required"}`, http.StatusBadRequest)
		return
	}
	if strings.EqualFold(kind, "Secret") {
		http.Error(w, `{"error":"secret values stay in the cluster"}`, http.StatusBadRequest)
		return
	}
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		dc, mapper, err := s.k8s.DynamicClient(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		obj := &unstructured.Unstructured{}
		obj.SetAPIVersion(apiVersion)
		obj.SetKind(kind)
		obj.SetNamespace(namespace)
		obj.SetName(name)
		gvr, err := k8s.GVRForObject(mapper, obj)
		if err != nil {
			return err
		}
		ri := dc.Resource(gvr)
		var got *unstructured.Unstructured
		if namespace != "" {
			got, err = ri.Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		} else {
			got, err = ri.Get(ctx, name, metav1.GetOptions{})
		}
		if err != nil {
			return err
		}
		if strings.EqualFold(got.GetKind(), "Secret") {
			http.Error(w, `{"error":"secret values stay in the cluster"}`, http.StatusBadRequest)
			return errHandled
		}
		text, err := k8s.ManifestYAML(got)
		if err != nil {
			return err
		}
		writeJSON(w, map[string]string{"yaml": text})
		return nil
	})
}

func (s *Server) storeYAMLConfirmation(ctx context.Context, userID, clusterID uuid.UUID, body applyBody) (string, error) {
	tokenBytes := make([]byte, 24)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", err
	}
	token := hex.EncodeToString(tokenBytes)
	payload, _ := json.Marshal(confirmPayload(body))
	s.confirms.Put(token, pendingConfirmation{UserID: userID, ClusterID: clusterID, Payload: payload}, 5*time.Minute)
	return token, nil
}

func (s *Server) consumeYAMLConfirmation(ctx context.Context, userID, clusterID uuid.UUID, token string, body applyBody) error {
	pc, ok := s.confirms.Get(token)
	if !ok || pc.UserID != userID || pc.ClusterID != clusterID {
		return fmt.Errorf("invalid or expired confirmation")
	}
	var saved yamlConfirm
	if err := json.Unmarshal(pc.Payload, &saved); err != nil {
		return err
	}
	want := confirmPayload(body)
	if saved.YAML != want.YAML || saved.DefaultNamespace != want.DefaultNamespace || !reflect.DeepEqual(saved.Indexes, want.Indexes) {
		return fmt.Errorf("manifest changed since confirmation was issued")
	}
	if _, ok := s.confirms.Take(token); !ok { // another request was faster
		return fmt.Errorf("invalid or expired confirmation")
	}
	return nil
}

type yamlConfirm struct {
	Type             string `json:"type"`
	YAML             string `json:"yaml"`
	Indexes          []int  `json:"indexes"`
	DefaultNamespace string `json:"default_namespace"`
}

func confirmPayload(body applyBody) yamlConfirm {
	indexes := append([]int(nil), body.Indexes...)
	if indexes == nil {
		indexes = []int{}
	}
	sort.Ints(indexes)
	return yamlConfirm{Type: "yaml_apply", YAML: body.YAML, Indexes: indexes, DefaultNamespace: body.DefaultNamespace}
}

func prepareApplyDocs(body applyBody) ([]*unstructured.Unstructured, []int, error) {
	docs, err := k8s.ParseYAMLDocuments(body.YAML)
	if err != nil {
		return nil, nil, err
	}
	return k8s.SelectDocuments(docs, body.Indexes)
}

func kindToResource(kind string) string {
	switch kind {
	case "Deployment":
		return "deployments"
	case "StatefulSet":
		return "statefulsets"
	case "DaemonSet":
		return "daemonsets"
	case "Service":
		return "services"
	case "ConfigMap":
		return "configmaps"
	case "Secret":
		return "secrets"
	case "Namespace":
		return "namespaces"
	case "Pod":
		return "pods"
	case "Ingress":
		return "ingresses"
	default:
		return strings.ToLower(kind) + "s"
	}
}
