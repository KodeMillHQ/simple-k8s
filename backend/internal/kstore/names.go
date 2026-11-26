package kstore

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

var nonDNS = regexp.MustCompile(`[^a-z0-9.-]+`)

// Slug turns an arbitrary display name into a DNS-1123 subdomain.
func Slug(s string) string {
	s = nonDNS.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
	s = strings.Trim(s, "-.")
	if len(s) > 100 {
		s = strings.Trim(s[:100], "-.")
	}
	return s
}

// UserName is the deterministic CR name for an email, which makes email
// uniqueness a property of the API server (create conflicts).
func UserName(email string) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return "u-" + hex.EncodeToString(h[:])[:24]
}

func UserSecretName(crName string) string { return "user-" + crName }

func BindingName(cluster, role string) string { return cluster + "." + role }

func HashToken(plain string) string {
	h := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(h[:])
}
