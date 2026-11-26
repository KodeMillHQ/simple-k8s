package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/kodemillhq/simple-k8s/internal/config"
	"github.com/kodemillhq/simple-k8s/internal/ephemeral"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

type OIDC struct {
	enabled      bool
	oauth2       oauth2.Config
	verifier     *oidc.IDTokenVerifier
	st           *kstore.Store
	states       *ephemeral.Map[struct{}]
	groupsClaim  string
	auth         *Service
	issuer       string
	defaultRole  string
	frontendBase string
}

func NewOIDC(ctx context.Context, cfg config.OIDCConfig, st *kstore.Store, authSvc *Service, corsOrigin string) (*OIDC, error) {
	if !cfg.Enabled {
		return &OIDC{enabled: false, st: st, auth: authSvc, frontendBase: corsOrigin, states: ephemeral.New[struct{}]()}, nil
	}
	redirect := cfg.RedirectURL
	if redirect == "" {
		redirect = strings.TrimRight(corsOrigin, "/") + "/api/v1/auth/oidc/callback"
	}
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc provider: %w", err)
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	oauth := oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  redirect,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}
	return &OIDC{
		enabled:      true,
		oauth2:       oauth,
		verifier:     verifier,
		st:           st,
		states:       ephemeral.New[struct{}](),
		groupsClaim:  cfg.GroupsClaim,
		auth:         authSvc,
		issuer:       cfg.Issuer,
		defaultRole:  cfg.DefaultRole,
		frontendBase: strings.TrimRight(corsOrigin, "/"),
	}, nil
}

func (o *OIDC) Enabled() bool { return o.enabled }

func (o *OIDC) PublicConfig() map[string]any {
	return map[string]any{
		"enabled":   o.enabled,
		"login_url": "/api/v1/auth/oidc/login",
	}
}

func (o *OIDC) Login(w http.ResponseWriter, r *http.Request) {
	if !o.enabled {
		http.NotFound(w, r)
		return
	}
	state, err := randomState()
	if err != nil {
		http.Error(w, "state", http.StatusInternalServerError)
		return
	}
	o.states.Put(state, struct{}{}, 10*time.Minute)
	url := o.oauth2.AuthCodeURL(state, oauth2.AccessTypeOffline)
	http.Redirect(w, r, url, http.StatusFound)
}

func (o *OIDC) Callback(w http.ResponseWriter, r *http.Request) {
	if !o.enabled {
		http.NotFound(w, r)
		return
	}
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if state == "" || code == "" {
		o.redirectError(w, r, "missing code or state")
		return
	}
	if _, ok := o.states.Take(state); !ok {
		o.redirectError(w, r, "invalid state")
		return
	}

	tok, err := o.oauth2.Exchange(r.Context(), code)
	if err != nil {
		o.redirectError(w, r, "token exchange failed")
		return
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok {
		o.redirectError(w, r, "no id_token")
		return
	}
	idToken, err := o.verifier.Verify(r.Context(), rawID)
	if err != nil {
		o.redirectError(w, r, "invalid id_token")
		return
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Subject       string `json:"sub"`
	}
	var all map[string]any
	_ = idToken.Claims(&all)
	if err := idToken.Claims(&claims); err != nil {
		o.redirectError(w, r, "claims")
		return
	}
	if claims.Email == "" {
		o.redirectError(w, r, "email claim required")
		return
	}
	u, err := o.upsertUser(r.Context(), claims.Subject, claims.Email, claims.Name, claimStrings(all[o.claimName()]))
	if err != nil {
		o.redirectError(w, r, "provision user")
		return
	}
	jwt, err := o.auth.IssueToken(*u)
	if err != nil {
		o.redirectError(w, r, "session")
		return
	}
	redirect := fmt.Sprintf("%s/auth/callback#token=%s", o.frontendBase, jwt)
	http.Redirect(w, r, redirect, http.StatusFound)
}

func (o *OIDC) claimName() string {
	if o.groupsClaim == "" {
		return "groups"
	}
	return o.groupsClaim
}

func claimStrings(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if str, ok := e.(string); ok {
				out = append(out, str)
			}
		}
	case string:
		out = strings.Fields(strings.ReplaceAll(x, ",", " "))
	}
	return out
}

// upsertUser links or provisions the user and refreshes group membership
// from the ID token so group->role mappings take effect on every login.
func (o *OIDC) upsertUser(ctx context.Context, sub, email, name string, groups []string) (*models.User, error) {
	if name == "" {
		name = email
	}
	crName := kstore.UserName(email)
	it, ok := o.st.Users.Get(crName)
	if !ok {
		spec := models.UserSpec{
			Email: email, DisplayName: name, IsActive: true,
			Roles: []string{o.defaultRole}, Groups: groups,
			OIDCIssuer: o.issuer, OIDCSub: sub,
		}
		created, err := o.st.Users.Create(ctx, crName, spec)
		if err != nil {
			return nil, err
		}
		return o.auth.BuildUser(created), nil
	}
	if !it.Spec.IsActive {
		return nil, fmt.Errorf("account disabled")
	}
	it.Spec.OIDCIssuer, it.Spec.OIDCSub = o.issuer, sub
	it.Spec.Groups = groups
	if name != "" && it.Spec.DisplayName == "" {
		it.Spec.DisplayName = name
	}
	updated, err := o.st.Users.Update(ctx, crName, it.Spec)
	if err != nil {
		return nil, err
	}
	return o.auth.BuildUser(updated), nil
}

func (o *OIDC) redirectError(w http.ResponseWriter, r *http.Request, msg string) {
	red := fmt.Sprintf("%s/auth/callback#error=%s", o.frontendBase, urlQueryEscape(msg))
	http.Redirect(w, r, red, http.StatusFound)
}

func urlQueryEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, " ", "%20"), "#", "")
}

func randomState() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
