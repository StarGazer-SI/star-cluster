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
