package webui_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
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
