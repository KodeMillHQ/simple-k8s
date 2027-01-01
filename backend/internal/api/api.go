package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/google/uuid"
	"k8s.io/client-go/kubernetes"

	"github.com/kodemillhq/simple-k8s/internal/audit"
	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/ephemeral"
	"github.com/kodemillhq/simple-k8s/internal/gitops"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
	"github.com/kodemillhq/simple-k8s/internal/policy"
)

// auditSink is what the handlers need from the audit store; tests substitute a fake.
type auditSink interface {
	Log(ctx context.Context, e audit.Entry)
	List(ctx context.Context, limit int) ([]models.AuditLog, error)
}

type Server struct {
	st         *kstore.Store
	audits     auditSink
	auth       *auth.Service
	k8s        *k8s.Manager
	policy     *policy.Engine
	oidc       *auth.OIDC
	gitops     *gitops.Engine
	corsOrigin string
	home       string
	forwards   *forwardHub
	confirms   *ephemeral.Map[pendingConfirmation]
	// clientset opens a cluster connection as an identity; tests substitute a fake.
	clientset func(ctx context.Context, contextName string, imp k8s.Impersonation) (kubernetes.Interface, error)
	changes   sync.Mutex // serializes decisions on change requests
}

// pendingConfirmation is a single-use token bound to a user and cluster.
type pendingConfirmation struct {
	UserID    uuid.UUID
	ClusterID uuid.UUID
	Payload   json.RawMessage
}

func NewServer(st *kstore.Store, audits *audit.Logger, authSvc *auth.Service, km *k8s.Manager, policy *policy.Engine, oidc *auth.OIDC, ge *gitops.Engine, corsOrigin string) *Server {
	return &Server{
		st: st, audits: audits, auth: authSvc, k8s: km, policy: policy, oidc: oidc, gitops: ge, corsOrigin: corsOrigin,
		forwards:  &forwardHub{items: map[string]*forwardSession{}},
		confirms:  ephemeral.New[pendingConfirmation](),
		clientset: km.ResolveClientset,
	}
}

type forwardSession struct {
	userID    uuid.UUID
	clusterID uuid.UUID
	stop      chan struct{}
	localPort int
	expires   time.Time
}

type forwardHub struct {
	mu    sync.Mutex
	items map[string]*forwardSession
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.RealIP, middleware.Logger, middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{s.corsOrigin, "http://localhost:5173"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: true,
	}))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]string{"status": "ok"})
	})

	r.Post("/api/v1/auth/login", s.login)
	r.Post("/api/v1/auth/bootstrap", s.bootstrap)
	r.Get("/api/v1/auth/oidc/config", s.oidcConfig)
	r.Get("/api/v1/auth/oidc/login", s.oidcLogin)
	r.Get("/api/v1/auth/oidc/callback", s.oidcCallback)
	r.Post("/api/v1/webhooks/{repoName}", s.receiveWebhook) // authenticated by HMAC, not JWT

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(auth.Middleware(s.auth))

		r.Get("/me", s.me)
		r.Get("/about", s.about)

		r.With(auth.RequirePermission(s.auth, "clusters:read")).Get("/clusters", s.listClusters)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Post("/clusters", s.createCluster)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Post("/clusters/connect/inspect", s.inspectKubeconfig)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Post("/clusters/connect", s.connectCluster)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Put("/clusters/{clusterID}/credentials", s.updateClusterCredentials)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Put("/clusters/{clusterID}", s.renameCluster)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Delete("/clusters/{clusterID}", s.deleteCluster)
		r.With(auth.RequirePermission(s.auth, "clusters:read")).Get("/clusters/{clusterID}/health", s.clusterHealth)

		r.With(auth.RequirePermission(s.auth, "clusters:read")).Get("/settings/cluster-access", s.getClusterAccessSettings)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Put("/settings/kubeconfig-path", s.updateKubeconfigPath)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Post("/settings/kubeconfig/reload", s.reloadKubeconfig)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Post("/settings/contexts/register", s.registerContextAsCluster)
		r.With(auth.RequirePermission(s.auth, "clusters:read")).Post("/settings/contexts/test", s.testContext)

		r.With(auth.RequirePermission(s.auth, "workloads:read")).Get("/clusters/{clusterID}/namespaces", s.listNamespaces)
		r.With(auth.RequirePermission(s.auth, "workloads:read")).Get("/clusters/{clusterID}/workloads/{kind}/{namespace}/{name}", s.getWorkload)
		r.With(auth.RequirePermission(s.auth, "workloads:read")).Get("/clusters/{clusterID}/workloads", s.listWorkloads)
		r.With(auth.RequirePermission(s.auth, "workloads:read")).Get("/clusters/{clusterID}/attention", s.listAttention)
		// revisions show whole pod templates, so they need the same permission as manifests
		r.With(auth.RequirePermission(s.auth, "workloads:write")).Get("/clusters/{clusterID}/workloads/{kind}/{namespace}/{name}/revisions", s.listRevisions)
		r.With(auth.RequirePermission(s.auth, "workloads:read")).Get("/clusters/{clusterID}/pods", s.listPods)
		r.With(auth.RequirePermission(s.auth, "workloads:read")).Get("/clusters/{clusterID}/pods/{namespace}/{name}/logs", s.podLogs)
		r.With(auth.RequirePermission(s.auth, "exec:pod")).Post("/clusters/{clusterID}/pods/{namespace}/{name}/exec", s.execPod)
		r.With(auth.RequirePermission(s.auth, "workloads:write")).Post("/clusters/{clusterID}/pods/{namespace}/{name}/portforward", s.startPortForward)
		r.With(auth.RequirePermission(s.auth, "workloads:write")).Delete("/clusters/{clusterID}/portforward/{sessionID}", s.stopPortForward)
		r.With(auth.RequirePermission(s.auth, "workloads:read")).Get("/clusters/{clusterID}/pods/{namespace}/{name}", s.getPod)
		r.With(auth.RequirePermission(s.auth, "workloads:read")).Get("/clusters/{clusterID}/scope", s.clusterScope)
		r.With(auth.RequirePermission(s.auth, "nodes:read")).Get("/clusters/{clusterID}/nodes", s.listNodes)
		r.With(auth.RequirePermission(s.auth, "nodes:read")).Get("/clusters/{clusterID}/nodes/{name}", s.getNode)

		r.Post("/clusters/{clusterID}/actions/evaluate", s.evaluateAction)
		r.Post("/clusters/{clusterID}/actions/execute", s.executeAction)
		r.Post("/clusters/{clusterID}/actions/confirm", s.confirmAction)

		r.With(auth.RequirePermission(s.auth, "workloads:write")).Post("/clusters/{clusterID}/apply/preview", s.previewYAML)
		r.With(auth.RequirePermission(s.auth, "workloads:write")).Post("/clusters/{clusterID}/apply", s.applyYAML)
		r.With(auth.RequirePermission(s.auth, "workloads:write")).Get("/clusters/{clusterID}/manifest", s.getObjectYAML)
		r.With(auth.RequirePermission(s.auth, "workloads:write")).Get("/clusters/{clusterID}/api-resources", s.apiResources)
		r.With(auth.RequirePermission(s.auth, "workloads:write")).Get("/clusters/{clusterID}/resources", s.listResources)

		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Get("/clusters/{clusterID}/bindings", s.listClusterBindings)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Post("/clusters/{clusterID}/bindings", s.createClusterBinding)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Put("/bindings/{bindingID}", s.updateBinding)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Delete("/bindings/{bindingID}", s.deleteBinding)
		r.With(auth.RequirePermission(s.auth, "clusters:manage")).Get("/admin/dashboard-roles", s.listDashboardRoles)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Get("/admin/roles", s.listDashboardRoles)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Post("/admin/roles", s.createRole)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Put("/admin/roles/{roleID}", s.updateRole)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Delete("/admin/roles/{roleID}", s.deleteRole)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Get("/admin/permissions", s.listPermissionCatalog)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Get("/admin/tokens", s.listTokens)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Post("/admin/tokens", s.createToken)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Delete("/admin/tokens/{tokenID}", s.deleteToken)

		// Change requests: anyone who may edit can ask. The handlers limit who sees what,
		// and check changes:approve themselves so that a refused decision is audited.
		r.With(auth.RequirePermission(s.auth, "workloads:write")).Post("/clusters/{clusterID}/changes", s.createChange)
		r.Get("/changes", s.listChanges)
		r.Get("/changes/{changeID}", s.getChange)
		r.Post("/changes/{changeID}/cancel", s.cancelChange)
		r.With(auth.RequirePermission(s.auth, "changes:approve")).Get("/changes/{changeID}/preview", s.previewChange)
		r.Post("/changes/{changeID}/approve", s.approveChange)
		r.Post("/changes/{changeID}/reject", s.rejectChange)

		r.With(auth.RequirePermission(s.auth, "audit:read")).Get("/audit", s.listAudit)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Get("/admin/users", s.listUsers)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Post("/admin/users", s.createUser)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Put("/admin/users/{userID}", s.updateUser)
		r.With(auth.RequirePermission(s.auth, "users:manage")).Delete("/admin/users/{userID}", s.deleteUser)

		r.With(auth.RequirePermission(s.auth, "policies:manage")).Get("/admin/safety-policies", s.listSafetyPolicies)
		r.With(auth.RequirePermission(s.auth, "policies:manage")).Get("/admin/advice-rules", s.listAdviceRules)
		r.With(auth.RequirePermission(s.auth, "policies:manage")).Get("/admin/safety-policies/{policyID}", s.getSafetyPolicy)
		r.With(auth.RequirePermission(s.auth, "policies:manage")).Post("/admin/safety-policies", s.createSafetyPolicy)
		r.With(auth.RequirePermission(s.auth, "policies:manage")).Put("/admin/safety-policies/{policyID}", s.updateSafetyPolicy)
		r.With(auth.RequirePermission(s.auth, "policies:manage")).Delete("/admin/safety-policies/{policyID}", s.deleteSafetyPolicy)

		// GitOps. App routes check (possibly app-scoped) permissions inside the handlers.
		r.With(auth.RequirePermission(s.auth, "repos:read")).Get("/repos", s.listRepos)
		r.With(auth.RequirePermission(s.auth, "repos:manage")).Post("/repos", s.createRepo)
		r.With(auth.RequirePermission(s.auth, "repos:manage")).Put("/repos/{repoID}", s.updateRepo)
		r.With(auth.RequirePermission(s.auth, "repos:manage")).Delete("/repos/{repoID}", s.deleteRepo)
		r.With(auth.RequirePermission(s.auth, "repos:manage")).Post("/repos/{repoID}/test", s.testRepoHandler)

		r.With(auth.RequirePermission(s.auth, "repos:read")).Get("/credentials", s.listCredentials)
		r.With(auth.RequirePermission(s.auth, "repos:manage")).Post("/credentials", s.createCredential)
		r.With(auth.RequirePermission(s.auth, "repos:manage")).Put("/credentials/{credID}", s.updateCredential)
		r.With(auth.RequirePermission(s.auth, "repos:manage")).Delete("/credentials/{credID}", s.deleteCredential)

		r.Get("/apps", s.listApps)
		r.With(auth.RequirePermission(s.auth, "apps:manage")).Post("/apps", s.createApp)
		r.Get("/apps/{appName}", s.getApp)
		r.Put("/apps/{appName}", s.updateApp)
		r.Delete("/apps/{appName}", s.deleteApp)
		r.Post("/apps/{appName}/sync", s.syncApp)
		r.Post("/apps/{appName}/rollback", s.rollbackApp)
		r.Post("/apps/{appName}/refresh", s.refreshApp)
		r.Get("/apps/{appName}/diff", s.appDiff)
		r.Get("/apps/{appName}/tree", s.appTree)
		r.Get("/apps/{appName}/resource", s.appResource)
		r.Get("/apps/{appName}/pods", s.appPods)
		r.Get("/apps/{appName}/events", s.appEvents)
		r.Get("/apps/{appName}/events/stream", s.appEventStream)
		r.Get("/apps/{appName}/logs", s.appLogs)

		r.Get("/kubecontexts", s.listKubeContexts)
	})

	return r
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	token, u, err := s.auth.Login(r.Context(), body.Email, body.Password)
	if err != nil {
		http.Error(w, `{"error":"invalid credentials"}`, http.StatusUnauthorized)
		return
	}
	writeJSON(w, map[string]any{"token": token, "user": u})
}

func (s *Server) bootstrap(w http.ResponseWriter, r *http.Request) {
	if s.auth.UserCount() > 0 {
		http.Error(w, `{"error":"already bootstrapped"}`, http.StatusConflict)
		return
	}
	var body struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	u, err := s.auth.Register(r.Context(), body.Email, body.DisplayName, body.Password, []string{"platform-admin"})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	token, _, err := s.auth.Login(r.Context(), body.Email, body.Password)
	if err != nil {
		http.Error(w, `{"error":"login failed"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"token": token, "user": u})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	writeJSON(w, u)
}

func (s *Server) impersonate(ctx context.Context, u *models.User, clusterID uuid.UUID) (string, []string, error) {
	return s.policy.K8sIdentity(ctx, u, clusterID)
}

func (s *Server) clusterHealth(w http.ResponseWriter, r *http.Request) {
	cid, err := uuid.Parse(chi.URLParam(r, "clusterID"))
	if err != nil {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	cluster, err := s.clusterByID(r.Context(), cid)
	if err != nil {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	user, groups, _ := s.impersonate(r.Context(), u, cid)
	h, err := s.k8s.Health(r.Context(), cluster.ContextName, k8s.Impersonation{Username: user, Groups: groups})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return
	}
	writeJSON(w, h)
}

func (s *Server) listKubeContexts(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.k8s.ListContexts())
}

func (s *Server) listNamespaces(w http.ResponseWriter, r *http.Request) {
	// implemented in workloads.go
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		cs, err := s.k8s.ResolveClientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		list, err := cs.CoreV1().Namespaces().List(ctx, metav1ListOpts())
		if err != nil {
			return err
		}
		names := make([]string, 0, len(list.Items))
		for _, ns := range list.Items {
			names = append(names, ns.Name)
		}
		writeJSON(w, names)
		return nil
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if rv := reflect.ValueOf(v); rv.IsValid() && rv.Kind() == reflect.Slice && rv.IsNil() {
		_, _ = w.Write([]byte("[]\n"))
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func marshalErr(err error) string {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	return string(b)
}
