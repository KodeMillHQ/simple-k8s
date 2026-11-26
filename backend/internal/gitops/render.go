package gitops

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/kustomize/api/krusty"
	kustypes "sigs.k8s.io/kustomize/api/types"
	"sigs.k8s.io/kustomize/kyaml/filesys"
	"sigs.k8s.io/yaml"

	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

// safeJoin resolves rel under root and refuses anything that escapes it.
func safeJoin(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" || rel == "." || rel == "/" {
		return root, nil
	}
	if filepath.IsAbs(rel) {
		rel = strings.TrimLeft(rel, "/")
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes the repository", rel)
	}
	full := filepath.Join(root, clean)
	if r, err := filepath.EvalSymlinks(full); err == nil {
		rootReal, _ := filepath.EvalSymlinks(root)
		if rel2, err := filepath.Rel(rootReal, r); err != nil || strings.HasPrefix(rel2, "..") {
			return "", fmt.Errorf("path %q escapes the repository", rel)
		}
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", fmt.Errorf("path %q not found in repository at this revision", rel)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("path %q is not a directory", rel)
	}
	return full, nil
}

// Render turns the checked-out repo into Kubernetes objects.
func Render(ctx context.Context, root string, app models.AppSpec) ([]*unstructured.Unstructured, error) {
	dir, err := safeJoin(root, app.Path)
	if err != nil {
		return nil, err
	}
	switch app.Source.Type {
	case "", "yaml", "directory":
		return renderYAML(dir, app.Source.Recurse)
	case "kustomize":
		return renderKustomize(root, dir)
	case "helm":
		return renderHelm(ctx, dir, app)
	}
	return nil, fmt.Errorf("unknown source type %q", app.Source.Type)
}

func renderYAML(dir string, recurse bool) ([]*unstructured.Unstructured, error) {
	var out []*unstructured.Unstructured
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && !recurse {
				return fs.SkipDir
			}
			if strings.HasPrefix(d.Name(), ".") && p != dir {
				return fs.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		ext := filepath.Ext(name)
		if ext != ".yaml" && ext != ".yml" && ext != ".json" {
			return nil
		}
		if strings.HasPrefix(name, "kustomization.") || name == "chart.yaml" {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		docs, err := k8s.ParseYAMLDocuments(string(raw))
		if err != nil {
			rel, _ := filepath.Rel(dir, p)
			return fmt.Errorf("%s: %w", rel, err)
		}
		out = append(out, docs...)
		return nil
	})
	return out, err
}

var remoteRef = regexp.MustCompile(`(?i)(https?://|ssh://|git://|git@|\?ref=|github\.com/|gitlab\.com/)`)

// rejectRemoteBases walks the kustomizations reachable from dir (following
// local base/resource directories) and refuses remote references: those would
// make the API server clone or fetch arbitrary URLs.
func rejectRemoteBases(root, dir string) error {
	seen := map[string]bool{}
	queue := []string{dir}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if seen[d] {
			continue
		}
		seen[d] = true
		var raw []byte
		var kfile string
		for _, n := range []string{"kustomization.yaml", "kustomization.yml", "Kustomization"} {
			if b, err := os.ReadFile(filepath.Join(d, n)); err == nil {
				raw, kfile = b, n
				break
			}
		}
		if raw == nil {
			continue
		}
		rel, _ := filepath.Rel(root, filepath.Join(d, kfile))
		var k map[string]any
		if yaml.Unmarshal(raw, &k) != nil {
			continue // krusty will report the syntax error
		}
		if _, ok := k["helmCharts"]; ok {
			return fmt.Errorf("%s: helmCharts inflation is not supported; use the Helm source type", rel)
		}
		for _, field := range []string{"resources", "bases", "components", "crds", "configurations"} {
			list, _ := k[field].([]any)
			for _, e := range list {
				str, ok := e.(string)
				if !ok {
					continue
				}
				if remoteRef.MatchString(str) {
					return fmt.Errorf("%s: remote kustomize reference %q is not allowed; vendor it into the repository", rel, str)
				}
				child := filepath.Join(d, filepath.Clean(str))
				if r, err := filepath.Rel(root, child); err != nil || strings.HasPrefix(r, "..") {
					return fmt.Errorf("%s: reference %q escapes the repository", rel, str)
				}
				if st, err := os.Stat(child); err == nil && st.IsDir() {
					queue = append(queue, child)
				}
			}
		}
	}
	return nil
}

func renderKustomize(root, dir string) ([]*unstructured.Unstructured, error) {
	if err := rejectRemoteBases(root, dir); err != nil {
		return nil, err
	}
	opts := krusty.MakeDefaultOptions()
	opts.LoadRestrictions = kustypes.LoadRestrictionsRootOnly
	opts.PluginConfig = kustypes.DisabledPluginConfig()
	rm, err := krusty.MakeKustomizer(opts).Run(filesys.MakeFsOnDisk(), dir)
	if err != nil {
		return nil, fmt.Errorf("kustomize build: %w", err)
	}
	b, err := rm.AsYaml()
	if err != nil {
		return nil, err
	}
	return k8s.ParseYAMLDocuments(string(b))
}

func renderHelm(ctx context.Context, dir string, app models.AppSpec) ([]*unstructured.Unstructured, error) {
	ch, err := loader.LoadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("load chart: %w", err)
	}
	vals := map[string]any{}
	for _, vf := range app.Source.ValueFiles {
		p, err := safeFile(dir, vf)
		if err != nil {
			return nil, err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("values file %s: %w", vf, err)
		}
		m := map[string]any{}
		if err := yaml.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("values file %s: %w", vf, err)
		}
		vals = chartutil.CoalesceTables(m, vals) // later files win
	}
	if strings.TrimSpace(app.Source.Values) != "" {
		m := map[string]any{}
		if err := yaml.Unmarshal([]byte(app.Source.Values), &m); err != nil {
			return nil, fmt.Errorf("inline values: %w", err)
		}
		vals = chartutil.CoalesceTables(m, vals)
	}
	cfg := new(action.Configuration)
	cfg.Log = func(string, ...any) {}
	inst := action.NewInstall(cfg)
	inst.DryRun, inst.ClientOnly, inst.IncludeCRDs, inst.Replace = true, true, true, true
	inst.ReleaseName = app.Source.ReleaseName
	if inst.ReleaseName == "" {
		inst.ReleaseName = strings.TrimSuffix(filepath.Base(dir), "/")
		if inst.ReleaseName == "" || inst.ReleaseName == "." {
			inst.ReleaseName = ch.Name()
		}
	}
	inst.Namespace = app.Namespace
	rel, err := inst.RunWithContext(ctx, ch, vals)
	if err != nil {
		return nil, fmt.Errorf("helm template: %w", err)
	}
	var buf bytes.Buffer
	buf.WriteString(rel.Manifest)
	return k8s.ParseYAMLDocuments(buf.String())
}

func safeFile(dir, rel string) (string, error) {
	clean := filepath.Clean(strings.TrimLeft(rel, "/"))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("values file %q escapes the chart", rel)
	}
	return filepath.Join(dir, clean), nil
}
