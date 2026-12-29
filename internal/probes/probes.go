package probes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/StarGazer-SI/star-cluster/internal/config"
)

// 1x1 transparent PNG (67 bytes) for multimodal LLM vision verification (ADR D15).
const oneByOnePNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII="

type Result struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Status      string `json:"status"` // ready | pending | error | idle
	Detail      string `json:"detail"`
	Remediation string `json:"remediation,omitempty"`
}

func RunAll(ctx context.Context, intent config.ClusterIntent) []Result {
	results := []Result{
		checkDocker(ctx),
	}

	if intent.Services.Postgres.Mode == config.ModeExternal {
		results = append(results, checkTCPURL("postgres", "PostgreSQL (External)", intent.Services.Postgres.ExternalURL, "5432"))
	} else {
		results = append(results, Result{ID: "postgres", Label: "PostgreSQL", Status: "ready", Detail: "Auto-managed container profile (postgres:16-alpine)"})
	}

	if intent.Services.Redis.Mode == config.ModeExternal {
		results = append(results, checkTCPURL("redis", "Redis (External)", intent.Services.Redis.ExternalURL, "6379"))
	} else {
		results = append(results, Result{ID: "redis", Label: "Redis", Status: "ready", Detail: "Auto-managed container profile (redis:7-alpine)"})
	}

	if intent.Services.Qdrant.Mode == config.ModeExternal {
		results = append(results, checkHTTPHealth(ctx, "qdrant", "Qdrant (External)", strings.TrimRight(intent.Services.Qdrant.ExternalURL, "/")+"/collections", intent.Services.Qdrant.APIKey, "api-key"))
	} else {
		results = append(results, Result{ID: "qdrant", Label: "Qdrant Vector Store", Status: "ready", Detail: "Auto-managed container profile (qdrant)"})
	}

	if intent.Services.S3.Mode == config.ModeExternal {
		if strings.TrimSpace(intent.Services.S3.EndpointURL) != "" {
			results = append(results, checkTCPURL("s3", "Object Storage (External S3)", intent.Services.S3.EndpointURL, "443"))
		} else {
			results = append(results, Result{ID: "s3", Label: "Object Storage (AWS S3)", Status: "ready", Detail: fmt.Sprintf("Native AWS S3 bucket %s (%s)", intent.Services.S3.Bucket, intent.Services.S3.Region)})
		}
	} else {
		results = append(results, Result{ID: "s3", Label: "Object Storage (MinIO)", Status: "ready", Detail: fmt.Sprintf("Auto-managed MinIO + DuckDB backend=%s", intent.Services.DuckDB.Backend)})
	}

	if intent.Services.LLM.Mode == config.ModeExternal {
		results = append(results, CheckVisionLLM(ctx, intent.Services.LLM.ProviderURL, intent.Services.LLM.APIKey, intent.Services.LLM.MainModel))
	} else {
		results = append(results, Result{ID: "vision", Label: "Multimodal LLM (Ollama)", Status: "pending", Detail: fmt.Sprintf("Local Ollama model %s — run model check or deploy to verify vision", intent.Services.LLM.MainModel)})
	}

	if intent.Services.Embeddings.Mode == config.ModeExternal {
		embURL, embKey := resolveExternalEmbeddingProvider(intent)
		results = append(results, CheckEmbeddings(ctx, embURL, embKey, intent.Services.Embeddings.Model, intent.Services.Embeddings.Dimensions, intent.Services.Embeddings.SendDimensions))
	} else {
		results = append(results, Result{ID: "embeddings", Label: "Embeddings (Ollama)", Status: "ready", Detail: fmt.Sprintf("Local Ollama embedding model %s", intent.Services.Embeddings.Model)})
	}

	if intent.Services.Reranker.Enabled {
		backend := strings.TrimSpace(intent.Services.Reranker.Backend)
		if backend == "" {
			backend = "litellm_rerank"
		}
		if backend == "local_cross_encoder" {
			results = append(results, Result{
				ID:     "reranker",
				Label:  "Reranker (Local Cross-Encoder)",
				Status: "ready",
				Detail: fmt.Sprintf("Configured model %s (loads on container start)", intent.Services.Reranker.Model),
			})
		} else if strings.TrimSpace(intent.Services.Reranker.ProviderURL) != "" {
			results = append(results, checkTCPURL("reranker", "Reranker ("+backend+")", resolveHostReachableURL(intent.Services.Reranker.ProviderURL), "443"))
		} else {
			results = append(results, Result{
				ID:          "reranker",
				Label:       "Reranker (" + backend + ")",
				Status:      "error",
				Detail:      "Reranker is enabled but RERANKER_MODEL_PROVIDER_URL is blank",
				Remediation: "Enter the Reranker endpoint URL in the Models tab or disable Reranker.",
			})
		}
	}

	return results
}

func resolveExternalEmbeddingProvider(intent config.ClusterIntent) (string, string) {
	embURL := strings.TrimSpace(intent.Services.Embeddings.ProviderURL)
	embKey := strings.TrimSpace(intent.Services.Embeddings.APIKey)
	if (embURL == "" || embURL == "http://ollama:11434/v1") && intent.Services.LLM.Mode == config.ModeExternal {
		embURL = strings.TrimSpace(intent.Services.LLM.ProviderURL)
		if embKey == "" {
			embKey = strings.TrimSpace(intent.Services.LLM.APIKey)
		}
	}
	return embURL, embKey
}

func checkDocker(ctx context.Context) Result {
	cmd := exec.CommandContext(ctx, "docker", "compose", "version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Result{
			ID:          "docker",
			Label:       "Docker & Compose v2",
			Status:      "error",
			Detail:      "Docker Compose v2 not available",
			Remediation: "Install Docker Desktop or Docker Engine + docker-compose-plugin.",
		}
	}
	if err := exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}").Run(); err != nil {
		return Result{
			ID:          "docker",
			Label:       "Docker & Compose v2",
			Status:      "error",
			Detail:      "Docker is installed, but the Docker Engine daemon is not running",
			Remediation: "Start Docker Desktop (or `systemctl start docker` on Linux) and wait for the engine to finish starting.",
		}
	}
	return Result{
		ID:     "docker",
		Label:  "Docker & Compose v2",
		Status: "ready",
		Detail: strings.TrimSpace(string(out)) + " (daemon running)",
	}
}

func checkTCPURL(id, label, rawURL, defaultPort string) Result {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return Result{ID: id, Label: label, Status: "error", Detail: "Invalid URL", Remediation: "Check URL scheme, host, and port."}
	}
	port := u.Port()
	if port == "" {
		port = defaultPort
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), port), 4*time.Second)
	if err != nil {
		return Result{ID: id, Label: label, Status: "error", Detail: err.Error(), Remediation: "Verify host firewall, credentials, and network reachability."}
	}
	_ = conn.Close()
	return Result{ID: id, Label: label, Status: "ready", Detail: fmt.Sprintf("TCP reachable at %s:%s", u.Hostname(), port)}
}

func checkHTTPHealth(ctx context.Context, id, label, endpoint, secret, headerName string) Result {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Result{ID: id, Label: label, Status: "error", Detail: err.Error()}
	}
	if secret != "" && headerName != "" {
		req.Header.Set(headerName, secret)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Result{ID: id, Label: label, Status: "error", Detail: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return Result{ID: id, Label: label, Status: "error", Detail: fmt.Sprintf("HTTP %d from %s", resp.StatusCode, endpoint)}
	}
	return Result{ID: id, Label: label, Status: "ready", Detail: fmt.Sprintf("HTTP %d OK", resp.StatusCode)}
}

func resolveHostReachableURL(rawURL string) string {
	return strings.ReplaceAll(strings.TrimSpace(rawURL), "host.docker.internal", "127.0.0.1")
}

// CheckVisionLLM executes the lightweight 1x1 PNG multimodal probe (ADR D15).
func CheckVisionLLM(ctx context.Context, baseURL, apiKey, model string) Result {
	endpoint := strings.TrimRight(resolveHostReachableURL(baseURL), "/") + "/chat/completions"
	payload := map[string]any{
		"model":       model,
		"max_tokens":  16,
		"temperature": 0.0,
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": "Reply ok."},
					{"type": "image_url", "image_url": map[string]string{"url": "data:image/png;base64," + oneByOnePNGBase64}},
				},
			},
		},
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return Result{ID: "vision", Label: "Multimodal Vision Probe", Status: "error", Detail: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Result{ID: "vision", Label: "Multimodal Vision Probe", Status: "error", Detail: err.Error(), Remediation: "Verify LLM_PROVIDER_URL and network access."}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		errSnippet := readSnippet(resp.Body, 240)
		return Result{
			ID:          "vision",
			Label:       "Multimodal Vision Probe",
			Status:      "error",
			Detail:      fmt.Sprintf("Model %s rejected 1x1 PNG vision probe (HTTP %d): %s", model, resp.StatusCode, errSnippet),
			Remediation: "Rem requires a vision-capable multimodal model (e.g. gpt-4o-mini, gemini-2.5-flash, qwen2.5vl:7b).",
		}
	}
	return Result{ID: "vision", Label: "Multimodal Vision Probe", Status: "ready", Detail: fmt.Sprintf("Model %s accepted 1x1 PNG multimodal input", model)}
}

// CheckEmbeddings verifies the embedding provider and inspects vector dimensionality.
func CheckEmbeddings(ctx context.Context, baseURL, apiKey, model, expectedDim string, sendDims bool) Result {
	endpoint := strings.TrimRight(resolveHostReachableURL(baseURL), "/") + "/embeddings"
	payload := map[string]any{"model": model, "input": "healthcheck"}
	expectedDimInt := 0
	if trimmed := strings.TrimSpace(expectedDim); trimmed != "" {
		parsed, err := strconv.Atoi(trimmed)
		if err != nil || parsed <= 0 {
			return Result{
				ID:          "embeddings",
				Label:       "Embeddings Probe",
				Status:      "error",
				Detail:      fmt.Sprintf("Invalid EMBEDDING_DIMENSIONS value %q (must be a positive integer or blank)", expectedDim),
				Remediation: "Leave Embedding Dimensions blank to auto-detect, or enter a positive integer.",
			}
		}
		expectedDimInt = parsed
		if sendDims {
			payload["dimensions"] = expectedDimInt
		}
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return Result{ID: "embeddings", Label: "Embeddings Probe", Status: "error", Detail: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Result{ID: "embeddings", Label: "Embeddings Probe", Status: "error", Detail: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		errSnippet := readSnippet(resp.Body, 240)
		return Result{ID: "embeddings", Label: "Embeddings Probe", Status: "error", Detail: fmt.Sprintf("HTTP %d from %s: %s", resp.StatusCode, endpoint, errSnippet)}
	}
	var body struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	dim := 0
	if len(body.Data) > 0 {
		dim = len(body.Data[0].Embedding)
	}
	if expectedDimInt > 0 && dim > 0 && dim != expectedDimInt {
		return Result{
			ID:          "embeddings",
			Label:       "Embeddings Probe",
			Status:      "error",
			Detail:      fmt.Sprintf("Dimension mismatch: configured EMBEDDING_DIMENSIONS=%d, but model %s returned %d dims", expectedDimInt, model, dim),
			Remediation: fmt.Sprintf("Clear Embedding Dimensions to auto-detect (%d), update it to %d, or enable 'Send dimensions' if your provider supports Matryoshka truncation.", dim, dim),
		}
	}
	return Result{ID: "embeddings", Label: "Embeddings Probe", Status: "ready", Detail: fmt.Sprintf("Model %s OK (detected %d dims)", model, dim)}
}

func readSnippet(r io.Reader, limit int64) string {
	b, _ := io.ReadAll(io.LimitReader(r, limit))
	return strings.TrimSpace(string(b))
}

// WaitForReady polls GET /ready until HTTP 200 or context timeout.
func WaitForReady(ctx context.Context, readyURL string, headerName, headerVal string) error {
	client := &http.Client{Timeout: 5 * time.Second}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, readyURL, nil)
		if err == nil {
			if headerName != "" && headerVal != "" {
				req.Header.Set(headerName, headerVal)
			}
			resp, err := client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for %s: %w", readyURL, ctx.Err())
		case <-ticker.C:
		}
	}
}
