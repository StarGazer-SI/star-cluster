package config_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	starcluster "github.com/StarGazer-SI/star-cluster"
	"github.com/StarGazer-SI/star-cluster/internal/config"
	"github.com/StarGazer-SI/star-cluster/internal/manifest"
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
	if offlineEnv["WORKSPACE_CLASSIFIER_LOCAL_FILES_ONLY"] != "true" {
		t.Fatalf("expected WORKSPACE_CLASSIFIER_LOCAL_FILES_ONLY=true in offline mode, got %q", offlineEnv["WORKSPACE_CLASSIFIER_LOCAL_FILES_ONLY"])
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

func TestMemorySeedConfigValidationRenderAndSnapshot(t *testing.T) {
	intent := config.DefaultIntent()
	intent.Memory.CompactionTokenThreshold = 5500
	intent.Memory.DefaultMaxBriefTokens = 1800
	intent.Memory.GlobalMemoryTokenBudget = 500
	intent.Memory.FolderMemoryTokenBudget = 750

	if err := config.ValidateMemoryConfig(intent.Memory); err != nil {
		t.Fatalf("expected valid memory config, got %v", err)
	}

	// Cross-field hysteresis invariant must reject active_sticky_threshold <= return_topic_threshold
	bad := intent.Memory
	bad.ActiveStickyThreshold = 0.70
	bad.ReturnTopicThreshold = 0.72
	if err := config.ValidateMemoryConfig(bad); err == nil {
		t.Fatal("expected ValidateMemoryConfig to reject active_sticky_threshold <= return_topic_threshold")
	}

	rawSeed, err := config.RenderSystemConfigSeed(intent)
	if err != nil {
		t.Fatalf("RenderSystemConfigSeed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawSeed, &parsed); err != nil {
		t.Fatalf("unmarshal seed JSON: %v", err)
	}
	sections := parsed["sections"].(map[string]any)
	mem := sections["memory.config"].(map[string]any)
	if int(mem["compaction_token_threshold"].(float64)) != 5500 {
		t.Fatalf("expected compaction_token_threshold=5500, got %v", mem["compaction_token_threshold"])
	}
	if int(mem["global_memory_token_budget"].(float64)) != 500 {
		t.Fatalf("expected global_memory_token_budget=500, got %v", mem["global_memory_token_budget"])
	}
	if int(mem["folder_memory_token_budget"].(float64)) != 750 {
		t.Fatalf("expected folder_memory_token_budget=750, got %v", mem["folder_memory_token_budget"])
	}

	// Rendered env must point SYSTEM_CONFIG_SEED_PATH at mounted config dir and pass Tier 0 manifest validation
	sec, _ := config.GenerateSecrets()
	lock := config.Lockfile{ReleaseVersion: "0.1.0", Images: map[string]string{}}
	remHome := t.TempDir()
	env := config.RenderEnvMap(intent, sec, lock, remHome)
	if env["SYSTEM_CONFIG_SEED_PATH"] != "/etc/rem/config/system-config.seed.json" {
		t.Fatalf("unexpected SYSTEM_CONFIG_SEED_PATH: %s", env["SYSTEM_CONFIG_SEED_PATH"])
	}
	mBytes, err := starcluster.EmbeddedAssets.ReadFile("releases/tier0-manifest.json")
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	m, err := manifest.Parse(mBytes)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if errs := m.ValidateEnvMap(env, true); len(errs) > 0 {
		t.Fatalf("expected RenderEnvMap with memory seed path to pass Tier 0 validation, got %v", errs)
	}

	// Snapshot & restore roundtrip must preserve config/system-config.seed.json
	if err := config.EnsureHomeLayout(remHome); err != nil {
		t.Fatalf("EnsureHomeLayout: %v", err)
	}
	if err := config.WriteSystemConfigSeed(remHome, intent); err != nil {
		t.Fatalf("WriteSystemConfigSeed: %v", err)
	}
	snapID, err := config.CreateSnapshot(remHome, config.HostState{ReleaseVersion: "0.1.0", ActiveSlot: "blue"})
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	// Overwrite seed with a different threshold, then restore snapshot
	intent.Memory.CompactionTokenThreshold = 9000
	if err := config.WriteSystemConfigSeed(remHome, intent); err != nil {
		t.Fatalf("WriteSystemConfigSeed overwrite: %v", err)
	}
	if err := config.RestoreSnapshot(remHome, snapID); err != nil {
		t.Fatalf("RestoreSnapshot: %v", err)
	}
	restored, err := os.ReadFile(filepath.Join(remHome, "config", "system-config.seed.json"))
	if err != nil {
		t.Fatalf("read restored seed: %v", err)
	}
	if string(restored) != string(rawSeed) {
		t.Fatalf("expected restored seed to match original snapshot")
	}
}
