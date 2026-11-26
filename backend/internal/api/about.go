package api

import (
	"net/http"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/kodemillhq/simple-k8s/internal/auth"
)

// Version is set at build time: go build -ldflags "-X github.com/kodemillhq/simple-k8s/internal/api.Version=1.2.3"
var Version = "dev"

var startedAt = time.Now()

// SetHome records which cluster hosts the control-plane CRDs (shown on the About page).
func (s *Server) SetHome(name string) { s.home = name }

type aboutDTO struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	Revision      string `json:"revision,omitempty"`
	GoVersion     string `json:"go_version"`
	StartedAt     string `json:"started_at"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	OIDCEnabled   bool   `json:"oidc_enabled"`
	// operator details, only for people who can already see clusters
	HomeCluster string         `json:"home_cluster,omitempty"`
	Namespace   string         `json:"namespace,omitempty"`
	Counts      map[string]int `json:"counts,omitempty"`
}

// about is open to every signed-in user; infrastructure details need clusters:read.
func (s *Server) about(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	d := aboutDTO{
		Name: "Simple K8S", Version: Version, GoVersion: runtime.Version(),
		StartedAt: startedAt.UTC().Format(time.RFC3339), UptimeSeconds: int64(time.Since(startedAt).Seconds()),
		OIDCEnabled: s.oidc != nil && s.oidc.Enabled(),
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, kv := range bi.Settings {
			if kv.Key == "vcs.revision" && len(kv.Value) >= 8 {
				d.Revision = kv.Value[:8]
			}
		}
	}
	if u != nil && s.auth.HasPermission(u, "clusters:read") {
		d.HomeCluster, d.Namespace = s.home, s.st.Namespace()
		d.Counts = map[string]int{
			"clusters":     len(s.listClusterModels()),
			"repositories": len(s.st.Repos.List()),
			"applications": len(s.st.Apps.List()),
			"users":        len(s.st.Users.List()),
		}
	}
	writeJSON(w, d)
}
