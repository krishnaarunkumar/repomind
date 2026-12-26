package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitHubIsAllOrNothing(t *testing.T) {
	names := []string{"REPOMIND_GITHUB_APP_ID", "REPOMIND_GITHUB_CLIENT_ID", "REPOMIND_GITHUB_CLIENT_SECRET", "REPOMIND_GITHUB_PRIVATE_KEY_FILE"}
	for _, name := range append(names, "REPOMIND_GITHUB_WEBHOOK_SECRET") {
		t.Setenv(name, "")
	}
	if g, err := loadGitHub(); g != nil || err != nil {
		t.Fatalf("without settings: %v %v", g, err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		t.Setenv(name, file)
	}
	if g, err := loadGitHub(); err != nil || g == nil || !g.Key.Equal(key) {
		t.Fatalf("with all settings: %v", err)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "")
			if _, err := loadGitHub(); err == nil || !strings.Contains(err.Error(), "all of them or none") {
				t.Fatalf("one is missing: %v", err)
			}
		})
	}
	t.Setenv(names[0], "")
	t.Setenv(names[1], "")
	t.Setenv(names[2], "")
	t.Setenv(names[3], "")
	t.Setenv("REPOMIND_GITHUB_WEBHOOK_SECRET", "alone")
	if _, err := loadGitHub(); err == nil {
		t.Fatal("a webhook secret alone was accepted")
	}
}

func TestPublicURL(t *testing.T) {
	t.Setenv("REPOMIND_DATABASE_URL", "postgres://x")
	for value, ok := range map[string]bool{
		"": true, "https://repomind.example": true, "http://127.0.0.1:8080/": true,
		"repomind.example": false, "javascript:alert(1)": false, "http://localhost:8080/app": false,
	} {
		t.Setenv("REPOMIND_PUBLIC_URL", value)
		_, err := Load()
		if complains := err != nil && strings.Contains(err.Error(), "REPOMIND_PUBLIC_URL"); complains == ok {
			t.Errorf("%q: %v", value, err)
		}
	}
}
