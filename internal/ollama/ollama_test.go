package ollama_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/StarGazer-SI/star-cluster/internal/ollama"
)

func TestPullModelsRefusesSilentDownloadWithoutConsent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	err := ollama.PullModelsWithConsent(context.Background(), srv.URL, []string{"qwen2.5vl:7b"}, false, nil)
	if !errors.Is(err, ollama.ErrModelDownloadConsentRequired) {
		t.Fatalf("expected ErrModelDownloadConsentRequired, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected zero HTTP calls when consent is false, got %d", hits.Load())
	}
}

func TestCheckLocalStatusDetectsMissingWithoutPulling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			t.Fatalf("unexpected request path %s during read-only check", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"models":[{"name":"nomic-embed-text:latest"}]}`))
	}))
	defer srv.Close()

	st := ollama.CheckLocalStatus(context.Background(), srv.URL+"/v1", "qwen2.5vl:7b", "nomic-embed-text")
	if !st.OllamaReachable {
		t.Fatal("expected OllamaReachable=true")
	}
	if len(st.MissingModels) != 1 || st.MissingModels[0].Name != "qwen2.5vl:7b" {
		t.Fatalf("expected only qwen2.5vl:7b missing, got %+v", st.MissingModels)
	}
}

func TestParseProcMeminfoGB(t *testing.T) {
	sample := "MemTotal:       32864256 kB\nMemFree:        12345678 kB\n"
	if got := ollama.ParseProcMeminfoGB(sample); got != 31 {
		t.Fatalf("expected 31 GB from MemTotal, got %d", got)
	}
	if got := ollama.ParseProcMeminfoGB("invalid"); got != 0 {
		t.Fatalf("expected 0 for invalid meminfo, got %d", got)
	}
}
