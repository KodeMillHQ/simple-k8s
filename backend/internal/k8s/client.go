package k8s

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
)

type Manager struct {
	kubeconfigPath string
	mu             sync.RWMutex
	contexts       map[string]*api.Context
	remoteLoader   RemoteLoader
	remoteCfg      map[string]*rest.Config
}

func NewManager(kubeconfigPath string) (*Manager, error) {
	m := &Manager{
		kubeconfigPath: kubeconfigPath,
		contexts:       map[string]*api.Context{},
	}
	if err := m.reload(); err != nil && kubeconfigPath != "" {
		return m, err
	}
	return m, nil
}

func (m *Manager) KubeconfigPath() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.kubeconfigPath
}

func (m *Manager) SetKubeconfigPath(path string) error {
	m.mu.Lock()
	m.kubeconfigPath = path
	m.mu.Unlock()
	return m.reload()
}

func (m *Manager) Reload() error {
	return m.reload()
}

func (m *Manager) reload() error {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if m.kubeconfigPath != "" {
		rules.ExplicitPath = m.kubeconfigPath
	}
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{})
	raw, err := loader.RawConfig()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contexts = raw.Contexts
	return nil
}

func (m *Manager) ListContexts() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.contexts))
	for name := range m.contexts {
		out = append(out, name)
	}
	sortStrings(out)
	return out
}

func sortStrings(ss []string) {
	for i := 0; i < len(ss); i++ {
		for j := i + 1; j < len(ss); j++ {
			if ss[j] < ss[i] {
				ss[i], ss[j] = ss[j], ss[i]
			}
		}
	}
}

type Impersonation struct {
	Username string
	Groups   []string
}

func (m *Manager) Clientset(ctx context.Context, contextName string, imp Impersonation) (kubernetes.Interface, *rest.Config, error) {
	if IsRemote(contextName) {
		cfg, err := m.remoteConfig(ctx, contextName)
		if err != nil {
			return nil, nil, err
		}
		if imp.Username != "" {
			cfg.Impersonate = rest.ImpersonationConfig{UserName: imp.Username, Groups: imp.Groups}
		}
		cs, err := kubernetes.NewForConfig(cfg)
		if err != nil {
			return nil, nil, err
		}
		return cs, cfg, nil
	}
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if m.kubeconfigPath != "" {
		rules.ExplicitPath = m.kubeconfigPath
	}
	overrides := &clientcmd.ConfigOverrides{
		CurrentContext: contextName,
	}
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides)
	cfg, err := loader.ClientConfig()
	if err != nil {
		return nil, nil, err
	}
	if imp.Username != "" {
		cfg.Impersonate = rest.ImpersonationConfig{
			UserName: imp.Username,
			Groups:   imp.Groups,
		}
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	return cs, cfg, nil
}

func (m *Manager) InClusterClientset(imp Impersonation) (kubernetes.Interface, *rest.Config, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, nil, err
	}
	if imp.Username != "" {
		cfg.Impersonate = rest.ImpersonationConfig{
			UserName: imp.Username,
			Groups:   imp.Groups,
		}
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	return cs, cfg, nil
}

func (m *Manager) ResolveClientset(ctx context.Context, contextName string, imp Impersonation) (kubernetes.Interface, error) {
	if contextName == "" {
		cs, _, err := m.InClusterClientset(imp)
		return cs, err
	}
	cs, _, err := m.Clientset(ctx, contextName, imp)
	return cs, err
}

// ClusterHealth leaves out the counts the caller may not read: a cluster is
// healthy for someone limited to one namespace too.
type ClusterHealth struct {
	Context    string `json:"context"`
	NodeCount  *int   `json:"node_count,omitempty"`
	ReadyNodes *int   `json:"ready_nodes,omitempty"`
	Version    string `json:"version"`
	Namespaced *int   `json:"namespace_count,omitempty"`
}

func (m *Manager) Health(ctx context.Context, contextName string, imp Impersonation) (*ClusterHealth, error) {
	cs, err := m.ResolveClientset(ctx, contextName, imp)
	if err != nil {
		return nil, err
	}
	return healthOf(ctx, cs, contextName)
}

func healthOf(ctx context.Context, cs kubernetes.Interface, contextName string) (*ClusterHealth, error) {
	ver, err := cs.Discovery().ServerVersion()
	if err != nil {
		return nil, err
	}
	h := &ClusterHealth{Context: contextName, Version: ver.GitVersion}
	nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	switch {
	case err == nil:
		count, ready := len(nodes.Items), 0
		for _, n := range nodes.Items {
			for _, c := range n.Status.Conditions {
				if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue {
					ready++
					break
				}
			}
		}
		h.NodeCount, h.ReadyNodes = &count, &ready
	case !apierrors.IsForbidden(err):
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	ns, err := cs.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	switch {
	case err == nil:
		count := len(ns.Items)
		h.Namespaced = &count
	case !apierrors.IsForbidden(err):
		return nil, fmt.Errorf("list namespaces: %w", err)
	}
	return h, nil
}

func DefaultKubeconfigPath(home string) string {
	if home == "" {
		return ""
	}
	candidates := []string{
		filepath.Join(home, ".kube", "config"),
		filepath.Join(home, ".kube", "config.yml"),
		filepath.Join(home, ".kube", "config.yaml"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return candidates[0]
}

// HomeConfig returns the rest config for the cluster that hosts the control
// plane CRDs. Precedence: explicit kubeconfig/context (HOME_CONTEXT,
// KUBECONFIG) -> in-cluster service account -> default kubeconfig.
func HomeConfig(kubeconfigPath, contextName string) (*rest.Config, string, error) {
	if contextName == "" && kubeconfigPath == "" {
		if cfg, err := rest.InClusterConfig(); err == nil {
			return cfg, "in-cluster", nil
		}
	}
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if kubeconfigPath != "" {
		rules.ExplicitPath = kubeconfigPath
	}
	overrides := &clientcmd.ConfigOverrides{CurrentContext: contextName}
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides)
	cfg, err := loader.ClientConfig()
	if err != nil {
		return nil, "", err
	}
	raw, _ := loader.RawConfig()
	name := contextName
	if name == "" {
		name = raw.CurrentContext
	}
	return cfg, name, nil
}
