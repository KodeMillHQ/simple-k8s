package config

import "testing"

func TestProductionRefusesWeakJWTSecret(t *testing.T) {
	weak := []string{DevJWTSecret, "short", ""}
	for _, s := range weak {
		if err := (Config{Env: "production", JWTSecret: s}).Validate(); err == nil {
			t.Errorf("production accepted weak secret %q", s)
		}
	}
	if err := (Config{Env: "production", JWTSecret: "0123456789abcdef0123456789abcdef"}).Validate(); err != nil {
		t.Errorf("strong secret rejected: %v", err)
	}
	if err := (Config{Env: "development", JWTSecret: DevJWTSecret}).Validate(); err != nil {
		t.Errorf("development must allow the default: %v", err)
	}
}
