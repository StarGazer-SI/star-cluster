package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var ErrModelDownloadConsentRequired = errors.New("missing local Ollama models require explicit user confirmation before downloading")

type HardwareProfile struct {
	GPUName              string  `json:"gpu_name"`
	VRAMGB               int     `json:"vram_gb"`
	RAMGB                int     `json:"ram_gb"`
	Tier                 string  `json:"tier"` // high_vram | medium_vram | cpu_fallback
	RecommendedLLM       string  `json:"recommended_llm"`
	RecommendedLLMSizeGB float64 `json:"recommended_llm_size_gb"`
	RecommendedEmbed     string  `json:"recommended_embed"`
	RecommendedEmbedSize float64 `json:"recommended_embed_size_gb"`
	RecommendedEmbedDim  int     `json:"recommended_embed_dim"`
}

type MissingModel struct {
	Name            string  `json:"name"`
	Role            string  `json:"role"` // multimodal_llm | embedding
	EstimatedSizeGB float64 `json:"estimated_size_gb"`
}

type LocalModelStatus struct {
	OllamaReachable bool            `json:"ollama_reachable"`
	InstalledModels []string        `json:"installed_models"`
	MissingModels   []MissingModel  `json:"missing_models"`
	Hardware        HardwareProfile `json:"hardware"`
}

// DetectHardware probes NVIDIA GPU VRAM (via nvidia-smi) and host RAM to size recommendations.
func DetectHardware() HardwareProfile {
	profile := HardwareProfile{
		GPUName:              "CPU-only (no dedicated GPU detected)",
		VRAMGB:               0,
		RAMGB:                detectRAMGB(),
		Tier:                 "cpu_fallback",
		RecommendedLLM:       "gemma3:4b",
		RecommendedLLMSizeGB: 3.3,
		RecommendedEmbed:     "nomic-embed-text",
		RecommendedEmbedSize: 0.27,
		RecommendedEmbedDim:  768,
	}

	if gpu, vram := detectNvidiaGPU(); vram > 0 {
		profile.GPUName = gpu
		profile.VRAMGB = vram
		if vram >= 16 {
			profile.Tier = "high_vram"
			profile.RecommendedLLM = "qwen2.5vl:7b"
			profile.RecommendedLLMSizeGB = 6.0
		} else if vram >= 8 {
			profile.Tier = "medium_vram"
			profile.RecommendedLLM = "gemma3:4b"
			profile.RecommendedLLMSizeGB = 3.3
		}
		return profile
	}

	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		profile.GPUName = "Apple Silicon Unified Memory"
		profile.VRAMGB = profile.RAMGB
		if profile.RAMGB >= 16 {
			profile.Tier = "high_vram"
			profile.RecommendedLLM = "qwen2.5vl:7b"
			profile.RecommendedLLMSizeGB = 6.0
		} else if profile.RAMGB >= 8 {
			profile.Tier = "medium_vram"
			profile.RecommendedLLM = "gemma3:4b"
			profile.RecommendedLLMSizeGB = 3.3
		}
	}

	return profile
}

func detectNvidiaGPU() (string, int) {
	out, err := exec.Command("nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return "", 0
	}
	line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	parts := strings.Split(line, ",")
	if len(parts) < 2 {
		return "", 0
	}
	mb, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return strings.TrimSpace(parts[0]), 0
	}
	return strings.TrimSpace(parts[0]), mb / 1024
}

// ParseProcMeminfoGB extracts total system RAM in GiB from Linux /proc/meminfo text.
func ParseProcMeminfoGB(content string) int {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil && kb > 0 {
					gb := int(kb / (1024 * 1024))
					if gb < 1 {
						return 1
					}
					return gb
				}
			}
		}
	}
	return 0
}

func detectRAMGB() int {
	switch runtime.GOOS {
	case "linux":
		if data, err := os.ReadFile("/proc/meminfo"); err == nil {
			if gb := ParseProcMeminfoGB(string(data)); gb > 0 {
				return gb
			}
		}
	case "darwin":
		out, err := exec.Command("sysctl", "-n", "hw.memsize").Output()
		if err == nil {
			if b, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
				return int(b / (1024 * 1024 * 1024))
			}
		}
	case "windows":
		out, err := exec.Command("powershell", "-NoProfile", "-Command", "(Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory").Output()
		if err == nil {
			if b, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
				return int(b / (1024 * 1024 * 1024))
			}
		}
	}
	return 16
}

// ListInstalledModels queries Ollama /api/tags (read-only; never downloads anything).
func ListInstalledModels(ctx context.Context, ollamaBaseURL string) ([]string, error) {
	endpoint := strings.TrimRight(strings.TrimSuffix(strings.TrimRight(ollamaBaseURL, "/"), "/v1"), "/") + "/api/tags"
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ollama /api/tags returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(payload.Models))
	for _, m := range payload.Models {
		names = append(names, m.Name)
	}
	return names, nil
}

// LocalRerankerProbe describes a locally running HTTP reranker service (e.g. HuggingFace TEI / Infinity).
type LocalRerankerProbe struct {
	Running  bool   `json:"running"`
	Endpoint string `json:"endpoint,omitempty"`
	Backend  string `json:"backend,omitempty"`
}

// DetectLocalReranker probes common local TEI / Infinity reranker ports (fast, read-only).
func DetectLocalReranker(ctx context.Context) LocalRerankerProbe {
	candidates := []struct {
		probeURL    string
		endpointURL string
		backend     string
	}{
		{"http://127.0.0.1:8081/health", "http://host.docker.internal:8081/rerank", "tei_http"},
		{"http://127.0.0.1:8090/health", "http://host.docker.internal:8090/rerank", "tei_http"},
		{"http://127.0.0.1:7997/health", "http://host.docker.internal:7997/rerank", "tei_http"},
	}
	client := &http.Client{Timeout: 700 * time.Millisecond}
	for _, c := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.probeURL, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return LocalRerankerProbe{
				Running:  true,
				Endpoint: c.endpointURL,
				Backend:  c.backend,
			}
		}
	}
	return LocalRerankerProbe{}
}

// CheckLocalStatus inspects installed Ollama models and lists missing models WITHOUT downloading them.
func CheckLocalStatus(ctx context.Context, ollamaBaseURL, mainModel, embedModel string) LocalModelStatus {
	hw := DetectHardware()
	status := LocalModelStatus{Hardware: hw}
	installed, err := ListInstalledModels(ctx, ollamaBaseURL)
	if err != nil {
		status.OllamaReachable = false
		if strings.TrimSpace(mainModel) != "" {
			status.MissingModels = append(status.MissingModels, MissingModel{
				Name:            mainModel,
				Role:            "multimodal_llm",
				EstimatedSizeGB: estimateModelSizeGB(mainModel, hw.RecommendedLLMSizeGB),
			})
		}
		if strings.TrimSpace(embedModel) != "" {
			status.MissingModels = append(status.MissingModels, MissingModel{
				Name:            embedModel,
				Role:            "embedding",
				EstimatedSizeGB: estimateModelSizeGB(embedModel, hw.RecommendedEmbedSize),
			})
		}
		return status
	}

	status.OllamaReachable = true
	status.InstalledModels = installed
	hasModel := func(target string) bool {
		t := strings.ToLower(strings.TrimSpace(target))
		for _, inst := range installed {
			li := strings.ToLower(inst)
			if li == t || li == t+":latest" || strings.TrimSuffix(li, ":latest") == t {
				return true
			}
		}
		return false
	}

	if strings.TrimSpace(mainModel) != "" && !hasModel(mainModel) {
		status.MissingModels = append(status.MissingModels, MissingModel{
			Name:            mainModel,
			Role:            "multimodal_llm",
			EstimatedSizeGB: estimateModelSizeGB(mainModel, hw.RecommendedLLMSizeGB),
		})
	}
	if strings.TrimSpace(embedModel) != "" && !hasModel(embedModel) {
		status.MissingModels = append(status.MissingModels, MissingModel{
			Name:            embedModel,
			Role:            "embedding",
			EstimatedSizeGB: estimateModelSizeGB(embedModel, hw.RecommendedEmbedSize),
		})
	}
	return status
}

// PullModelsWithConsent downloads missing Ollama models ONLY when userConfirmed == true.
// Hard Rule (O6): Never auto-download models silently if local models are absent.
func PullModelsWithConsent(
	ctx context.Context,
	ollamaBaseURL string,
	models []string,
	userConfirmed bool,
	onProgress func(line string),
) error {
	if len(models) == 0 {
		return nil
	}
	if !userConfirmed {
		return fmt.Errorf(
			"%w: %s (confirm interactively or pass --confirm-model-pull)",
			ErrModelDownloadConsentRequired,
			strings.Join(models, ", "),
		)
	}

	base := strings.TrimRight(strings.TrimSuffix(strings.TrimRight(ollamaBaseURL, "/"), "/v1"), "/")
	client := &http.Client{Timeout: 0}
	for _, model := range models {
		if onProgress != nil {
			onProgress(fmt.Sprintf("[ollama] Pulling %s...", model))
		}
		body, _ := json.Marshal(map[string]any{"name": model, "stream": true})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/pull", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("pull %s: %w", model, err)
		}
		if resp.StatusCode >= 300 {
			resp.Body.Close()
			return fmt.Errorf("ollama /api/pull %s returned HTTP %d", model, resp.StatusCode)
		}
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			var evt struct {
				Status    string `json:"status"`
				Completed int64  `json:"completed"`
				Total     int64  `json:"total"`
				Error     string `json:"error"`
			}
			if json.Unmarshal(scanner.Bytes(), &evt) == nil {
				if evt.Error != "" {
					resp.Body.Close()
					return fmt.Errorf("ollama pull %s error: %s", model, evt.Error)
				}
				if onProgress != nil && evt.Status != "" {
					if evt.Total > 0 {
						pct := float64(evt.Completed) * 100 / float64(evt.Total)
						onProgress(fmt.Sprintf("[ollama] %s: %s (%.0f%%)", model, evt.Status, pct))
					} else {
						onProgress(fmt.Sprintf("[ollama] %s: %s", model, evt.Status))
					}
				}
			}
		}
		resp.Body.Close()
		if err := scanner.Err(); err != nil {
			return err
		}
	}
	return nil
}

// SupportsVision queries Ollama /api/show to confirm `"vision"` in capabilities (D15).
func SupportsVision(ctx context.Context, ollamaBaseURL, model string) (bool, error) {
	base := strings.TrimRight(strings.TrimSuffix(strings.TrimRight(ollamaBaseURL, "/"), "/v1"), "/")
	body, _ := json.Marshal(map[string]string{"name": model})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/show", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return false, fmt.Errorf("ollama /api/show returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Capabilities []string `json:"capabilities"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return false, err
	}
	for _, capName := range payload.Capabilities {
		if strings.EqualFold(capName, "vision") {
			return true, nil
		}
	}
	return false, nil
}

func estimateModelSizeGB(model string, fallback float64) float64 {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "nomic-embed"):
		return 0.27
	case strings.Contains(m, "qwen2.5vl:7b"):
		return 6.0
	case strings.Contains(m, "gemma3:4b"):
		return 3.3
	case strings.Contains(m, "qwen2.5vl:3b"):
		return 3.2
	default:
		return fallback
	}
}
