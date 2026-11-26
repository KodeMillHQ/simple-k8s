package gitops

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
)

var ErrBadSignature = errors.New("invalid webhook signature")

// VerifyWebhook checks a push event against the repository's webhook secret.
// Supported: GitHub / Gitea (HMAC-SHA256) and GitLab (shared token).
// A repository without a secret rejects all webhooks.
func (e *Engine) VerifyWebhook(ctx context.Context, repo string, hdr http.Header, body []byte) error {
	if _, ok := e.st.Repos.Get(repo); !ok {
		return ErrBadSignature // do not reveal which repos exist
	}
	sec, err := e.st.GetSecret(ctx, SecretName(repo))
	secret := sec["webhook_secret"]
	if err != nil || secret == "" {
		return ErrBadSignature
	}
	if sig := hdr.Get("X-Hub-Signature-256"); sig != "" {
		return checkHMAC(secret, body, strings.TrimPrefix(sig, "sha256="))
	}
	if sig := hdr.Get("X-Gitea-Signature"); sig != "" {
		return checkHMAC(secret, body, sig)
	}
	if tok := hdr.Get("X-Gitlab-Token"); tok != "" {
		if subtle.ConstantTimeCompare([]byte(tok), []byte(secret)) == 1 {
			return nil
		}
	}
	return ErrBadSignature
}

func checkHMAC(secret string, body []byte, hexSig string) error {
	want, err := hex.DecodeString(hexSig)
	if err != nil {
		return ErrBadSignature
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	if !hmac.Equal(m.Sum(nil), want) {
		return ErrBadSignature
	}
	return nil
}
