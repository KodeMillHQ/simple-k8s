package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

// A change request lets someone ask another person to make a change they may not
// make themselves. The approver, not the requester, is who acts: the change runs
// with the approver's permissions, safety policy and Kubernetes identity, so
// approving can never give anyone more access than the approver already has.

const (
	changePending   = "Pending"
	changeRunning   = "Running"
	changeApplied   = "Applied"
	changeFailed    = "Failed"
	changeRejected  = "Rejected"
	changeCancelled = "Cancelled"
	changeExpired   = "Expired" // computed, never stored

	changeTypeAction = "action"
	changeTypeApply  = "apply"

	changeLifetime     = 7 * 24 * time.Hour
	changeRetention    = 30 * 24 * time.Hour
	changeRunTimeout   = 2 * time.Minute
	maxPendingPerUser  = 20
	maxChangeBodyBytes = 256 << 10
	maxReasonLength    = 1000
)

type changeItem = kstore.Item[models.ChangeRequestSpec]

type changeDTO struct {
	ID        uuid.UUID                  `json:"id"`
	Requester string                     `json:"requester"`
	Cluster   string                     `json:"cluster"`
	ClusterID string                     `json:"cluster_id"`
	Type      string                     `json:"type"`
	Title     string                     `json:"title"`
	Reason    string                     `json:"reason"`
	YAML      string                     `json:"yaml,omitempty"`
	CreatedAt time.Time                  `json:"created_at"`
	Status    models.ChangeRequestStatus `json:"status"`
	// Digest identifies the exact content; approving must send it back.
	Digest     string `json:"digest"`
	Mine       bool   `json:"mine"`
	CanApprove bool   `json:"can_approve"`
}

func changeDigest(spec models.ChangeRequestSpec) string {
	raw, _ := json.Marshal(spec)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func changeStatus(it changeItem, now time.Time) models.ChangeRequestStatus {
	st := models.ChangeRequestStatus{State: changePending}
	if len(it.Status) > 0 {
		_ = json.Unmarshal(it.Status, &st)
	}
	if st.State == "" {
		st.State = changePending
	}
	decided, _ := time.Parse(time.RFC3339, st.DecidedAt)
	switch {
	case st.State == changePending && now.Sub(it.CreatedAt) > changeLifetime:
		st.State = changeExpired
	case st.State == changeRunning && now.Sub(decided) > changeRunTimeout+time.Minute:
		st.State = changeFailed
		st.Result = "The server stopped before the result was recorded. Check the cluster before asking again."
	}
	return st
}

func (s *Server) changeToDTO(it changeItem, u *models.User) changeDTO {
	d := changeDTO{ID: it.ID(), Requester: it.Spec.RequesterEmail, Cluster: it.Spec.Cluster, Type: it.Spec.Type,
		Title: changeTitle(it.Spec), Reason: it.Spec.Reason, CreatedAt: it.CreatedAt, Status: changeStatus(it, time.Now()),
		Digest: changeDigest(it.Spec), Mine: isRequester(it, u)}
	if cl, ok := s.st.Clusters.Get(it.Spec.Cluster); ok {
		d.Cluster, d.ClusterID = cl.Spec.Name, cl.UID
	}
	if it.Spec.Apply != nil {
		d.YAML = it.Spec.Apply.YAML
	}
	d.CanApprove = d.Status.State == changePending && s.mayDecide(it, u) == nil
	return d
}

func isRequester(it changeItem, u *models.User) bool {
	return it.Spec.RequesterID == u.ID.String() || strings.EqualFold(it.Spec.RequesterEmail, u.Email)
}

// mayDecide: a second person with the permission. API tokens are refused because
// a token's owner could otherwise approve their own request with it.
func (s *Server) mayDecide(it changeItem, u *models.User) error {
	switch {
	case u.IsToken:
		return errors.New("a person has to decide, not an API token")
	case !s.auth.HasPermission(u, "changes:approve"):
		return errors.New(noPermission)
	case isRequester(it, u):
		return errors.New("you cannot decide on your own request")
	}
	return nil
}

func (s *Server) maySee(it changeItem, u *models.User) bool {
	return isRequester(it, u) || s.auth.HasPermission(u, "changes:approve")
}

func changeTitle(spec models.ChangeRequestSpec) string {
	if spec.Type == changeTypeAction {
		var a storedAction
		if err := json.Unmarshal(spec.Action, &a); err != nil {
			return "Unreadable request"
		}
		return actionTitle(a)
	}
	if spec.Apply == nil {
		return "Unreadable request"
	}
	docs, _, err := prepareApplyDocs(applyBodyOf(spec))
	if err != nil {
		return "Unreadable request"
	}
	names := make([]string, 0, len(docs))
	for _, d := range docs {
		names = append(names, d.GetKind()+" "+d.GetName())
	}
	if len(names) > 3 {
		names = append(names[:3], fmt.Sprintf("%d more", len(docs)-3))
	}
	return "Apply " + strings.Join(names, ", ")
}

func actionTitle(a storedAction) string {
	kind := strings.TrimSuffix(a.Resource, "s")
	target := kind + " " + a.Name
	if a.Namespace != "" {
		target += " in " + a.Namespace
	}
	switch {
	case a.Verb == "delete":
		return "Delete " + target
	case a.Restart:
		return "Restart " + target
	case a.Replicas != nil:
		return fmt.Sprintf("Scale %s to %d", target, *a.Replicas)
	case a.Revision != nil:
		return fmt.Sprintf("Roll back %s to revision %d", target, *a.Revision)
	case a.Unschedulable != nil && *a.Unschedulable:
		return "Cordon " + target
	default:
		return "Uncordon " + target
	}
}

func applyBodyOf(spec models.ChangeRequestSpec) applyBody {
	return applyBody{YAML: spec.Apply.YAML, Indexes: spec.Apply.Indexes, DefaultNamespace: spec.Apply.DefaultNamespace}
}

type createChangeBody struct {
	Reason string              `json:"reason"`
	Action *storedAction       `json:"action"`
	Apply  *models.ChangeApply `json:"apply"`
}

// toSpec validates what is asked for. Whether it is allowed is decided later, for the approver.
func (b createChangeBody) toSpec() (models.ChangeRequestSpec, error) {
	spec := models.ChangeRequestSpec{Reason: strings.TrimSpace(b.Reason)}
	if spec.Reason == "" || len(spec.Reason) > maxReasonLength {
		return spec, fmt.Errorf("give a reason of 1 to %d characters", maxReasonLength)
	}
	switch {
	case b.Action != nil && b.Apply == nil:
		b.Action.DryRun = false
		if err := b.Action.validate(); err != nil {
			return spec, err
		}
		raw, err := json.Marshal(b.Action)
		if err != nil {
			return spec, err
		}
		spec.Type, spec.Action = changeTypeAction, raw
	case b.Apply != nil && b.Action == nil:
		spec.Type, spec.Apply = changeTypeApply, b.Apply
		// Every document is checked, not only the selected ones: the whole text is stored.
		docs, _, err := prepareApplyDocs(applyBody{YAML: b.Apply.YAML})
		if err != nil {
			return spec, err
		}
		for _, d := range docs {
			if strings.EqualFold(d.GetKind(), "Secret") || strings.EqualFold(d.GetKind(), "List") || d.IsList() {
				return spec, fmt.Errorf("%s cannot be part of a request: secret values must not be stored in it", d.GetKind())
			}
		}
		if _, _, err := prepareApplyDocs(applyBodyOf(spec)); err != nil {
			return spec, err
		}
	default:
		return spec, errors.New("send either an action or a manifest")
	}
	return spec, nil
}

func (s *Server) createChange(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	cl, ok := s.st.Clusters.ByUID(chi.URLParam(r, "clusterID"))
	if !ok {
		jsonErr(w, http.StatusNotFound, "cluster not found")
		return
	}
	if u.IsToken {
		jsonErr(w, http.StatusForbidden, "a person has to ask, not an API token")
		return
	}
	var body createChangeBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxChangeBodyBytes)).Decode(&body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid or too large request")
		return
	}
	spec, err := body.toSpec()
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	spec.RequesterID, spec.RequesterEmail, spec.Cluster = u.ID.String(), u.Email, cl.Name

	s.changes.Lock()
	defer s.changes.Unlock()
	if s.tidyChanges(r.Context(), u) >= maxPendingPerUser {
		jsonErr(w, http.StatusTooManyRequests, fmt.Sprintf("you already have %d requests waiting", maxPendingPerUser))
		return
	}
	it, err := s.st.Changes.Create(r.Context(), "cr-"+randHex(8), spec)
	if err != nil {
		http.Error(w, marshalErr(err), http.StatusBadGateway)
		return
	}
	s.auditChange(r.Context(), u, it, "request", true, spec.Reason)
	writeJSON(w, s.changeToDTO(it, u))
}

// tidyChanges removes closed requests past their retention (the audit log keeps
// the history) and returns how many requests the user has waiting.
func (s *Server) tidyChanges(ctx context.Context, u *models.User) int {
	now, waiting := time.Now(), 0
	for _, it := range s.st.Changes.List() {
		state := changeStatus(it, now).State
		switch {
		case state == changePending:
			if isRequester(it, u) {
				waiting++
			}
		case state != changeRunning && now.Sub(it.CreatedAt) > changeRetention:
			if err := s.st.Changes.Delete(ctx, it.Name); err != nil {
				log.Printf("remove old change request %s: %v", it.Name, err)
			}
		}
	}
	return waiting
}

func (s *Server) auditChange(ctx context.Context, u *models.User, it changeItem, action string, allowed bool, reason string) {
	var cid *uuid.UUID
	if cl, ok := s.st.Clusters.Get(it.Spec.Cluster); ok {
		id := cl.ID()
		cid = &id
	}
	s.auditObject(ctx, u, cid, "change."+action, "changerequests", "", it.Name, allowed,
		fmt.Sprintf("%s (asked by %s): %s", changeTitle(it.Spec), it.Spec.RequesterEmail, reason), false)
}

func (s *Server) listChanges(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	out := []changeDTO{}
	for _, it := range s.st.Changes.List() {
		if s.maySee(it, u) {
			d := s.changeToDTO(it, u)
			d.YAML = "" // the list stays small; open one to read it
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := out[i].Status.State == changePending, out[j].Status.State == changePending; a != b {
			return a
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	writeJSON(w, out)
}

// changeFor loads a request the user may see; anything else is "not found".
func (s *Server) changeFor(w http.ResponseWriter, r *http.Request) (changeItem, *models.User, bool) {
	u, _ := auth.UserFromContext(r.Context())
	it, ok := s.st.Changes.ByUID(chi.URLParam(r, "changeID"))
	if !ok || !s.maySee(it, u) {
		jsonErr(w, http.StatusNotFound, "request not found")
		return it, u, false
	}
	return it, u, true
}

func (s *Server) getChange(w http.ResponseWriter, r *http.Request) {
	if it, u, ok := s.changeFor(w, r); ok {
		writeJSON(w, s.changeToDTO(it, u))
	}
}

// previewChange shows the approver what would happen now, checked as the approver.
func (s *Server) previewChange(w http.ResponseWriter, r *http.Request) {
	it, u, ok := s.changeFor(w, r)
	if !ok {
		return
	}
	cl, ok := s.st.Clusters.Get(it.Spec.Cluster)
	if !ok {
		jsonErr(w, http.StatusNotFound, "its cluster is no longer registered")
		return
	}
	ctx, cid := r.Context(), cl.ID()
	if it.Spec.Type == changeTypeApply {
		if it.Spec.Apply == nil {
			jsonErr(w, http.StatusUnprocessableEntity, "this request cannot be read")
			return
		}
		if !s.auth.HasPermission(u, "workloads:write") {
			jsonErr(w, http.StatusForbidden, noPermission)
			return
		}
		cluster, err := s.clusterByID(ctx, cid)
		if err != nil {
			jsonErr(w, http.StatusNotFound, "its cluster is no longer registered")
			return
		}
		plan, err := s.planApply(ctx, u, cluster, applyBodyOf(it.Spec))
		if err != nil {
			writeApplyError(w, err)
			return
		}
		writeJSON(w, map[string]any{"documents": plan.preview})
		return
	}
	a, err := changeAction(it.Spec)
	if err != nil {
		jsonErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	dec, err := s.policy.Evaluate(ctx, u, cid, a.policyRequest())
	if err != nil {
		dec.Allowed, dec.Reason = false, err.Error()
	} else if !s.canMutate(u, a) {
		dec.Allowed, dec.Reason = false, noPermission
	}
	out := map[string]any{"decision": dec, "impact": s.actionImpact(ctx, u, cid, a)}
	if a.Revision != nil && dec.Allowed {
		if diff, err := s.revisionDiff(ctx, u, cid, a); err == nil {
			out["diff"] = diff
		}
	}
	writeJSON(w, out)
}

func (s *Server) revisionDiff(ctx context.Context, u *models.User, cid uuid.UUID, a storedAction) (string, error) {
	cs, err := s.userClientset(ctx, u, cid)
	if err != nil {
		return "", err
	}
	t, err := getRolloutTarget(ctx, cs, a.Resource, a.Namespace, a.Name)
	if err != nil {
		return "", err
	}
	list, err := workloadRevisions(ctx, cs, a.Resource, t)
	if err != nil {
		return "", err
	}
	rev, err := findRevision(list, *a.Revision)
	return rev.Diff, err
}

// changeAction reads the stored action and validates it again: the object could
// have been edited in the cluster since it was created.
func changeAction(spec models.ChangeRequestSpec) (storedAction, error) {
	var a storedAction
	if err := json.Unmarshal(spec.Action, &a); err != nil {
		return a, errors.New("this request cannot be read")
	}
	return a, a.validate()
}

type decisionBody struct {
	Digest  string `json:"digest"`
	Comment string `json:"comment"`
}

// closeChange moves a pending request to a new state. The lock and the second
// look at the state make sure a request is decided only once.
func (s *Server) closeChange(ctx context.Context, name string, next models.ChangeRequestStatus) (changeItem, error) {
	s.changes.Lock()
	defer s.changes.Unlock()
	it, ok := s.st.Changes.Get(name)
	if !ok {
		return it, errors.New("request not found")
	}
	if st := changeStatus(it, time.Now()).State; st != changePending {
		return it, fmt.Errorf("this request is already closed (%s)", strings.ToLower(st))
	}
	next.DecidedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.st.Changes.SetStatusAt(ctx, name, it.ResourceVersion, next); err != nil {
		if kstore.IsConflict(err) {
			return it, errors.New("this request was changed a moment ago; open it again")
		}
		return it, err
	}
	return it, nil
}

func (s *Server) respondChange(w http.ResponseWriter, name string, u *models.User) {
	it, ok := s.st.Changes.Get(name)
	if !ok {
		jsonErr(w, http.StatusNotFound, "request not found")
		return
	}
	writeJSON(w, s.changeToDTO(it, u))
}

func (s *Server) cancelChange(w http.ResponseWriter, r *http.Request) {
	it, u, ok := s.changeFor(w, r)
	if !ok {
		return
	}
	if !isRequester(it, u) {
		s.auditChange(r.Context(), u, it, "cancel", false, "only the requester can cancel")
		jsonErr(w, http.StatusForbidden, "only the person who asked can cancel")
		return
	}
	if _, err := s.closeChange(r.Context(), it.Name, models.ChangeRequestStatus{State: changeCancelled, DecidedBy: u.Email}); err != nil {
		jsonErr(w, http.StatusConflict, err.Error())
		return
	}
	s.auditChange(r.Context(), u, it, "cancel", true, "")
	s.respondChange(w, it.Name, u)
}

// decidable loads the request and checks that this user may decide on it.
func (s *Server) decidable(w http.ResponseWriter, r *http.Request, action string) (changeItem, *models.User, decisionBody, bool) {
	var body decisionBody
	if u, _ := auth.UserFromContext(r.Context()); u != nil {
		if it, ok := s.st.Changes.ByUID(chi.URLParam(r, "changeID")); ok && !s.maySee(it, u) {
			s.auditChange(r.Context(), u, it, action, false, noPermission)
		}
	}
	it, u, ok := s.changeFor(w, r)
	if !ok {
		return it, u, body, false
	}
	if err := s.mayDecide(it, u); err != nil {
		s.auditChange(r.Context(), u, it, action, false, err.Error())
		jsonErr(w, http.StatusForbidden, err.Error())
		return it, u, body, false
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil || len(body.Comment) > maxReasonLength {
		jsonErr(w, http.StatusBadRequest, "invalid body")
		return it, u, body, false
	}
	body.Comment = strings.TrimSpace(body.Comment)
	return it, u, body, true
}

func (s *Server) rejectChange(w http.ResponseWriter, r *http.Request) {
	it, u, body, ok := s.decidable(w, r, "reject")
	if !ok {
		return
	}
	if body.Comment == "" {
		jsonErr(w, http.StatusBadRequest, "say why, so the person can learn from it")
		return
	}
	if _, err := s.closeChange(r.Context(), it.Name, models.ChangeRequestStatus{State: changeRejected, DecidedBy: u.Email, Comment: body.Comment}); err != nil {
		jsonErr(w, http.StatusConflict, err.Error())
		return
	}
	s.auditChange(r.Context(), u, it, "reject", true, body.Comment)
	s.respondChange(w, it.Name, u)
}

func (s *Server) approveChange(w http.ResponseWriter, r *http.Request) {
	it, u, body, ok := s.decidable(w, r, "approve")
	if !ok {
		return
	}
	if body.Digest != changeDigest(it.Spec) {
		s.auditChange(r.Context(), u, it, "approve", false, "the request differs from the one that was reviewed")
		jsonErr(w, http.StatusConflict, "the request is not the one you reviewed; open it again")
		return
	}
	// The change must not stop half way because the browser was closed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), changeRunTimeout)
	defer cancel()
	run, status, err := s.prepareChange(ctx, u, it.Spec)
	if err != nil { // not allowed or not possible for this approver: the request stays open
		s.auditChange(ctx, u, it, "approve", false, err.Error())
		http.Error(w, marshalErr(err), status)
		return
	}
	outcome := models.ChangeRequestStatus{State: changeRunning, DecidedBy: u.Email, Comment: body.Comment}
	if _, err := s.closeChange(ctx, it.Name, outcome); err != nil {
		jsonErr(w, http.StatusConflict, err.Error())
		return
	}
	s.auditChange(ctx, u, it, "approve", true, body.Comment)

	outcome.State, outcome.Result = changeApplied, "Done."
	if err := run(); err != nil {
		outcome.State, outcome.Result = changeFailed, trimText(err.Error(), maxReasonLength)
	}
	outcome.DecidedAt = time.Now().UTC().Format(time.RFC3339)
	// the change already happened: record it even if the time for running is used up
	saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelSave()
	if err := s.st.Changes.SetStatus(saveCtx, it.Name, outcome); err != nil {
		jsonErr(w, http.StatusBadGateway, "the change ran ("+outcome.State+") but its result could not be saved: "+err.Error())
		return
	}
	s.respondChange(w, it.Name, u)
}

// prepareChange checks the request as the approver and returns the function that
// runs it. Approving counts as the confirmation a policy may ask for; a deny rule
// or a blocking manifest check for the approver still refuses.
func (s *Server) prepareChange(ctx context.Context, u *models.User, spec models.ChangeRequestSpec) (func() error, int, error) {
	cl, ok := s.st.Clusters.Get(spec.Cluster)
	if !ok {
		return nil, http.StatusNotFound, errors.New("its cluster is no longer registered")
	}
	cid := cl.ID()
	if spec.Type == changeTypeAction {
		a, err := changeAction(spec)
		if err != nil {
			return nil, http.StatusUnprocessableEntity, err
		}
		if status, err := s.authorizeAction(ctx, u, cid, a, true); err != nil {
			return nil, status, err
		}
		return func() error {
			_, err := s.performAction(ctx, cid, u, a)
			return err
		}, http.StatusOK, nil
	}
	if spec.Apply == nil {
		return nil, http.StatusUnprocessableEntity, errors.New("this request cannot be read")
	}
	if !s.auth.HasPermission(u, "workloads:write") {
		return nil, http.StatusForbidden, errors.New(noPermission)
	}
	cluster, err := s.clusterByID(ctx, cid)
	if err != nil {
		return nil, http.StatusNotFound, errors.New("its cluster is no longer registered")
	}
	plan, err := s.planApply(ctx, u, cluster, applyBodyOf(spec))
	if err == nil {
		_, err = s.authorizeApply(ctx, u, cid, plan)
	}
	if err != nil {
		var ae *applyError
		if errors.As(err, &ae) {
			return nil, ae.status, err
		}
		return nil, http.StatusBadGateway, err
	}
	return func() error {
		var failed []string
		results := s.runApply(ctx, u, cid, plan)
		for _, d := range results {
			if d.Error != "" {
				failed = append(failed, fmt.Sprintf("%s/%s: %s", d.Kind, d.Name, d.Error))
			}
		}
		if len(failed) > 0 {
			return fmt.Errorf("%d of %d documents failed: %s", len(failed), len(results), strings.Join(failed, "; "))
		}
		return nil
	}, http.StatusOK, nil
}
