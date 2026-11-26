package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"

	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

// apiResourceDTO is one resource type the user can open, with the same
// names kubectl accepts (plural, kind, short names, group).
type apiResourceDTO struct {
	Resource   string   `json:"resource"` // plural, e.g. "deployments"
	Kind       string   `json:"kind"`
	Group      string   `json:"group"`
	Version    string   `json:"version"`
	APIVersion string   `json:"api_version"`
	Namespaced bool     `json:"namespaced"`
	ShortNames []string `json:"short_names"`
}

// buildAPIResources keeps types that can be listed and fetched, drops
// subresources and Secrets (their values never leave the cluster).
func buildAPIResources(lists []*metav1.APIResourceList) []apiResourceDTO {
	seen := map[string]bool{}
	out := []apiResourceDTO{}
	for _, l := range lists {
		if l == nil {
			continue
		}
		gv, err := schema.ParseGroupVersion(l.GroupVersion)
		if err != nil {
			continue
		}
		for _, r := range l.APIResources {
			if strings.Contains(r.Name, "/") || r.Kind == "Secret" {
				continue
			}
			can := map[string]bool{}
			for _, v := range r.Verbs {
				can[v] = true
			}
			if !can["list"] || !can["get"] {
				continue
			}
			key := gv.Group + "/" + r.Name
			if seen[key] {
				continue // preferred version only
			}
			seen[key] = true
			out = append(out, apiResourceDTO{
				Resource: r.Name, Kind: r.Kind, Group: gv.Group, Version: gv.Version, APIVersion: l.GroupVersion,
				Namespaced: r.Namespaced, ShortNames: nz(r.ShortNames),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Group < out[j].Group
	})
	return out
}

type discoveryEntry struct {
	items []apiResourceDTO
	exp   time.Time
}

var discoveryCache sync.Map // key -> discoveryEntry

func (s *Server) apiResources(w http.ResponseWriter, r *http.Request) {
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		key := cluster.ID.String() + "|" + imp.Username + "|" + strings.Join(imp.Groups, ",")
		if v, ok := discoveryCache.Load(key); ok {
			if e := v.(discoveryEntry); time.Now().Before(e.exp) {
				writeJSON(w, e.items)
				return nil
			}
		}
		cs, err := s.k8s.ResolveClientset(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		lists, err := cs.Discovery().ServerPreferredResources()
		if err != nil && !discovery.IsGroupDiscoveryFailedError(err) {
			return err // a broken aggregated API (metrics-server) must not hide everything else
		}
		items := buildAPIResources(lists)
		discoveryCache.Store(key, discoveryEntry{items: items, exp: time.Now().Add(2 * time.Minute)})
		writeJSON(w, items)
		return nil
	})
}

type resourceItem struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Created   string `json:"created"`
}

// listResources returns the names of objects of one type, so the user can
// pick instead of typing. Metadata only; Secrets are refused.
func (s *Server) listResources(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	apiVersion, resource, namespace := q.Get("api_version"), q.Get("resource"), q.Get("namespace")
	if apiVersion == "" || resource == "" {
		jsonErr(w, 400, "api_version and resource are required")
		return
	}
	if resource == "secrets" || strings.Contains(resource, "/") {
		jsonErr(w, 400, "secret values stay in the cluster")
		return
	}
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		jsonErr(w, 400, "invalid api_version")
		return
	}
	cid, _ := uuid.Parse(chi.URLParam(r, "clusterID"))
	u, _ := auth.UserFromContext(r.Context())
	if allowed := s.policy.AllowedNamespaces(r.Context(), u, cid); len(allowed) > 0 && namespace != "" && !contains(allowed, namespace) {
		jsonErr(w, 403, "namespace is not in your allow list")
		return
	}
	s.withClusterClient(w, r, func(ctx context.Context, cluster *models.Cluster, imp k8s.Impersonation) error {
		dc, _, err := s.k8s.DynamicClient(ctx, cluster.ContextName, imp)
		if err != nil {
			return err
		}
		gvr := gv.WithResource(resource)
		ri := dc.Resource(gvr)
		opts := metav1.ListOptions{Limit: 1000}
		out := []resourceItem{}
		if namespace != "" {
			l, err := ri.Namespace(namespace).List(ctx, opts)
			if err != nil {
				return err
			}
			for _, it := range l.Items {
				out = append(out, resourceItem{Name: it.GetName(), Namespace: it.GetNamespace(), Created: it.GetCreationTimestamp().UTC().Format(time.RFC3339)})
			}
		} else {
			l, err := ri.List(ctx, opts)
			if err != nil {
				return err
			}
			for _, it := range l.Items {
				out = append(out, resourceItem{Name: it.GetName(), Namespace: it.GetNamespace(), Created: it.GetCreationTimestamp().UTC().Format(time.RFC3339)})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		writeJSON(w, out)
		return nil
	})
}
