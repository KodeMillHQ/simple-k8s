package policy

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/kodemillhq/simple-k8s/internal/advice"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

type Decision struct {
	Allowed         bool   `json:"allowed"`
	RequireConfirm  bool   `json:"require_confirm"`
	Reason          string `json:"reason,omitempty"`
	ConfirmationMsg string `json:"confirmation_msg,omitempty"`
}

type Request struct {
	Verb          string
	Resource      string
	Namespace     string
	ClusterScoped bool
}

type Engine struct {
	st *kstore.Store
}

func NewEngine(st *kstore.Store) *Engine {
	return &Engine{st: st}
}

func (e *Engine) Evaluate(ctx context.Context, user *models.User, clusterID uuid.UUID, req Request) (Decision, error) {
	binding, _, err := e.resolveBinding(ctx, user, clusterID)
	if err != nil {
		return Decision{Allowed: false, Reason: "no cluster role mapping for your dashboard role"}, err
	}
	if binding.DenyClusterScoped && req.ClusterScoped {
		return Decision{Allowed: false, Reason: "your role cannot perform cluster-scoped operations"}, nil
	}
	if len(binding.AllowedNamespaces) > 0 && req.Namespace != "" {
		if !contains(binding.AllowedNamespaces, req.Namespace) {
			return Decision{Allowed: false, Reason: fmt.Sprintf("namespace %q is not in your allow list", req.Namespace)}, nil
		}
	}
	rules, err := e.rulesForUser(ctx, user)
	if err != nil {
		return Decision{}, err
	}
	dec := Decision{Allowed: true}
	for _, rule := range rules {
		if !matchRule(rule, req) {
			continue
		}
		switch rule.Effect {
		case "deny":
			return Decision{
				Allowed: false,
				Reason:  fmt.Sprintf("blocked by policy: %s on %s", req.Verb, req.Resource),
			}, nil
		case "require_confirm":
			dec.RequireConfirm = true
			dec.ConfirmationMsg = fmt.Sprintf("Confirm %s %s%s", req.Verb, req.Resource, nsSuffix(req.Namespace))
		}
	}
	return dec, nil
}

// resolveBinding returns the cluster impersonation mapping for the user's
// roles on this cluster (first by role name when several match).
func (e *Engine) resolveBinding(_ context.Context, user *models.User, clusterID uuid.UUID) (*models.ClusterRoleBinding, bool, error) {
	cl, ok := e.st.Clusters.ByUID(clusterID.String())
	if !ok {
		return &models.ClusterRoleBinding{}, false, nil
	}
	var best *kstore.Item[models.BindingSpec]
	for _, b := range e.st.Bindings.List() {
		if b.Spec.Cluster != cl.Name || !contains(user.Roles, b.Spec.Role) {
			continue
		}
		b := b
		if best == nil || b.Spec.Role < best.Spec.Role {
			best = &b
		}
	}
	if best == nil {
		return &models.ClusterRoleBinding{}, false, nil
	}
	out := &models.ClusterRoleBinding{
		ClusterID: clusterID, DashboardRoleName: best.Spec.Role,
		K8sUsername: best.Spec.K8sUsername, K8sGroups: best.Spec.K8sGroups,
		AllowedNamespaces: best.Spec.AllowedNamespaces, DenyClusterScoped: best.Spec.DenyClusterScoped,
	}
	if r, ok := e.st.Roles.Get(best.Spec.Role); ok {
		out.DashboardRoleID = r.ID()
	}
	return out, true, nil
}

func (e *Engine) AllowedNamespaces(ctx context.Context, user *models.User, clusterID uuid.UUID) []string {
	b, configured, err := e.resolveBinding(ctx, user, clusterID)
	if err != nil || !configured || b == nil {
		return nil
	}
	return append([]string(nil), b.AllowedNamespaces...)
}

func (e *Engine) K8sIdentity(ctx context.Context, user *models.User, clusterID uuid.UUID) (username string, groups []string, err error) {
	b, configured, err := e.resolveBinding(ctx, user, clusterID)
	if err != nil {
		return "", nil, err
	}
	// No binding: use kubeconfig credentials on the API server (Settings path / env).
	if !configured {
		return "", nil, nil
	}
	if b.K8sUsername == "" && len(b.K8sGroups) == 0 {
		return "", nil, nil
	}
	return b.K8sUsername, append([]string(nil), b.K8sGroups...), nil
}

// AdviceLevels merges the manifest-check levels of every active policy that
// applies to the user. The strictest wins; checks nobody mentions are left out.
func (e *Engine) AdviceLevels(user *models.User) map[string]string {
	strictness := map[string]int{advice.Off: 1, advice.Warn: 2, advice.Block: 3}
	out := map[string]string{}
	for _, p := range e.policiesFor(user) {
		for rule, level := range p.Advice {
			if strictness[level] > strictness[out[rule]] {
				out[rule] = level
			}
		}
	}
	return out
}

func (e *Engine) policiesFor(user *models.User) []models.PolicySpec {
	var out []models.PolicySpec
	for _, p := range e.st.Policies.List() {
		if p.Spec.IsActive && (len(p.Spec.AppliesToRoles) == 0 || overlap(p.Spec.AppliesToRoles, user.Roles)) {
			out = append(out, p.Spec)
		}
	}
	return out
}

func (e *Engine) rulesForUser(_ context.Context, user *models.User) ([]models.SafetyRule, error) {
	var all []models.SafetyRule
	for _, p := range e.policiesFor(user) {
		all = append(all, p.Rules...)
	}
	return all, nil
}

func overlap(a, b []string) bool {
	for _, x := range a {
		if contains(b, x) {
			return true
		}
	}
	return false
}

func matchRule(rule models.SafetyRule, req Request) bool {
	if !verbMatch(rule.Verbs, req.Verb) {
		return false
	}
	if !resourceMatch(rule.Resources, req.Resource) {
		return false
	}
	switch rule.Scope {
	case "cluster":
		return req.ClusterScoped
	case "namespaced":
		return !req.ClusterScoped
	case "any", "":
		return true
	default:
		return true
	}
}

func verbMatch(allowed []string, verb string) bool {
	for _, v := range allowed {
		if v == "*" || strings.EqualFold(v, verb) {
			return true
		}
	}
	return false
}

func resourceMatch(allowed []string, resource string) bool {
	resource = strings.ToLower(resource)
	for _, r := range allowed {
		if r == "*" || strings.EqualFold(r, resource) {
			return true
		}
	}
	return false
}

func contains(ss []string, v string) bool {
	for _, s := range ss {
		if s == v {
			return true
		}
	}
	return false
}

func nsSuffix(ns string) string {
	if ns == "" {
		return " (cluster-scoped)"
	}
	return " in namespace " + ns
}
