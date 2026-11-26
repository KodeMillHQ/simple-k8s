package config

import (
	"fmt"
	"os"
	"strings"
)

type OIDCConfig struct {
	Enabled      bool
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	DefaultRole  string
	GroupsClaim  string
}

type Config struct {
	Env           string // K8S_EDITOR_ENV=production turns on startup safety checks
	ListenAddr    string
	DatabaseURL   string
	JWTSecret     string
	CORSOrigin    string
	Kubeconfig    string
	MigrationsDir string
	HomeContext   string // kubeconfig context hosting the CRDs (empty: in-cluster, else current-context)
	Namespace     string // namespace for Secrets/ConfigMaps
	InstallCRDs   bool
	GitDir        string
	PublicURL     string
	OIDC          OIDCConfig
}

func Load() Config {
	issuer := getenv("OIDC_ISSUER", "")
	return Config{
		Env:           getenv("K8S_EDITOR_ENV", "development"),
		ListenAddr:    getenv("LISTEN_ADDR", ":8080"),
		DatabaseURL:   getenv("DATABASE_URL", "postgres://k8seditor:k8seditor@localhost:5432/k8seditor?sslmode=disable"),
		JWTSecret:     getenv("JWT_SECRET", DevJWTSecret),
		CORSOrigin:    getenv("CORS_ORIGIN", "http://localhost:5173"),
		Kubeconfig:    getenv("KUBECONFIG", ""),
		MigrationsDir: getenv("MIGRATIONS_DIR", "migrations"),
		HomeContext:   getenv("HOME_CONTEXT", ""),
		Namespace:     getenv("EDITOR_NAMESPACE", "k8s-editor"),
		InstallCRDs:   getenv("INSTALL_CRDS", "true") == "true",
		GitDir:        getenv("GIT_CACHE_DIR", ""),
		PublicURL:     getenv("PUBLIC_URL", ""),
		OIDC: OIDCConfig{
			Enabled:      issuer != "" && getenv("OIDC_CLIENT_ID", "") != "",
			Issuer:       issuer,
			ClientID:     getenv("OIDC_CLIENT_ID", ""),
			ClientSecret: getenv("OIDC_CLIENT_SECRET", ""),
			RedirectURL:  getenv("OIDC_REDIRECT_URL", ""),
			DefaultRole:  getenv("OIDC_DEFAULT_ROLE", "viewer"),
			GroupsClaim:  getenv("OIDC_GROUPS_CLAIM", "groups"),
		},
	}
}

func getenv(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// DevJWTSecret is the insecure default used when JWT_SECRET is not set.
const DevJWTSecret = "dev-only-change-in-production"

// Validate refuses to start a production instance with unsafe settings.
func (c Config) Validate() error {
	if c.Env != "production" {
		return nil
	}
	if c.JWTSecret == DevJWTSecret || len(c.JWTSecret) < 32 {
		return fmt.Errorf("JWT_SECRET must be set to a random value of at least 32 characters (try: openssl rand -hex 32)")
	}
	return nil
}
