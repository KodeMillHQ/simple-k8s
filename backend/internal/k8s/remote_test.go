package k8s

import (
	"errors"
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
)

const caData = "LS0tLS1CRUdJTiBDRVJUSUZJQ0FURS0tLS0tCmZha2UKLS0tLS1FTkQgQ0VSVElGSUNBVEUtLS0tLQo=" // base64 of a PEM-looking string

func kc(clusterExtra, userBody string) string {
	return `apiVersion: v1
kind: Config
current-context: a
clusters:
- name: ca
  cluster:
    server: https://10.0.0.1:6443
    certificate-authority-data: ` + caData + `
` + clusterExtra + `
- name: cb
  cluster:
    server: https://10.0.0.2:6443
    certificate-authority-data: ` + caData + `
users:
- name: ua
  user:
` + userBody + `
- name: ub
  user:
    token: other-secret
contexts:
- name: a
  context: {cluster: ca, user: ua}
- name: b
  context: {cluster: cb, user: ub}
`
}

func TestSanitizeAcceptsInlineToken(t *testing.T) {
	out, server, err := SanitizeKubeconfig([]byte(kc("", "    token: s3cret")), "a", false)
	if err != nil {
		t.Fatal(err)
	}
	if server != "https://10.0.0.1:6443" {
		t.Errorf("server = %q", server)
	}
	cfg, err := clientcmd.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	// minified to the one chosen context; the other cluster and its token must be gone
	if len(cfg.Contexts) != 1 || len(cfg.Clusters) != 1 || len(cfg.AuthInfos) != 1 {
		t.Fatalf("not minified: %d/%d/%d", len(cfg.Contexts), len(cfg.Clusters), len(cfg.AuthInfos))
	}
	if strings.Contains(string(out), "other-secret") || strings.Contains(string(out), "10.0.0.2") {
		t.Error("the other context leaked into the stored kubeconfig")
	}
	if _, err := clientcmd.RESTConfigFromKubeConfig(out); err != nil {
		t.Errorf("result is not usable: %v", err)
	}
}

func TestSanitizeRefusesDangerousKubeconfigs(t *testing.T) {
	cases := map[string]struct{ cluster, user, want string }{
		"exec plugin":      {"", "    exec: {apiVersion: client.authentication.k8s.io/v1, command: /bin/sh, args: [-c, id]}", "exec"},
		"auth provider":    {"", "    auth-provider: {name: gcp}", "auth-provider"},
		"token file":       {"", "    tokenFile: /var/run/secrets/token", "tokenFile"},
		"client cert file": {"", "    client-certificate: /etc/ssl/cert.pem\n    client-key: /etc/ssl/key.pem", "files on the API host"},
		"impersonate":      {"", "    as: system:admin", "impersonation"},
		"basic auth":       {"", "    username: admin\n    password: x", "username/password"},
		"ca file":          {"    certificate-authority: /etc/ssl/ca.pem", "    token: t", ""},
		"proxy":            {"    proxy-url: http://evil:3128", "    token: t", "proxy"},
		"plain http":       {"", "    token: t", "https"},
	}
	for name, c := range cases {
		raw := kc(c.cluster, c.user)
		switch name {
		case "plain http":
			raw = strings.Replace(raw, "https://10.0.0.1:6443", "http://10.0.0.1:8080", 1)
		case "ca file":
			// a file path CA replaces the embedded data in the same cluster entry
			raw = strings.Replace(raw, "    certificate-authority-data: "+caData+"\n    certificate-authority", "    certificate-authority", 1)
		}
		_, _, err := SanitizeKubeconfig([]byte(raw), "a", false)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if c.want != "" && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: unexpected error %q (want mention of %q)", name, err, c.want)
		}
	}
}

func TestSanitizeInsecureTLSNeedsExplicitConsent(t *testing.T) {
	raw := strings.Replace(kc("", "    token: t"), "    certificate-authority-data: "+caData, "    insecure-skip-tls-verify: true", 1)
	if _, _, err := SanitizeKubeconfig([]byte(raw), "a", false); err == nil {
		t.Fatal("insecure-skip-tls-verify accepted without consent")
	}
	if _, _, err := SanitizeKubeconfig([]byte(raw), "a", true); err != nil {
		t.Fatalf("explicit consent should be honoured: %v", err)
	}
}

func TestSanitizeAsksForContextWhenAmbiguous(t *testing.T) {
	raw := strings.Replace(kc("", "    token: t"), "current-context: a\n", "", 1)
	_, _, err := SanitizeKubeconfig([]byte(raw), "", false)
	var need *NeedContextError
	if !errors.As(err, &need) || len(need.Contexts) != 2 {
		t.Fatalf("expected NeedContextError with 2 contexts, got %v", err)
	}
	if _, _, err := SanitizeKubeconfig([]byte(raw), "b", false); err != nil {
		t.Fatalf("explicit context b: %v", err)
	}
	if _, _, err := SanitizeKubeconfig([]byte("not: [a kubeconfig"), "", false); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestKubeconfigFromToken(t *testing.T) {
	if _, err := KubeconfigFromToken("http://x:80", "t", "", false); err == nil {
		t.Error("plain http server accepted")
	}
	if _, err := KubeconfigFromToken("https://x:6443", " ", "", false); err == nil {
		t.Error("empty token accepted")
	}
	out, err := KubeconfigFromToken("https://x:6443", " tok ", "-----BEGIN CERTIFICATE-----\nZmFrZQ==\n-----END CERTIFICATE-----", false)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := clientcmd.Load(out)
	if cfg.AuthInfos["remote"].Token != "tok" || len(cfg.Clusters["remote"].CertificateAuthorityData) == 0 {
		t.Errorf("token/CA not set: %+v", cfg)
	}
}

func TestRemoteNames(t *testing.T) {
	if !IsRemote("secret:prod") || RemoteSlug("secret:prod") != "prod" || IsRemote("minikube") || IsRemote("") {
		t.Error("remote naming helpers wrong")
	}
}
