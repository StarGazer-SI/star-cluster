package manifest_test

import (
	"errors"
	"testing"

	starcluster "github.com/StarGazer-SI/star-cluster"
	"github.com/StarGazer-SI/star-cluster/internal/manifest"
)

func loadTestManifest(t *testing.T) *manifest.Manifest {
	t.Helper()
	data, err := starcluster.EmbeddedAssets.ReadFile("releases/tier0-manifest.json")
	if err != nil {
		t.Fatalf("read embedded manifest: %v", err)
	}
	m, err := manifest.Parse(data)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	return m
}

func TestManifestRejectsTierMinus1Keys(t *testing.T) {
	m := loadTestManifest(t)
	if len(m.Tier0EnvVars) < 90 {
		t.Fatalf("expected >= 90 tier0 vars, got %d", len(m.Tier0EnvVars))
	}
	err := m.ValidateMutation("CRAG_MIN_CONFIDENCE", false, false)
	if !errors.Is(err, manifest.ErrTierMinus1Forbidden) {
		t.Fatalf("expected ErrTierMinus1Forbidden, got %v", err)
	}
}

func TestManifestIndexBoundLockAndKeyRotation(t *testing.T) {
	m := loadTestManifest(t)

	// Allowed before initial deploy
	if err := m.ValidateMutation("EMBEDDING_MODEL_NAME", false, false); err != nil {
		t.Fatalf("expected EMBEDDING_MODEL_NAME allowed pre-init, got %v", err)
	}

	// Blocked post-init without --force-reindex-ack
	err := m.ValidateMutation("EMBEDDING_MODEL_NAME", true, false)
	if !errors.Is(err, manifest.ErrIndexBoundLocked) {
		t.Fatalf("expected ErrIndexBoundLocked post-init, got %v", err)
	}

	// Allowed post-init WITH --force-reindex-ack
	if err := m.ValidateMutation("EMBEDDING_MODEL_NAME", true, true); err != nil {
		t.Fatalf("expected EMBEDDING_MODEL_NAME allowed with ack, got %v", err)
	}

	// Rotating EMBEDDING_MODEL_API_KEY must remain allowed post-init without ack
	if err := m.ValidateMutation("EMBEDDING_MODEL_API_KEY", true, false); err != nil {
		t.Fatalf("expected EMBEDDING_MODEL_API_KEY rotation allowed post-init, got %v", err)
	}
}

func TestIndexBoundFingerprintIgnoresAPIKeyRotation(t *testing.T) {
	base := map[string]string{
		"EMBEDDING_MODEL_NAME":         "nomic-embed-text",
		"EMBEDDING_DIMENSIONS":         "768",
		"EMBEDDING_MODEL_API_KEY":      "old-secret",
		"SPARSE_ENABLED":               "true",
		"QDRANT_COLLECTION_PREFIX":     "rem_ai",
		"MCP_TOOLS_COLLECTION_NAME":    "mcp_tools_catalog",
	}
	rotated := map[string]string{
		"EMBEDDING_MODEL_NAME":         "nomic-embed-text",
		"EMBEDDING_DIMENSIONS":         "768",
		"EMBEDDING_MODEL_API_KEY":      "new-secret",
		"SPARSE_ENABLED":               "true",
		"QDRANT_COLLECTION_PREFIX":     "rem_ai",
		"MCP_TOOLS_COLLECTION_NAME":    "mcp_tools_catalog",
	}
	if manifest.IndexBoundFingerprint(base) != manifest.IndexBoundFingerprint(rotated) {
		t.Fatal("expected API key rotation to preserve index-bound fingerprint")
	}

	rotated["EMBEDDING_MODEL_NAME"] = "text-embedding-3-large"
	if manifest.IndexBoundFingerprint(base) == manifest.IndexBoundFingerprint(rotated) {
		t.Fatal("expected model change to alter index-bound fingerprint")
	}
}
