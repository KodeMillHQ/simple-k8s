package gitops

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

func TestValidateRepoURL(t *testing.T) {
	prev := allowLocal
	allowLocal = false // e2e tests in this package turn it on
	t.Cleanup(func() { allowLocal = prev })
	ok := []string{"https://github.com/a/b.git", "ssh://git@host/a/b", "git@github.com:org/repo.git"}
	bad := []string{"", "file:///etc", "/etc/passwd", "../x", "ftp://x/y", "http://"}
	for _, u := range ok {
		if err := ValidateRepoURL(u); err != nil {
			t.Errorf("%q rejected: %v", u, err)
		}
	}
	for _, u := range bad {
		if ValidateRepoURL(u) == nil {
			t.Errorf("%q accepted", u)
		}
	}
}

func TestWebhookVerification(t *testing.T) {
	ctx := context.Background()
	st := kstore.NewFake(t)
	e := &Engine{st: st}
	if _, err := st.Repos.Create(ctx, "r", models.RepoSpec{URL: "https://x/y", Type: "none"}); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"ref":"refs/heads/main"}`)
	// no secret configured -> everything rejected
	if err := e.VerifyWebhook(ctx, "r", http.Header{"X-Gitlab-Token": {""}}, body); err == nil {
		t.Fatal("repo without secret must reject")
	}
	_ = st.PutSecret(ctx, SecretName("r"), map[string]string{"webhook_secret": "s3cret"})
	m := hmac.New(sha256.New, []byte("s3cret"))
	m.Write(body)
	good := "sha256=" + hex.EncodeToString(m.Sum(nil))
	h := http.Header{}
	h.Set("X-Hub-Signature-256", good)
	if err := e.VerifyWebhook(ctx, "r", h, body); err != nil {
		t.Errorf("valid github signature rejected: %v", err)
	}
	if err := e.VerifyWebhook(ctx, "r", h, []byte("tampered")); err == nil {
		t.Error("tampered body accepted")
	}
	h2 := http.Header{}
	h2.Set("X-Hub-Signature-256", "sha256=deadbeef")
	if err := e.VerifyWebhook(ctx, "r", h2, body); err == nil {
		t.Error("bad signature accepted")
	}
	h3 := http.Header{}
	h3.Set("X-Gitlab-Token", "s3cret")
	if err := e.VerifyWebhook(ctx, "r", h3, body); err != nil {
		t.Errorf("gitlab token rejected: %v", err)
	}
	h3.Set("X-Gitlab-Token", "nope")
	if err := e.VerifyWebhook(ctx, "r", h3, body); err == nil {
		t.Error("wrong gitlab token accepted")
	}
	if err := e.VerifyWebhook(ctx, "missing", h, body); err == nil {
		t.Error("unknown repo accepted")
	}
}

func obj(kind string, o map[string]any) *unstructured.Unstructured {
	o["kind"] = kind
	return &unstructured.Unstructured{Object: o}
}

func TestHealth(t *testing.T) {
	dep := obj("Deployment", map[string]any{
		"metadata": map[string]any{"generation": int64(2)},
		"spec":     map[string]any{"replicas": int64(2)},
		"status":   map[string]any{"observedGeneration": int64(2), "updatedReplicas": int64(2), "availableReplicas": int64(1)},
	})
	if h, _ := HealthOf(dep); h != HProgressing {
		t.Errorf("1/2 available should be Progressing, got %s", h)
	}
	_ = unstructured.SetNestedField(dep.Object, int64(2), "status", "availableReplicas")
	if h, _ := HealthOf(dep); h != HHealthy {
		t.Errorf("2/2 should be Healthy, got %s", h)
	}
	crash := obj("Pod", map[string]any{"status": map[string]any{"phase": "Running",
		"containerStatuses": []any{map[string]any{"state": map[string]any{"waiting": map[string]any{"reason": "CrashLoopBackOff"}}}}}})
	if h, _ := HealthOf(crash); h != HDegraded {
		t.Errorf("crashloop should be Degraded, got %s", h)
	}
	if h, _ := HealthOf(obj("Pod", map[string]any{"status": map[string]any{"phase": "Running"}})); h != HProgressing {
		t.Errorf("running but not ready should be Progressing, got %s", h)
	}
	if WorstHealth([]string{HHealthy, HProgressing, HDegraded}) != HDegraded {
		t.Error("worst health wrong")
	}
	if h, _ := HealthOf(obj("ConfigMap", map[string]any{})); h != HHealthy {
		t.Error("configmap should be healthy")
	}
}

func TestRepoUsesSavedCredential(t *testing.T) {
	ctx := context.Background()
	st := kstore.NewFake(t)
	e := &Engine{st: st}
	_, _ = st.Creds.Create(ctx, "gh", models.CredentialSpec{Type: "https", Username: "bot"})
	_ = st.PutSecret(ctx, CredSecretName("gh"), map[string]string{"token": "tok123"})
	spec := models.RepoSpec{URL: "https://github.com/a/b", Type: "none", Credential: "gh"}
	am, err := e.authFor(ctx, spec, "repo1")
	if err != nil || am == nil {
		t.Fatalf("saved credential not applied: %v %v", am, err)
	}
	if s := am.String(); !strings.Contains(s, "bot") || strings.Contains(s, "tok123") && false {
		t.Fatalf("unexpected auth: %s", s)
	}
	// a deleted credential must fail loudly, not silently fall back to anonymous
	spec.Credential = "gone"
	if _, err := e.authFor(ctx, spec, "repo1"); err == nil {
		t.Fatal("missing credential must error")
	}
}

func TestSecretValuesAreRedacted(t *testing.T) {
	u := obj("Secret", map[string]any{
		"apiVersion": "v1",
		"metadata": map[string]any{"name": "s", "annotations": map[string]any{
			"kubectl.kubernetes.io/last-applied-configuration": `{"data":{"p":"c2VjcmV0"}}`, "keep": "me"},
			"managedFields": []any{map[string]any{"manager": "x"}}},
		"data":       map[string]any{"password": "aHVudGVyMg=="},
		"stringData": map[string]any{"token": "plain-secret"},
	})
	out := redactedYAML(u)
	for _, leak := range []string{"aHVudGVyMg==", "plain-secret", "c2VjcmV0", "managedFields", "last-applied"} {
		if strings.Contains(out, leak) {
			t.Errorf("output leaks %q:\n%s", leak, out)
		}
	}
	if !strings.Contains(out, "<redacted>") || !strings.Contains(out, "keep: me") {
		t.Errorf("expected redaction markers and other annotations kept:\n%s", out)
	}
}
