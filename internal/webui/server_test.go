package webui_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	starcluster "github.com/StarGazer-SI/star-cluster"
	"github.com/StarGazer-SI/star-cluster/internal/config"
	"github.com/StarGazer-SI/star-cluster/internal/manifest"
	"github.com/StarGazer-SI/star-cluster/internal/webui"
)

func newTestServer(t *testing.T) *webui.Server {
	t.Helper()
	data, err := starcluster.EmbeddedAssets.ReadFile("releases/tier0-manifest.json")
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	m, err := manifest.Parse(data)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	srv, err := webui.NewServer(t.TempDir(), 3001, m, config.Lockfile{ReleaseVersion: "0.1.0"}, false)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestOpsAPIRejectsUnauthenticatedRequests(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/ops/bootstrap", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized without token, got %d", rec.Code)
	}
}

func TestOpsModelPullRequiresExplicitConfirmation(t *testing.T) {
	srv := newTestServer(t)
	body := bytes.NewBufferString(`{"models":["qwen2.5vl:7b"],"confirmed":false}`)
	req := httptest.NewRequest(http.MethodPost, "/api/ops/models/pull", body)
	req.Header.Set("Authorization", "Bearer "+srv.Token)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when confirmed=false, got %d", rec.Code)
	}
}

func TestBootstrapReturnsDiscoveryAndUpgradeMetadata(t *testing.T) {
	srv := newTestServer(t)
	_ = config.SaveState(srv.RemHome, config.HostState{
		Initialized:    true,
		ReleaseVersion: "0.0.9",
		ActiveSlot:     "blue",
	})
	req := httptest.NewRequest(http.MethodGet, "/api/ops/bootstrap", nil)
	req.Header.Set("Authorization", "Bearer "+srv.Token)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`"discovery"`, `"installed_version":"0.0.9"`, `"target_version":"0.1.0"`, `"upgrade_available":true`} {
		if !bytes.Contains([]byte(body), []byte(want)) {
			t.Fatalf("expected bootstrap response to contain %s, got:\n%s", want, body)
		}
	}
}

func TestSaveConfigValidatesAndWritesMemorySeed(t *testing.T) {
	srv := newTestServer(t)

	// Invalid hysteresis must be rejected with 422
	badIntent := config.DefaultIntent()
	badIntent.Memory.ActiveStickyThreshold = 0.65
	badIntent.Memory.ReturnTopicThreshold = 0.72
	badPayload, _ := json.Marshal(map[string]any{"intent": badIntent})
	badReq := httptest.NewRequest(http.MethodPut, "/api/ops/config", bytes.NewReader(badPayload))
	badReq.Header.Set("Authorization", "Bearer "+srv.Token)
	badRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid memory thresholds, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// Valid memory config persists rem.yaml AND config/system-config.seed.json
	goodIntent := config.DefaultIntent()
	goodIntent.Memory.CompactionTokenThreshold = 6000
	goodIntent.Memory.GlobalMemoryTokenBudget = 550
	goodPayload, _ := json.Marshal(map[string]any{"intent": goodIntent})
	goodReq := httptest.NewRequest(http.MethodPut, "/api/ops/config", bytes.NewReader(goodPayload))
	goodReq.Header.Set("Authorization", "Bearer "+srv.Token)
	goodRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(goodRec, goodReq)
	if goodRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for valid memory config, got %d: %s", goodRec.Code, goodRec.Body.String())
	}

	seedPath := filepath.Join(srv.RemHome, "config", "system-config.seed.json")
	rawSeed, err := os.ReadFile(seedPath)
	if err != nil {
		t.Fatalf("expected seed file at %s: %v", seedPath, err)
	}
	if !bytes.Contains(rawSeed, []byte(`"compaction_token_threshold": 6000`)) {
		t.Fatalf("expected seed file to contain compaction_token_threshold 6000, got:\n%s", string(rawSeed))
	}
	if !bytes.Contains(rawSeed, []byte(`"global_memory_token_budget": 550`)) {
		t.Fatalf("expected seed file to contain global_memory_token_budget 550, got:\n%s", string(rawSeed))
	}
}
