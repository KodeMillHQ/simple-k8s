package k8s

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	apiyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"sigs.k8s.io/yaml"
)

type ApplyDocument struct {
	Index      int    `json:"index"`
	Kind       string `json:"kind"`
	APIVersion string `json:"api_version"`
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
	Operation  string `json:"operation"`
	Diff       string `json:"diff"`
	DryRunOK   bool   `json:"dry_run_ok"`
	Error      string `json:"error,omitempty"`
	// Result is the object as the API server would store it (dry run only).
	Result *unstructured.Unstructured `json:"-"`
}

func ParseYAMLDocuments(raw string) ([]*unstructured.Unstructured, error) {
	reader := apiyaml.NewYAMLReader(bufio.NewReader(strings.NewReader(raw)))
	var out []*unstructured.Unstructured
	for {
		doc, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		doc = bytes.TrimSpace(doc)
		if len(doc) == 0 {
			continue
		}
		var u unstructured.Unstructured
		if err := yaml.Unmarshal(doc, &u.Object); err != nil {
			return nil, err
		}
		if u.GetKind() == "" {
			continue
		}
		out = append(out, &u)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no kubernetes objects in input")
	}
	return out, nil
}

// SelectDocuments keeps the requested document indexes. An empty list keeps every document.
func SelectDocuments(docs []*unstructured.Unstructured, indexes []int) ([]*unstructured.Unstructured, []int, error) {
	if len(indexes) == 0 {
		all := make([]int, len(docs))
		for i := range docs {
			all[i] = i
		}
		return docs, all, nil
	}
	chosen := append([]int(nil), indexes...)
	sort.Ints(chosen)
	out := make([]*unstructured.Unstructured, 0, len(chosen))
	prev := -1
	for _, i := range chosen {
		if i == prev || i < 0 || i >= len(docs) {
			return nil, nil, fmt.Errorf("document %d is not in this manifest", i+1)
		}
		prev = i
		out = append(out, docs[i])
	}
	return out, chosen, nil
}

// ApplyDefaultNamespace fills an empty namespace on namespaced objects.
func ApplyDefaultNamespace(mapper *restmapper.DeferredDiscoveryRESTMapper, docs []*unstructured.Unstructured, namespace string) {
	if namespace == "" {
		return
	}
	for _, u := range docs {
		if u.GetNamespace() != "" {
			continue
		}
		gvk := u.GroupVersionKind()
		mapping, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
		if err != nil || mapping.Scope.Name() != meta.RESTScopeNameNamespace {
			continue
		}
		u.SetNamespace(namespace)
	}
}

func (m *Manager) DynamicClient(ctx context.Context, contextName string, imp Impersonation) (dynamic.Interface, *restmapper.DeferredDiscoveryRESTMapper, error) {
	var cfg *rest.Config
	var err error
	if contextName == "" {
		_, cfg, err = m.InClusterClientset(imp)
	} else {
		_, cfg, err = m.Clientset(ctx, contextName, imp)
	}
	if err != nil {
		return nil, nil, err
	}
	dc, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	disc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	mapper := restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(disc))
	return dc, mapper, nil
}

func GVRForObject(mapper *restmapper.DeferredDiscoveryRESTMapper, u *unstructured.Unstructured) (schema.GroupVersionResource, error) {
	gvk := u.GroupVersionKind()
	mapping, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		return schema.GroupVersionResource{}, err
	}
	return mapping.Resource, nil
}

func PreviewApply(ctx context.Context, dc dynamic.Interface, mapper *restmapper.DeferredDiscoveryRESTMapper, docs []*unstructured.Unstructured) []ApplyDocument {
	results := make([]ApplyDocument, 0, len(docs))
	for i, u := range docs {
		res := docMeta(i, u)
		gvr, ri, err := resourceInterface(dc, mapper, u, &res)
		if err != nil {
			res.Error = err.Error()
			results = append(results, res)
			continue
		}
		existing, getErr := ri.Get(ctx, res.Name, metav1.GetOptions{})
		patch, err := json.Marshal(u.Object)
		if err != nil {
			res.Error = err.Error()
			results = append(results, res)
			continue
		}
		opts := metav1.PatchOptions{FieldManager: "k8s-editor", DryRun: []string{metav1.DryRunAll}}
		if getErr != nil {
			res.Operation = "create"
			res.Diff = diffAgainst(nil, u)
		} else {
			res.Operation = "update"
			res.Diff = diffAgainst(existing, u)
		}
		_ = gvr
		result, applyErr := ri.Patch(ctx, res.Name, types.ApplyPatchType, patch, opts)
		res.DryRunOK = applyErr == nil
		if applyErr != nil {
			res.Error = applyErr.Error()
		} else {
			res.Result = result
		}
		results = append(results, res)
	}
	return results
}

func ApplyDocuments(ctx context.Context, dc dynamic.Interface, mapper *restmapper.DeferredDiscoveryRESTMapper, docs []*unstructured.Unstructured) []ApplyDocument {
	results := make([]ApplyDocument, 0, len(docs))
	force := true
	for i, u := range docs {
		res := docMeta(i, u)
		_, ri, err := resourceInterface(dc, mapper, u, &res)
		if err != nil {
			res.Error = err.Error()
			results = append(results, res)
			continue
		}
		if _, getErr := ri.Get(ctx, res.Name, metav1.GetOptions{}); getErr != nil {
			res.Operation = "create"
		} else {
			res.Operation = "update"
		}
		patch, err := json.Marshal(u.Object)
		if err != nil {
			res.Error = err.Error()
			results = append(results, res)
			continue
		}
		opts := metav1.PatchOptions{FieldManager: "k8s-editor", Force: &force}
		_, err = ri.Patch(ctx, res.Name, types.ApplyPatchType, patch, opts)
		res.DryRunOK = err == nil
		if err != nil {
			res.Error = err.Error()
		}
		results = append(results, res)
	}
	return results
}

func docMeta(i int, u *unstructured.Unstructured) ApplyDocument {
	return ApplyDocument{
		Index:      i,
		Kind:       u.GetKind(),
		APIVersion: u.GetAPIVersion(),
		Name:       u.GetName(),
		Namespace:  u.GetNamespace(),
	}
}

func resourceInterface(dc dynamic.Interface, mapper *restmapper.DeferredDiscoveryRESTMapper, u *unstructured.Unstructured, res *ApplyDocument) (schema.GroupVersionResource, dynamic.ResourceInterface, error) {
	gvr, err := GVRForObject(mapper, u)
	if err != nil {
		return gvr, nil, err
	}
	if res.Namespace != "" {
		return gvr, dc.Resource(gvr).Namespace(res.Namespace), nil
	}
	return gvr, dc.Resource(gvr), nil
}

func diffAgainst(existing, desired *unstructured.Unstructured) string {
	newJSON, _ := json.MarshalIndent(compareObject(desired), "", "  ")
	if existing == nil {
		text := "+ " + strings.ReplaceAll(string(newJSON), "\n", "\n+ ")
		return capDiff(text)
	}
	oldJSON, _ := json.MarshalIndent(compareObject(existing), "", "  ")
	return capDiff(compactDiff(lineDiff(string(oldJSON), string(newJSON))))
}

func compareObject(u *unstructured.Unstructured) map[string]any {
	if u == nil {
		return map[string]any{}
	}
	raw, _ := json.Marshal(u.Object)
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return map[string]any{}
	}
	delete(obj, "status")
	metaMap, _ := obj["metadata"].(map[string]any)
	if metaMap != nil {
		for _, key := range []string{"managedFields", "resourceVersion", "uid", "generation", "creationTimestamp", "selfLink"} {
			delete(metaMap, key)
		}
		if ann, ok := metaMap["annotations"].(map[string]any); ok {
			delete(ann, "kubectl.kubernetes.io/last-applied-configuration")
			if len(ann) == 0 {
				delete(metaMap, "annotations")
			}
		}
	}
	return obj
}

func capDiff(diff string) string {
	lines := strings.Split(diff, "\n")
	if len(lines) <= 240 {
		return diff
	}
	return strings.Join(lines[:240], "\n") + "\n… diff truncated"
}

func lineDiff(a, b string) string {
	aLines := strings.Split(a, "\n")
	bLines := strings.Split(b, "\n")
	var buf bytes.Buffer
	i, j := 0, 0
	for i < len(aLines) || j < len(bLines) {
		if i < len(aLines) && j < len(bLines) && aLines[i] == bLines[j] {
			buf.WriteString("  ")
			buf.WriteString(aLines[i])
			buf.WriteByte('\n')
			i++
			j++
			continue
		}
		synced := false
		for look := 1; look <= 30 && !synced; look++ {
			if i < len(aLines) && j+look < len(bLines) && aLines[i] == bLines[j+look] {
				for k := 0; k < look; k++ {
					buf.WriteString("+ ")
					buf.WriteString(bLines[j+k])
					buf.WriteByte('\n')
				}
				j += look
				synced = true
			} else if j < len(bLines) && i+look < len(aLines) && aLines[i+look] == bLines[j] {
				for k := 0; k < look; k++ {
					buf.WriteString("- ")
					buf.WriteString(aLines[i+k])
					buf.WriteByte('\n')
				}
				i += look
				synced = true
			}
		}
		if synced {
			continue
		}
		if j < len(bLines) {
			buf.WriteString("+ ")
			buf.WriteString(bLines[j])
			buf.WriteByte('\n')
			j++
		}
		if i < len(aLines) {
			buf.WriteString("- ")
			buf.WriteString(aLines[i])
			buf.WriteByte('\n')
			i++
		}
	}
	return buf.String()
}

func compactDiff(diff string) string {
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	changed := map[int]bool{}
	any := false
	for i, line := range lines {
		if strings.HasPrefix(line, "+ ") || strings.HasPrefix(line, "- ") {
			changed[i] = true
			any = true
		}
	}
	if !any {
		return "(no spec changes)"
	}
	var buf bytes.Buffer
	skipping := false
	for i, line := range lines {
		keep := changed[i] || changed[i-1] || changed[i-2] || changed[i+1] || changed[i+2]
		if !keep {
			if !skipping {
				buf.WriteString("  …\n")
				skipping = true
			}
			continue
		}
		skipping = false
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	return buf.String()
}

func ManifestYAML(u *unstructured.Unstructured) (string, error) {
	b, err := yaml.Marshal(compareObject(u))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func ResourceNameFromGVR(gvr schema.GroupVersionResource) string {
	return gvr.Resource
}

// DiffObjects renders a compact diff of two objects, ignoring server noise.
func DiffObjects(existing, desired *unstructured.Unstructured) string {
	return diffAgainst(existing, desired)
}

// Equivalent reports whether two objects are equal once server-managed
// metadata and status are stripped (used for drift detection on SSA dry-run output).
func Equivalent(a, b *unstructured.Unstructured) bool {
	return reflect.DeepEqual(compareObject(a), compareObject(b))
}
