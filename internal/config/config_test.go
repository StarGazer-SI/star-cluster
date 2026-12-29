package config_test

import (
	"encoding/base64"
	"testing"

	"github.com/StarGazer-SI/star-cluster/internal/config"
)

func TestGenerateSecretsProducesValidFernetKey(t *testing.T) {
	sec, err := config.GenerateSecrets()
	if err != nil {
		t.Fatalf("GenerateSecrets: %v", err)
	}
	if sec.AccessJWTSecret == sec.RefreshJWTSecret {
		t.Fatal("access and refresh JWT secrets must be distinct")
	}
	raw, err := base64.URLEncoding.DecodeString(sec.MCPEncryptionKey)
	if err != nil {
		t.Fatalf("MCP_CREDENTIAL_ENCRYPTION_KEY is not valid urlsafe base64: %v", err)
	}
	if len(raw) != 32 {
		t.Fatalf("expected 32-byte Fernet key, got %d bytes", len(raw))
	}
}

func TestRenderEnvMapDefaultsAndSplitHorizon(t *testing.T) {
	intent := config.DefaultIntent()
	intent.Domain = "rem.example.com"
	sec, _ := config.GenerateSecrets()
	lock := config.Lockfile{
		ReleaseVersion: "0.1.0",
		Images: map[string]string{
			"rem_slim":    "ghcr.io/stargazer-si/rem:v0.1.0",
			"rem_offline": "ghcr.io/stargazer-si/rem:v0.1.0-offline",
			"rem_web":     "ghcr.io/stargazer-si/rem-web:v0.1.0",
		},
	}

	env := config.RenderEnvMap(intent, sec, lock, "/opt/rem")
	if env["DUCKDB_BACKEND"] != "s3_parquet" {
		t.Fatalf("expected default DUCKDB_BACKEND=s3_parquet, got %s", env["DUCKDB_BACKEND"])
	}
	if env["COOKIE_SECURE"] != "true" {
		t.Fatalf("expected COOKIE_SECURE=true for custom domain, got %s", env["COOKIE_SECURE"])
	}
	if env["S3_PUBLIC_ENDPOINT_URL"] != "https://s3.rem.example.com" {
		t.Fatalf("expected MinIO split-horizon subdomain, got %s", env["S3_PUBLIC_ENDPOINT_URL"])
	}
	if env["LLM_API_KEY"] != "" {
		t.Fatalf("expected blank LLM_API_KEY in managed Ollama mode for D20 auto-detect, got %q", env["LLM_API_KEY"])
	}
	if env["RUN_MIGRATIONS_ON_START"] != "false" {
		t.Fatalf("expected RUN_MIGRATIONS_ON_START=false for dedicated migrate job")
	}
	if env["EMBEDDING_DIMENSIONS"] != "" {
		t.Fatalf("expected blank default EMBEDDING_DIMENSIONS for auto-detect, got %q", env["EMBEDDING_DIMENSIONS"])
	}
	if _, exists := env["DOCLING_ARTIFACTS_PATH"]; exists {
		t.Fatalf("expected DOCLING_ARTIFACTS_PATH to be omitted in online/slim mode, got %q", env["DOCLING_ARTIFACTS_PATH"])
	}

	intent.OfflineMode = true
	offlineEnv := config.RenderEnvMap(intent, sec, lock, "/opt/rem")
	if offlineEnv["DOCLING_ARTIFACTS_PATH"] != "/app/.cache/docling" {
		t.Fatalf("expected /app/.cache/docling in offline mode, got %q", offlineEnv["DOCLING_ARTIFACTS_PATH"])
	}
}

func TestLANAndLocalhostHTTPClassificationAndEnv(t *testing.T) {
	plainCases := []string{
		"",
		"localhost",
		"127.0.0.1",
		"::1",
		"192.168.1.50",
		"10.0.0.12",
		"172.16.4.8",
		"100.64.1.25",
		"rem-server.local",
		"rem.lan",
		"rem-box",
	}
	for _, host := range plainCases {
		if !config.IsPlainHTTPDomain(host) {
			t.Fatalf("expected %q to be classified as plain HTTP local/LAN host", host)
		}
	}

	httpsCases := []string{
		"rem.example.com",
		"app.company.co.uk",
		"8.8.8.8",
	}
	for _, host := range httpsCases {
		if config.IsPlainHTTPDomain(host) {
			t.Fatalf("expected %q to require HTTPS (non-local/LAN)", host)
		}
	}

	intent := config.DefaultIntent()
	intent.Domain = "192.168.1.50"
	intent.HTTPPort = 8080
	sec, _ := config.GenerateSecrets()
	lock := config.Lockfile{ReleaseVersion: "0.1.0", Images: map[string]string{}}

	env := config.RenderEnvMap(intent, sec, lock, "/opt/rem")
	if env["COOKIE_SECURE"] != "false" {
		t.Fatalf("expected COOKIE_SECURE=false for LAN IP, got %s", env["COOKIE_SECURE"])
	}
	if env["CORS_PROD_ORIGIN"] != "http://localhost:8080,http://192.168.1.50:8080" {
		t.Fatalf("unexpected LAN CORS_PROD_ORIGIN: %s", env["CORS_PROD_ORIGIN"])
	}
	if env["S3_PUBLIC_ENDPOINT_URL"] != "http://192.168.1.50:8080" {
		t.Fatalf("expected same-origin Caddy S3 endpoint for LAN, got %s", env["S3_PUBLIC_ENDPOINT_URL"])
	}
	if env["REM_MINIO_BIND"] != "127.0.0.1" {
		t.Fatalf("expected MinIO bind to stay private on 127.0.0.1, got %s", env["REM_MINIO_BIND"])
	}
}
