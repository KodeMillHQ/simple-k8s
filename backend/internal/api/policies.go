package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kodemillhq/simple-k8s/internal/advice"
	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

type safetyPolicyDTO struct {
	ID                 uuid.UUID           `json:"id"`
	Name               string              `json:"name"`
	Description        string              `json:"description"`
	Rules              []models.SafetyRule `json:"rules"`
	AppliesToRoles     []uuid.UUID         `json:"applies_to_roles"`
	AppliesToRoleNames []string            `json:"applies_to_role_names"`
	IsActive           bool                `json:"is_active"`
	Advice             map[string]string   `json:"advice"`
}

func (s *Server) policyToDTO(it kstore.Item[models.PolicySpec]) safetyPolicyDTO {
	d := safetyPolicyDTO{ID: it.ID(), Name: it.Name, Description: it.Spec.Description, Rules: it.Spec.Rules,
		AppliesToRoleNames: nz(it.Spec.AppliesToRoles), AppliesToRoles: []uuid.UUID{}, IsActive: it.Spec.IsActive, Advice: it.Spec.Advice}
	if d.Advice == nil {
		d.Advice = map[string]string{}
	}
	if d.Rules == nil {
		d.Rules = []models.SafetyRule{}
	}
	for _, rn := range it.Spec.AppliesToRoles {
		if r, ok := s.st.Roles.Get(rn); ok {
			d.AppliesToRoles = append(d.AppliesToRoles, r.ID())
		}
	}
	return d
}

func (s *Server) roleNamesFromIDs(ids []uuid.UUID) []string {
	out := []string{}
	for _, id := range ids {
		if r, ok := s.st.Roles.ByUID(id.String()); ok {
			out = append(out, r.Name)
		}
	}
	return out
}

func (s *Server) listSafetyPolicies(w http.ResponseWriter, r *http.Request) {
	out := []safetyPolicyDTO{}
	for _, it := range s.st.Policies.List() {
		out = append(out, s.policyToDTO(it))
	}
	writeJSON(w, out)
}

func (s *Server) listAdviceRules(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, advice.Rules)
}

func (s *Server) getSafetyPolicy(w http.ResponseWriter, r *http.Request) {
	it, ok := s.st.Policies.ByUID(chi.URLParam(r, "policyID"))
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	writeJSON(w, s.policyToDTO(it))
}

func (s *Server) createSafetyPolicy(w http.ResponseWriter, r *http.Request) {
	var body policyBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if err := validatePolicyBody(body); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	name := kstore.Slug(body.Name)
	if name == "" {
		http.Error(w, `{"error":"invalid name"}`, http.StatusBadRequest)
		return
	}
	it, err := s.st.Policies.Create(r.Context(), name, models.PolicySpec{Description: body.Description, Rules: body.Rules,
		AppliesToRoles: s.roleNamesFromIDs(body.AppliesToRoles), IsActive: body.IsActive, Advice: body.Advice})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "create", "policy/"+name, "", true, "", false)
	writeJSON(w, s.policyToDTO(it))
}

func (s *Server) updateSafetyPolicy(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.st.Policies.ByUID(chi.URLParam(r, "policyID"))
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	var body policyBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if err := validatePolicyBody(body); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	if body.Advice == nil { // a client that does not know about advice must not erase it
		body.Advice = cur.Spec.Advice
	}
	it, err := s.st.Policies.Update(r.Context(), cur.Name, models.PolicySpec{Description: body.Description, Rules: body.Rules,
		AppliesToRoles: s.roleNamesFromIDs(body.AppliesToRoles), IsActive: body.IsActive, Advice: body.Advice})
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "update", "policy/"+cur.Name, "", true, "", false)
	writeJSON(w, s.policyToDTO(it))
}

func (s *Server) deleteSafetyPolicy(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.st.Policies.ByUID(chi.URLParam(r, "policyID"))
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.st.Policies.Delete(r.Context(), cur.Name); err != nil {
		http.Error(w, marshalErr(err), http.StatusBadRequest)
		return
	}
	u, _ := auth.UserFromContext(r.Context())
	s.audit(r.Context(), u, nil, "delete", "policy/"+cur.Name, "", true, "", false)
	w.WriteHeader(http.StatusNoContent)
}

type policyBody struct {
	Name           string              `json:"name"`
	Description    string              `json:"description"`
	Rules          []models.SafetyRule `json:"rules"`
	AppliesToRoles []uuid.UUID         `json:"applies_to_roles"`
	IsActive       bool                `json:"is_active"`
	Advice         map[string]string   `json:"advice"`
}

func validatePolicyBody(b policyBody) error {
	if strings.TrimSpace(b.Name) == "" {
		return fmt.Errorf("name required")
	}
	for i, rule := range b.Rules {
		switch rule.Effect {
		case "deny", "require_confirm", "allow":
		default:
			return fmt.Errorf("rule %d: invalid effect %q", i, rule.Effect)
		}
		if rule.Scope != "" && rule.Scope != "cluster" && rule.Scope != "namespaced" && rule.Scope != "any" {
			return fmt.Errorf("rule %d: invalid scope", i)
		}
		if len(rule.Verbs) == 0 || len(rule.Resources) == 0 {
			return fmt.Errorf("rule %d: verbs and resources required", i)
		}
	}
	for rule, level := range b.Advice {
		if !advice.ValidRule(rule) || !advice.ValidLevel(level) {
			return fmt.Errorf("invalid manifest check %q: %q", rule, level)
		}
	}
	return nil
}
