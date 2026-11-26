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

func (s *Server) previewYAML(w http.ResponseWriter, r *http.Request) {
	var body applyBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		docs, docIndexes, err := prepareApplyDocs(body)
		if err != nil {
			http.Error(w, marshalErr(err), http.StatusBadRequest)
			return errHandled
		}
		dc, mapper, err := s.k8s.DynamicClient(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		k8s.ApplyDefaultNamespace(mapper, docs, body.DefaultNamespace)
		u, _ := auth.UserFromContext(r.Context())
		cid, _ := uuid.Parse(chi.URLParam(r, "clusterID"))
		previews := k8s.PreviewApply(ctx, dc, mapper, docs)
		for i := range previews {
			previews[i].Index = docIndexes[i]
		}
		type enriched struct {
			k8s.ApplyDocument
			Policy policy.Decision `json:"policy"`
		}
		out := make([]enriched, 0, len(previews))
		for _, p := range previews {
			verb := "create"
			if p.Operation == "update" {
				verb = "update"
			}
			res := policy.Request{
				Verb:          verb,
				Resource:      kindToResource(p.Kind),
				Namespace:     p.Namespace,
				ClusterScoped: p.Namespace == "",
			}
			dec, _ := s.policy.Evaluate(ctx, u, cid, res)
			out = append(out, enriched{ApplyDocument: p, Policy: dec})
		}
		writeJSON(w, map[string]any{"documents": out})
		return nil
	})
}

func (s *Server) applyYAML(w http.ResponseWriter, r *http.Request) {
	var body applyBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		docs, docIndexes, err := prepareApplyDocs(body)
		if err != nil {
			http.Error(w, marshalErr(err), http.StatusBadRequest)
			return errHandled
		}
		dc, mapper, err := s.k8s.DynamicClient(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		k8s.ApplyDefaultNamespace(mapper, docs, body.DefaultNamespace)
		u, _ := auth.UserFromContext(r.Context())
		cid, _ := uuid.Parse(chi.URLParam(r, "clusterID"))
		previews := k8s.PreviewApply(ctx, dc, mapper, docs)
		for i := range previews {
			previews[i].Index = docIndexes[i]
		}
		for _, p := range previews {
			if p.DryRunOK {
				continue
			}
			msg := p.Error
			if msg == "" {
				msg = "dry-run failed"
			}
			http.Error(w, marshalErr(fmt.Errorf("%s/%s: %s", p.Kind, p.Name, msg)), http.StatusConflict)
			return errHandled
		}
		needConfirm := false
		for _, p := range previews {
			verb := "create"
			if p.Operation == "update" {
				verb = "update"
			}
			res := policy.Request{
				Verb:          verb,
				Resource:      kindToResource(p.Kind),
				Namespace:     p.Namespace,
				ClusterScoped: p.Namespace == "",
			}
			dec, _ := s.policy.Evaluate(ctx, u, cid, res)
			if !dec.Allowed {
				s.audit(ctx, u, &cid, verb, res.Resource, res.Namespace, false, dec.Reason, false)
				http.Error(w, marshalErr(fmt.Errorf("%s", dec.Reason)), http.StatusForbidden)
				return errHandled
			}
			if dec.RequireConfirm {
				needConfirm = true
			}
		}
		if needConfirm && body.ConfirmationToken == "" {
			token, err := s.storeYAMLConfirmation(ctx, u.ID, cid, body)
			if err != nil {
				http.Error(w, `{"error":"confirmation"}`, http.StatusInternalServerError)
				return errHandled
			}
			writeJSON(w, map[string]any{
				"require_confirm":    true,
				"confirmation_token": token,
				"expires_in_seconds": 300,
				"confirmation_msg":   "Policy requires confirmation before applying this manifest",
			})
			return nil
		}
		if needConfirm {
			if err := s.consumeYAMLConfirmation(ctx, u.ID, cid, body.ConfirmationToken, body); err != nil {
				http.Error(w, marshalErr(err), http.StatusBadRequest)
				return errHandled
			}
		}
		results := k8s.ApplyDocuments(ctx, dc, mapper, docs)
		for i := range results {
			results[i].Index = docIndexes[i]
		}
		for _, res := range results {
			allowed := res.Error == ""
			s.audit(ctx, u, &cid, res.Operation, kindToResource(res.Kind), res.Namespace, allowed, res.Error, false)
		}
		writeJSON(w, map[string]any{"documents": results})
		return nil
	})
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
	s.confirms.Delete(token)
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
