package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/StarGazer-SI/star-cluster/internal/config"
	"github.com/StarGazer-SI/star-cluster/internal/docker"
	"github.com/StarGazer-SI/star-cluster/internal/manifest"
	"github.com/StarGazer-SI/star-cluster/internal/ollama"
	"github.com/StarGazer-SI/star-cluster/internal/probes"
	"github.com/StarGazer-SI/star-cluster/internal/rollout"
	"github.com/StarGazer-SI/star-cluster/internal/version"
)

const sessionCookieName = "remctl_ops_session"

type Server struct {
	RemHome    string
	Port       int
	Manifest   *manifest.Manifest
	Lockfile   config.Lockfile
	BuildLocal bool
	Token      string
}

func NewServer(remHome string, port int, m *manifest.Manifest, lock config.Lockfile, buildLocal bool) (*Server, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	if port == 0 {
		port = 3001
	}
	return &Server{
		RemHome:    remHome,
		Port:       port,
		Manifest:   m,
		Lockfile:   lock,
		BuildLocal: buildLocal,
		Token:      base64.RawURLEncoding.EncodeToString(b),
	}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/ops/bootstrap", s.requireAuth(s.handleBootstrap))
	mux.HandleFunc("/api/ops/config", s.requireAuth(s.handleSaveConfig))
	mux.HandleFunc("/api/ops/models/check", s.requireAuth(s.handleCheckModels))
	mux.HandleFunc("/api/ops/models/pull", s.requireAuth(s.handlePullModels))
	mux.HandleFunc("/api/ops/probes", s.requireAuth(s.handleProbes))
	mux.HandleFunc("/api/ops/deploy", s.requireAuth(s.handleDeploy))
	mux.HandleFunc("/api/ops/rollback", s.requireAuth(s.handleRollback))

	subFS, err := fs.Sub(distFS, "dist")
	if err != nil {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "Setup UI assets not built yet (run make web-setup)", http.StatusServiceUnavailable)
		})
	} else {
		fileServer := http.FileServer(http.FS(subFS))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			// Exchange one-time query token for HttpOnly SameSite=Strict session cookie
			if qTok := r.URL.Query().Get("token"); qTok != "" {
				if subtle.ConstantTimeCompare([]byte(qTok), []byte(s.Token)) == 1 {
					http.SetCookie(w, &http.Cookie{
						Name:     sessionCookieName,
						Value:    s.Token,
						Path:     "/",
						HttpOnly: true,
						SameSite: http.SameSiteStrictMode,
					})
					target := r.URL.Path
					if target == "" {
						target = "/"
					}
					http.Redirect(w, r, target, http.StatusFound)
					return
				}
				http.Error(w, "Invalid setup session token", http.StatusUnauthorized)
				return
			}
			fileServer.ServeHTTP(w, r)
		})
	}
	return mux
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var presented string
		if c, err := r.Cookie(sessionCookieName); err == nil {
			presented = c.Value
		}
		if presented == "" {
			if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
				presented = strings.TrimPrefix(auth, "Bearer ")
			}
		}
		if subtle.ConstantTimeCompare([]byte(presented), []byte(s.Token)) != 1 {
			http.Error(w, "Unauthorized: open this UI using the tokenized URL printed by `remctl ui`.", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	intent, err := config.LoadIntent(s.RemHome)
	if err != nil {
		intent = config.DefaultIntent()
	}
	st := config.LoadState(s.RemHome)
	snaps, _ := config.ListSnapshots(s.RemHome)
	if snaps == nil {
		snaps = []config.SnapshotMeta{}
	}
	if intent.Tier0Overrides == nil {
		intent.Tier0Overrides = map[string]string{}
	}
	slot := st.ActiveSlot
	if slot == "" {
		slot = "none"
	}
	discovery := s.collectLocalDiscovery(r.Context(), st, slot)
	writeJSON(w, http.StatusOK, map[string]any{
		"version":     version.Version,
		"rem_home":    s.RemHome,
		"initialized": st.Initialized,
		"active_slot": slot,
		"intent":      intent,
		"manifest":    s.Manifest,
		"hardware":    ollama.DetectHardware(),
		"snapshots":   snaps,
		"discovery":   discovery,
	})
}

type LocalDiscovery struct {
	OllamaRunning    bool     `json:"ollama_running"`
	OllamaOnHost     bool     `json:"ollama_on_host"`
	OllamaModels     []string `json:"ollama_models"`
	RerankerRunning  bool     `json:"reranker_running"`
	RerankerEndpoint string   `json:"reranker_endpoint,omitempty"`
	RerankerBackend  string   `json:"reranker_backend,omitempty"`
	PreservedVolumes []string `json:"preserved_volumes"`
	CachedHFModels   []string `json:"cached_hf_models"`
	InstalledVersion string   `json:"installed_version"`
	TargetVersion    string   `json:"target_version"`
	UpgradeAvailable bool     `json:"upgrade_available"`
}

func (s *Server) collectLocalDiscovery(ctx context.Context, st config.HostState, activeSlot string) LocalDiscovery {
	dCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	disc := LocalDiscovery{
		OllamaModels:     []string{},
		PreservedVolumes: []string{},
		CachedHFModels:   []string{},
		InstalledVersion: st.ReleaseVersion,
		TargetVersion:    s.Lockfile.ReleaseVersion,
		UpgradeAvailable: st.Initialized && st.ReleaseVersion != "" && s.Lockfile.ReleaseVersion != "" && st.ReleaseVersion != s.Lockfile.ReleaseVersion,
	}

	var wg sync.WaitGroup
	wg.Add(4)

	go func() {
		defer wg.Done()
		if models, err := ollama.ListInstalledModels(dCtx, "http://127.0.0.1:11434"); err == nil {
			disc.OllamaRunning = true
			if models != nil {
				disc.OllamaModels = models
			}
			disc.OllamaOnHost = !docker.IsContainerRunning(dCtx, "rem-cluster-ollama")
		}
	}()

	go func() {
		defer wg.Done()
		rp := ollama.DetectLocalReranker(dCtx)
		disc.RerankerRunning = rp.Running
		disc.RerankerEndpoint = rp.Endpoint
		disc.RerankerBackend = rp.Backend
	}()

	go func() {
		defer wg.Done()
		if vols := docker.ListPreservedVolumes(dCtx); vols != nil {
			disc.PreservedVolumes = vols
		}
	}()

	go func() {
		defer wg.Done()
		if cached := docker.ListCachedHFModels(dCtx, activeSlot); cached != nil {
			disc.CachedHFModels = cached
		}
	}()

	wg.Wait()
	return disc
}

func (s *Server) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Intent          config.ClusterIntent `json:"intent"`
		ForceReindexAck bool                 `json:"force_reindex_ack"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON payload: "+err.Error(), http.StatusBadRequest)
		return
	}
	st := config.LoadState(s.RemHome)
	for k := range req.Intent.Tier0Overrides {
		if err := s.Manifest.ValidateMutation(k, st.Initialized, req.ForceReindexAck); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
	}
	req.Intent.Memory = config.NormalizeMemoryConfig(req.Intent.Memory)
	if err := config.ValidateMemoryConfig(req.Intent.Memory); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if err := config.EnsureHomeLayout(s.RemHome); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := config.SaveIntent(s.RemHome, req.Intent); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := config.WriteSystemConfigSeed(s.RemHome, req.Intent); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"saved":   true,
		"message": "Configuration saved to " + s.RemHome,
	})
}

func (s *Server) handleCheckModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Intent config.ClusterIntent `json:"intent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	baseURL := req.Intent.Services.LLM.ProviderURL
	if req.Intent.Services.LLM.Mode != config.ModeManaged && req.Intent.Services.Embeddings.Mode == config.ModeManaged {
		baseURL = req.Intent.Services.Embeddings.ProviderURL
	}
	if strings.Contains(baseURL, "ollama:11434") || strings.Contains(baseURL, "host.docker.internal:11434") || strings.TrimSpace(baseURL) == "" {
		baseURL = "http://127.0.0.1:11434/v1"
	}
	mainModel := ""
	if req.Intent.Services.LLM.Mode == config.ModeManaged || strings.Contains(req.Intent.Services.LLM.ProviderURL, "11434") {
		mainModel = req.Intent.Services.LLM.MainModel
	}
	embedModel := ""
	if req.Intent.Services.Embeddings.Mode == config.ModeManaged || strings.Contains(req.Intent.Services.Embeddings.ProviderURL, "11434") {
		embedModel = req.Intent.Services.Embeddings.Model
	}
	status := ollama.CheckLocalStatus(r.Context(), baseURL, mainModel, embedModel)
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handlePullModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Models    []string `json:"models"`
		Confirmed bool     `json:"confirmed"`
		BaseURL   string   `json:"base_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !req.Confirmed {
		http.Error(w, ollama.ErrModelDownloadConsentRequired.Error(), http.StatusBadRequest)
		return
	}
	baseURL := req.BaseURL
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "http://127.0.0.1:11434"
	}
	streamSSE(w, func(send func(string)) error {
		return ollama.PullModelsWithConsent(r.Context(), baseURL, req.Models, true, send)
	})
}

func (s *Server) handleProbes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Intent config.ClusterIntent `json:"intent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	results := probes.RunAll(r.Context(), req.Intent)
	writeJSON(w, http.StatusOK, map[string]any{"probes": results})
}

func (s *Server) handleDeploy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Intent          config.ClusterIntent `json:"intent"`
		ForceReindexAck bool                 `json:"force_reindex_ack"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	streamSSE(w, func(send func(string)) error {
		return rollout.Execute(r.Context(), rollout.Options{
			RemHome:         s.RemHome,
			Intent:          req.Intent,
			Lockfile:        s.Lockfile,
			Manifest:        s.Manifest,
			BuildLocal:      s.BuildLocal,
			ForceReindexAck: req.ForceReindexAck,
			OnLog:           send,
		})
	})
}

func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.SnapshotID) == "" {
		http.Error(w, "snapshot_id is required", http.StatusBadRequest)
		return
	}
	streamSSE(w, func(send func(string)) error {
		send(fmt.Sprintf("[rollback] Restoring snapshot %s...", req.SnapshotID))
		if err := config.RestoreSnapshot(s.RemHome, req.SnapshotID); err != nil {
			return err
		}
		intent, err := config.LoadIntent(s.RemHome)
		if err != nil {
			return err
		}
		return rollout.Execute(r.Context(), rollout.Options{
			RemHome:         s.RemHome,
			Intent:          intent,
			Lockfile:        s.Lockfile,
			Manifest:        s.Manifest,
			BuildLocal:      s.BuildLocal,
			ForceReindexAck: true,
			OnLog:           send,
		})
	})
}

// ListenAndServe binds strictly to 127.0.0.1:<port> (zero public network exposure, O2).
func (s *Server) ListenAndServe(ctx context.Context, openBrowser bool) error {
	addr := fmt.Sprintf("127.0.0.1:%d", s.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("bind %s: %w", addr, err)
	}
	url := fmt.Sprintf("http://%s/?token=%s", ln.Addr().String(), s.Token)
	fmt.Printf("\nRem Local Setup & Control UI\n")
	fmt.Printf("  URL:        %s\n", url)
	fmt.Printf("  SSH Tunnel: ssh -L %d:127.0.0.1:%d <user>@<server-ip>\n", s.Port, s.Port)
	fmt.Printf("  Press Ctrl+C to stop.\n\n")

	if openBrowser {
		go openInBrowser(url)
	}

	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func openInBrowser(url string) {
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		_ = exec.Command("open", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func streamSSE(w http.ResponseWriter, fn func(send func(string)) error) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	var mu sync.Mutex
	send := func(line string) {
		clean := strings.ReplaceAll(strings.ReplaceAll(line, "\r", ""), "\n", " ")
		mu.Lock()
		_, _ = fmt.Fprintf(w, "data: %s\n\n", clean)
		if flusher != nil {
			flusher.Flush()
		}
		mu.Unlock()
	}
	if err := fn(send); err != nil {
		send("ERROR: " + err.Error())
	}
}
