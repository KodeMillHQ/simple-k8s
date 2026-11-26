package k8s

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// Clusters added through the UI keep their credentials in a Secret instead of a
// file on the API host. Their context name is "secret:<slug>".
const RemotePrefix = "secret:"

func IsRemote(contextName string) bool     { return strings.HasPrefix(contextName, RemotePrefix) }
func RemoteSlug(contextName string) string { return strings.TrimPrefix(contextName, RemotePrefix) }

// RemoteLoader returns the stored kubeconfig bytes for a remote cluster slug.
type RemoteLoader func(ctx context.Context, slug string) ([]byte, error)

func (m *Manager) SetRemoteLoader(f RemoteLoader) {
	m.mu.Lock()
	m.remoteLoader = f
	m.mu.Unlock()
}

// ForgetRemote drops the cached connection (after credentials change or removal).
func (m *Manager) ForgetRemote(slug string) {
	m.mu.Lock()
	delete(m.remoteCfg, slug)
	m.mu.Unlock()
}

func (m *Manager) remoteConfig(ctx context.Context, contextName string) (*rest.Config, error) {
	slug := RemoteSlug(contextName)
	m.mu.RLock()
	cfg, ok := m.remoteCfg[slug]
	loader := m.remoteLoader
	m.mu.RUnlock()
	if ok {
		return rest.CopyConfig(cfg), nil // callers add impersonation, so never share the cached object
	}
	if loader == nil {
		return nil, errors.New("stored cluster credentials are not available")
	}
	raw, err := loader(ctx, slug)
	if err != nil {
		return nil, fmt.Errorf("load credentials for cluster %q: %w", slug, err)
	}
	cfg, err = clientcmd.RESTConfigFromKubeConfig(raw)
	if err != nil {
		return nil, fmt.Errorf("stored kubeconfig for %q is invalid: %w", slug, err)
	}
	cfg.Timeout = 30 * time.Second
	m.mu.Lock()
	if m.remoteCfg == nil {
		m.remoteCfg = map[string]*rest.Config{}
	}
	m.remoteCfg[slug] = cfg
	m.mu.Unlock()
	return rest.CopyConfig(cfg), nil
}

// ---- building and vetting kubeconfigs supplied through the UI ----

// ContextInfo describes one context of an uploaded kubeconfig.
type ContextInfo struct {
	Name    string `json:"name"`
	Cluster string `json:"cluster"`
	User    string `json:"user"`
	Server  string `json:"server"`
}

// NeedContextError is returned when a kubeconfig has several contexts and none was chosen.
type NeedContextError struct{ Contexts []ContextInfo }

func (e *NeedContextError) Error() string {
	return "this kubeconfig has several contexts; choose one"
}

// InspectKubeconfig lists the contexts of a pasted kubeconfig.
func InspectKubeconfig(raw []byte) (contexts []ContextInfo, current string, err error) {
	cfg, err := clientcmd.Load(raw)
	if err != nil {
		return nil, "", fmt.Errorf("not a valid kubeconfig: %w", err)
	}
	for name, c := range cfg.Contexts {
		info := ContextInfo{Name: name, Cluster: c.Cluster, User: c.AuthInfo}
		if cl := cfg.Clusters[c.Cluster]; cl != nil {
			info.Server = cl.Server
		}
		contexts = append(contexts, info)
	}
	sort.Slice(contexts, func(i, j int) bool { return contexts[i].Name < contexts[j].Name })
	return contexts, cfg.CurrentContext, nil
}

// SanitizeKubeconfig reduces an uploaded kubeconfig to ONE context and refuses
// anything that would make the API host run commands, read local files or tunnel
// through a proxy: exec/auth-provider plugins, file references, proxy-url.
// Only inline credentials (token or client certificate data) are accepted.
func SanitizeKubeconfig(raw []byte, contextName string, allowInsecureTLS bool) (out []byte, server string, err error) {
	cfg, err := clientcmd.Load(raw)
	if err != nil {
		return nil, "", fmt.Errorf("not a valid kubeconfig: %w", err)
	}
	if contextName == "" {
		contextName = cfg.CurrentContext
	}
	if contextName == "" || cfg.Contexts[contextName] == nil {
		if len(cfg.Contexts) == 1 {
			for n := range cfg.Contexts {
				contextName = n
			}
		} else {
			infos, _, _ := InspectKubeconfig(raw)
			return nil, "", &NeedContextError{Contexts: infos}
		}
	}
	cfg.CurrentContext = contextName
	if err := clientcmdapi.MinifyConfig(cfg); err != nil {
		return nil, "", fmt.Errorf("context %q: %w", contextName, err)
	}
	cluster := cfg.Clusters[cfg.Contexts[contextName].Cluster]
	user := cfg.AuthInfos[cfg.Contexts[contextName].AuthInfo]
	if cluster == nil {
		return nil, "", errors.New("the context points to a cluster that is not defined in the kubeconfig")
	}
	if err := vetCluster(cluster, allowInsecureTLS); err != nil {
		return nil, "", err
	}
	if user != nil {
		if err := vetUser(user); err != nil {
			return nil, "", err
		}
	}
	clean := clientcmdapi.NewConfig()
	clean.Clusters["remote"] = cluster
	if user != nil {
		clean.AuthInfos["remote"] = user
	} else {
		clean.AuthInfos["remote"] = clientcmdapi.NewAuthInfo()
	}
	clean.Contexts["remote"] = &clientcmdapi.Context{Cluster: "remote", AuthInfo: "remote"}
	clean.CurrentContext = "remote"
	out, err = clientcmd.Write(*clean)
	return out, cluster.Server, err
}

func vetCluster(c *clientcmdapi.Cluster, allowInsecureTLS bool) error {
	u, err := url.Parse(c.Server)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid server address %q", c.Server)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("the server address must use https (got %q)", u.Scheme)
	}
	if c.CertificateAuthority != "" {
		return errors.New("certificate-authority points to a file on the API host; embed it with certificate-authority-data (kubectl config view --raw --flatten)")
	}
	if c.ProxyURL != "" {
		return errors.New("proxy-url is not supported")
	}
	if c.InsecureSkipTLSVerify && !allowInsecureTLS {
		return errors.New("this kubeconfig skips TLS verification; tick \"skip TLS verification\" to accept that explicitly")
	}
	return nil
}

func vetUser(a *clientcmdapi.AuthInfo) error {
	switch {
	case a.Exec != nil:
		return errors.New("exec credential plugins are not supported (they would run commands on the API host); use a service-account token or client certificate")
	case a.AuthProvider != nil:
		return errors.New("auth-provider plugins are not supported; use a service-account token or client certificate")
	case a.TokenFile != "":
		return errors.New("tokenFile points to a file on the API host; embed the token instead")
	case a.ClientCertificate != "" || a.ClientKey != "":
		return errors.New("client-certificate/client-key point to files on the API host; embed them (kubectl config view --raw --flatten)")
	case a.Impersonate != "" || len(a.ImpersonateGroups) > 0:
		return errors.New("impersonation settings in the kubeconfig are not supported")
	case a.Username != "" || a.Password != "":
		return errors.New("username/password authentication is not supported by Kubernetes any more; use a token")
	}
	return nil
}

// KubeconfigFromToken builds a kubeconfig from a server URL, bearer token and optional CA.
func KubeconfigFromToken(server, token, caPEM string, allowInsecureTLS bool) ([]byte, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("a bearer token is required")
	}
	cfg := clientcmdapi.NewConfig()
	cluster := clientcmdapi.NewCluster()
	cluster.Server = strings.TrimSpace(server)
	if ca := strings.TrimSpace(caPEM); ca != "" {
		cluster.CertificateAuthorityData = []byte(ca + "\n")
	}
	cluster.InsecureSkipTLSVerify = allowInsecureTLS
	if err := vetCluster(cluster, allowInsecureTLS); err != nil {
		return nil, err
	}
	user := clientcmdapi.NewAuthInfo()
	user.Token = strings.TrimSpace(token)
	cfg.Clusters["remote"], cfg.AuthInfos["remote"] = cluster, user
	cfg.Contexts["remote"] = &clientcmdapi.Context{Cluster: "remote", AuthInfo: "remote"}
	cfg.CurrentContext = "remote"
	return clientcmd.Write(*cfg)
}

// Probe is the result of trying a kubeconfig before it is saved.
type Probe struct {
	Version string `json:"version"`
	Nodes   int    `json:"nodes"`
	Warning string `json:"warning,omitempty"`
}

// ProbeKubeconfig checks reachability, TLS and that the credentials are accepted.
// A 403 (valid identity, limited permissions) is a warning, not a failure, because
// users are normally mapped through impersonation rather than this identity.
func ProbeKubeconfig(ctx context.Context, raw []byte) (*Probe, error) {
	cfg, err := clientcmd.RESTConfigFromKubeConfig(raw)
	if err != nil {
		return nil, err
	}
	cfg.Timeout = 15 * time.Second
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	ver, err := cs.Discovery().ServerVersion()
	if err != nil {
		return nil, fmt.Errorf("cannot reach the cluster: %w", err)
	}
	p := &Probe{Version: ver.GitVersion}
	nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	switch {
	case err == nil:
		p.Nodes = len(nodes.Items)
	case apierrors.IsUnauthorized(err):
		return nil, errors.New("the cluster rejected these credentials (401 Unauthorized)")
	case apierrors.IsForbidden(err):
		p.Warning = "Connected, but this identity cannot list nodes. That is fine if users act through impersonation (Who can act); otherwise grant it read access."
	default:
		return nil, fmt.Errorf("cluster check failed: %w", err)
	}
	return p, nil
}
