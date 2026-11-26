package api

import (
	"net/http"
)

func (s *Server) oidcConfig(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil || !s.oidc.Enabled() {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, s.oidc.PublicConfig())
}

func (s *Server) oidcLogin(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil || !s.oidc.Enabled() {
		http.NotFound(w, r)
		return
	}
	s.oidc.Login(w, r)
}

func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil || !s.oidc.Enabled() {
		http.NotFound(w, r)
		return
	}
	s.oidc.Callback(w, r)
}
