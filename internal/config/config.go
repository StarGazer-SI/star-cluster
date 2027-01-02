package config

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type BackendMode string

const (
	ModeManaged  BackendMode = "managed"
	ModeExternal BackendMode = "external"
)

type DuckDBBackend string

const (
	DuckDBS3Parquet  DuckDBBackend = "s3_parquet"
	DuckDBLocal      DuckDBBackend = "local"
	DuckDBMotherDuck DuckDBBackend = "motherduck"
)

type SuperAdminConfig struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

type InitialAccountConfig struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"` // SUPER_ADMIN | ADMIN | STAFF_USER | PUBLIC_USER
}

// MemorySeedConfig holds initial Topic Bucket v2 & Tier 2/3 memory parameters
// rendered into ${REM_HOME}/config/system-config.seed.json (SYSTEM_CONFIG_SEED_PATH).
// Seed-if-absent on initial boot; live-editable afterward in Rem Admin Settings without restart.
type MemorySeedConfig struct {
	CompactionTokenThreshold int     `json:"compaction_token_threshold"`
	DefaultMaxBriefTokens    int     `json:"default_max_brief_tokens"`
	MaxUncompactedBatch      int     `json:"max_uncompacted_batch"`
	RecentTurnsLimit         int     `json:"recent_turns_limit"`
	ColdArchiveTurnGap       int     `json:"cold_archive_turn_gap"`
	ActiveStickyThreshold    float64 `json:"active_sticky_threshold"`
	ReturnTopicThreshold     float64 `json:"return_topic_threshold"`
	ReturnMargin             float64 `json:"return_margin"`
	DedupThreshold           float64 `json:"dedup_threshold"`
	TopicPruneMaxK           int     `json:"topic_prune_max_k"`
	TopicPruneMinScore       float64 `json:"topic_prune_min_score"`
	TopicPruneTokenBudget    int     `json:"topic_prune_token_budget"`
	GlobalMemoryTokenBudget  int     `json:"global_memory_token_budget"`
	FolderMemoryTokenBudget  int     `json:"folder_memory_token_budget"`
	SummarizerMaxTokens      int     `json:"summarizer_max_tokens"`
}

func DefaultMemoryConfig() MemorySeedConfig {
	return MemorySeedConfig{
		CompactionTokenThreshold: 4000,
		DefaultMaxBriefTokens:    1500,
		MaxUncompactedBatch:      40,
		RecentTurnsLimit:         3,
		ColdArchiveTurnGap:       50,
		ActiveStickyThreshold:    0.78,
		ReturnTopicThreshold:     0.72,
		ReturnMargin:             0.08,
		DedupThreshold:           0.85,
		TopicPruneMaxK:           2,
		TopicPruneMinScore:       0.45,
		TopicPruneTokenBudget:    3500,
		GlobalMemoryTokenBudget:  450,
		FolderMemoryTokenBudget:  600,
		SummarizerMaxTokens:      2500,
	}
}

// NormalizeMemoryConfig backfills unset zero fields with Topic Bucket v2 defaults so
// legacy rem.yaml files or partial payloads never produce invalid zero thresholds.
func NormalizeMemoryConfig(m MemorySeedConfig) MemorySeedConfig {
	def := DefaultMemoryConfig()
	if m.CompactionTokenThreshold == 0 {
		m.CompactionTokenThreshold = def.CompactionTokenThreshold
	}
	if m.DefaultMaxBriefTokens == 0 {
		m.DefaultMaxBriefTokens = def.DefaultMaxBriefTokens
	}
	if m.MaxUncompactedBatch == 0 {
		m.MaxUncompactedBatch = def.MaxUncompactedBatch
	}
	if m.RecentTurnsLimit == 0 {
		m.RecentTurnsLimit = def.RecentTurnsLimit
	}
	if m.ColdArchiveTurnGap == 0 {
		m.ColdArchiveTurnGap = def.ColdArchiveTurnGap
	}
	if m.ActiveStickyThreshold == 0 {
		m.ActiveStickyThreshold = def.ActiveStickyThreshold
	}
	if m.ReturnTopicThreshold == 0 {
		m.ReturnTopicThreshold = def.ReturnTopicThreshold
	}
	if m.ReturnMargin == 0 {
		m.ReturnMargin = def.ReturnMargin
	}
	if m.DedupThreshold == 0 {
		m.DedupThreshold = def.DedupThreshold
	}
	if m.TopicPruneMaxK == 0 {
		m.TopicPruneMaxK = def.TopicPruneMaxK
	}
	if m.TopicPruneMinScore == 0 {
		m.TopicPruneMinScore = def.TopicPruneMinScore
	}
	if m.TopicPruneTokenBudget == 0 {
		m.TopicPruneTokenBudget = def.TopicPruneTokenBudget
	}
	if m.GlobalMemoryTokenBudget == 0 {
		m.GlobalMemoryTokenBudget = def.GlobalMemoryTokenBudget
	}
	if m.FolderMemoryTokenBudget == 0 {
		m.FolderMemoryTokenBudget = def.FolderMemoryTokenBudget
	}
	if m.SummarizerMaxTokens == 0 {
		m.SummarizerMaxTokens = def.SummarizerMaxTokens
	}
	return m
}

// ValidateMemoryConfig enforces the same bounds and cross-field invariants as server MemoryConfig.
func ValidateMemoryConfig(m MemorySeedConfig) error {
	if m.CompactionTokenThreshold < 200 || m.CompactionTokenThreshold > 32000 {
		return fmt.Errorf("memory.compaction_token_threshold must be between 200 and 32000 (got %d)", m.CompactionTokenThreshold)
	}
	if m.DefaultMaxBriefTokens < 100 || m.DefaultMaxBriefTokens > 8000 {
		return fmt.Errorf("memory.default_max_brief_tokens must be between 100 and 8000 (got %d)", m.DefaultMaxBriefTokens)
	}
	if m.MaxUncompactedBatch < 1 || m.MaxUncompactedBatch > 100 {
		return fmt.Errorf("memory.max_uncompacted_batch must be between 1 and 100 (got %d)", m.MaxUncompactedBatch)
	}
	if m.RecentTurnsLimit < 1 || m.RecentTurnsLimit > 20 {
		return fmt.Errorf("memory.recent_turns_limit must be between 1 and 20 (got %d)", m.RecentTurnsLimit)
	}
	if m.ColdArchiveTurnGap < 5 || m.ColdArchiveTurnGap > 1000 {
		return fmt.Errorf("memory.cold_archive_turn_gap must be between 5 and 1000 (got %d)", m.ColdArchiveTurnGap)
	}
	if m.ActiveStickyThreshold < 0 || m.ActiveStickyThreshold > 1 {
		return fmt.Errorf("memory.active_sticky_threshold must be between 0.0 and 1.0")
	}
	if m.ReturnTopicThreshold < 0 || m.ReturnTopicThreshold > 1 {
		return fmt.Errorf("memory.return_topic_threshold must be between 0.0 and 1.0")
	}
	if m.ActiveStickyThreshold <= m.ReturnTopicThreshold {
		return fmt.Errorf("memory.active_sticky_threshold (%.2f) must be strictly greater than memory.return_topic_threshold (%.2f)", m.ActiveStickyThreshold, m.ReturnTopicThreshold)
	}
	if m.ReturnMargin < 0 || m.ReturnMargin > 1 {
		return fmt.Errorf("memory.return_margin must be between 0.0 and 1.0")
	}
	if m.DedupThreshold < 0 || m.DedupThreshold > 1 {
		return fmt.Errorf("memory.dedup_threshold must be between 0.0 and 1.0")
	}
	if m.TopicPruneMaxK < 1 || m.TopicPruneMaxK > 50 {
		return fmt.Errorf("memory.topic_prune_max_k must be between 1 and 50 (got %d)", m.TopicPruneMaxK)
	}
	if m.TopicPruneMinScore < 0 || m.TopicPruneMinScore > 1 {
		return fmt.Errorf("memory.topic_prune_min_score must be between 0.0 and 1.0")
	}
	if m.TopicPruneTokenBudget < 64 || m.TopicPruneTokenBudget > 32000 {
		return fmt.Errorf("memory.topic_prune_token_budget must be between 64 and 32000 (got %d)", m.TopicPruneTokenBudget)
	}
	if m.GlobalMemoryTokenBudget < 100 || m.GlobalMemoryTokenBudget > 4000 {
		return fmt.Errorf("memory.global_memory_token_budget must be between 100 and 4000 (got %d)", m.GlobalMemoryTokenBudget)
	}
	if m.FolderMemoryTokenBudget < 100 || m.FolderMemoryTokenBudget > 4000 {
		return fmt.Errorf("memory.folder_memory_token_budget must be between 100 and 4000 (got %d)", m.FolderMemoryTokenBudget)
	}
	if m.SummarizerMaxTokens < 256 || m.SummarizerMaxTokens > 32768 {
		return fmt.Errorf("memory.summarizer_max_tokens must be between 256 and 32768 (got %d)", m.SummarizerMaxTokens)
	}
	return nil
}

// RenderSystemConfigSeed generates the JSON file consumed by the API server's
// SYSTEM_CONFIG_SEED_PATH (seed-if-absent into PostgreSQL + Redis).
func RenderSystemConfigSeed(intent ClusterIntent) ([]byte, error) {
	m := NormalizeMemoryConfig(intent.Memory)
	if err := ValidateMemoryConfig(m); err != nil {
		return nil, err
	}
	doc := map[string]any{
		"sections": map[string]any{
			"memory.config": map[string]any{
				"active_sticky_threshold":    m.ActiveStickyThreshold,
				"cold_archive_turn_gap":      m.ColdArchiveTurnGap,
				"compaction_token_threshold": m.CompactionTokenThreshold,
				"dedup_threshold":            m.DedupThreshold,
				"default_max_brief_tokens":   m.DefaultMaxBriefTokens,
				"folder_memory_token_budget": m.FolderMemoryTokenBudget,
				"global_memory_token_budget": m.GlobalMemoryTokenBudget,
				"max_uncompacted_batch":      m.MaxUncompactedBatch,
				"recent_turns_limit":         m.RecentTurnsLimit,
				"return_margin":              m.ReturnMargin,
				"return_topic_threshold":     m.ReturnTopicThreshold,
				"summarizer_max_tokens":      m.SummarizerMaxTokens,
				"topic_prune": map[string]any{
					"max_k":          m.TopicPruneMaxK,
					"min_score":      m.TopicPruneMinScore,
					"relative_ratio": 0.65,
					"token_budget":   m.TopicPruneTokenBudget,
				},
			},
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// WriteSystemConfigSeed atomically writes ${REM_HOME}/config/system-config.seed.json
// with world-readable permissions so the read-only mounted container can ingest it on boot.
func WriteSystemConfigSeed(remHome string, intent ClusterIntent) error {
	raw, err := RenderSystemConfigSeed(intent)
	if err != nil {
		return err
	}
	cfgDir := filepath.Join(remHome, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	target := filepath.Join(cfgDir, "system-config.seed.json")
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o644)
	return os.Rename(tmp, target)
}

type ServicesConfig struct {
	Postgres struct {
		Mode        BackendMode `json:"mode"`
		ExternalURL string      `json:"external_url"`
	} `json:"postgres"`
	Redis struct {
		Mode        BackendMode `json:"mode"`
		ExternalURL string      `json:"external_url"`
		Key         string      `json:"key"`
	} `json:"redis"`
	Qdrant struct {
		Mode        BackendMode `json:"mode"`
		ExternalURL string      `json:"external_url"`
		APIKey      string      `json:"api_key"`
	} `json:"qdrant"`
	S3 struct {
		Mode              BackendMode `json:"mode"`
		EndpointURL       string      `json:"endpoint_url"`
		PublicEndpointURL string      `json:"public_endpoint_url"`
		Bucket            string      `json:"bucket"`
		Region            string      `json:"region"`
		AccessKey         string      `json:"access_key"`
		SecretKey         string      `json:"secret_key"`
	} `json:"s3"`
	DuckDB struct {
		Backend         DuckDBBackend `json:"backend"`
		MotherDuckToken string        `json:"motherduck_token"`
	} `json:"duckdb"`
	LLM struct {
		Mode            BackendMode `json:"mode"`
		ProviderURL     string      `json:"provider_url"`
		APIKey          string      `json:"api_key"`
		MainModel       string      `json:"main_model"`
		RouterModel     string      `json:"router_model"`
		ReasoningEffort string      `json:"reasoning_effort"`
		ImageDelivery   string      `json:"image_delivery"`
	} `json:"llm"`
	Embeddings struct {
		Mode           BackendMode `json:"mode"`
		ProviderURL    string      `json:"provider_url"`
		APIKey         string      `json:"api_key"`
		Model          string      `json:"model"`
		Dimensions     string      `json:"dimensions"`
		SendDimensions bool        `json:"send_dimensions"`
	} `json:"embeddings"`
	Reranker struct {
		Enabled     bool   `json:"enabled"`
		Backend     string `json:"backend"` // litellm_rerank | tei_http | local_cross_encoder | none
		Provider    string `json:"provider"`
		ProviderURL string `json:"provider_url"`
		APIKey      string `json:"api_key"`
		Model       string `json:"model"`
	} `json:"reranker"`
}

type ClusterIntent struct {
	Domain         string            `json:"domain"`
	HTTPPort       int               `json:"http_port"`
	HTTPSPort      int               `json:"https_port"`
	ACMEEmail      string            `json:"acme_email"`
	MinIOSubdomain string            `json:"minio_subdomain"`
	Autostart      bool              `json:"autostart"`
	OfflineMode    bool              `json:"offline_mode"`
	Services           ServicesConfig         `json:"services"`
	Memory             MemorySeedConfig       `json:"memory"`
	SuperAdmin         SuperAdminConfig       `json:"superadmin"`
	AdditionalAccounts []InitialAccountConfig `json:"additional_accounts"`
	Tier0Overrides     map[string]string      `json:"tier0_overrides"`
}

type GeneratedSecrets struct {
	AccessJWTSecret  string `json:"ACCESS_JWT_SECRET_KEY"`
	RefreshJWTSecret string `json:"REFRESH_JWT_SECRET_KEY"`
	MCPEncryptionKey string `json:"MCP_CREDENTIAL_ENCRYPTION_KEY"`
	SecretHeaderName string `json:"SECRET_HEADER_NAME"`
	SecretHeaderVal  string `json:"SECRET_HEADER_VALUE"`
	PostgresPassword string `json:"POSTGRES_PASSWORD"`
	RedisPassword    string `json:"REDIS_KEY"`
	MinIORootUser    string `json:"MINIO_ROOT_USER"`
	MinIORootPass    string `json:"MINIO_ROOT_PASSWORD"`
}

type HostState struct {
	ReleaseVersion        string `json:"release_version"`
	ActiveSlot            string `json:"active_slot"` // "blue" | "green" | ""
	Initialized           bool   `json:"initialized"`
	IntentionalStop       bool   `json:"intentional_stop"`
	IndexBoundFingerprint string `json:"index_bound_fingerprint"`
	UpdatedAt             string `json:"updated_at"`
}

type Lockfile struct {
	ReleaseVersion        string            `json:"release_version"`
	ManifestSchemaVersion string            `json:"manifest_schema_version"`
	Images                map[string]string `json:"images"`
}

type SnapshotMeta struct {
	ID             string `json:"id"`
	CreatedAt      string `json:"created_at"`
	ReleaseVersion string `json:"release_version"`
	ActiveSlot     string `json:"active_slot"`
}

func DefaultRemHome() string {
	if env := strings.TrimSpace(os.Getenv("REM_HOME")); env != "" {
		return env
	}
	if runtime.GOOS == "windows" {
		if appData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); appData != "" {
			return filepath.Join(appData, "rem")
		}
	}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		return "/opt/rem"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".rem"
	}
	return filepath.Join(home, ".rem")
}

func DefaultIntent() ClusterIntent {
	intent := ClusterIntent{
		Domain:         "localhost",
		HTTPPort:       80,
		HTTPSPort:      443,
		Autostart:      true,
		Memory:         DefaultMemoryConfig(),
		Tier0Overrides: map[string]string{},
	}
	intent.Services.Postgres.Mode = ModeManaged
	intent.Services.Redis.Mode = ModeManaged
	intent.Services.Qdrant.Mode = ModeManaged
	intent.Services.S3.Mode = ModeManaged
	intent.Services.S3.Bucket = "project-storage"
	intent.Services.S3.Region = "local"
	intent.Services.DuckDB.Backend = DuckDBS3Parquet
	intent.Services.LLM.Mode = ModeManaged
	intent.Services.LLM.ProviderURL = "http://ollama:11434/v1"
	intent.Services.LLM.MainModel = "qwen2.5vl:7b"
	intent.Services.LLM.ImageDelivery = "auto"
	intent.Services.Embeddings.Mode = ModeManaged
	intent.Services.Embeddings.ProviderURL = "http://ollama:11434/v1"
	intent.Services.Embeddings.Model = "nomic-embed-text"
	intent.Services.Embeddings.Dimensions = ""
	intent.Services.Reranker.Enabled = false
	intent.Services.Reranker.Backend = "litellm_rerank"
	intent.Services.Reranker.Provider = "cohere"
	intent.Services.Reranker.ProviderURL = "https://api.cohere.com/v1/rerank"
	intent.Services.Reranker.Model = "rerank-v3.5"
	intent.SuperAdmin.Username = "admin"
	return intent
}

func randomURLSafe(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// randomFernetKey generates a standard 32-byte URL-safe base64 key with padding
// compatible with Python cryptography.fernet.Fernet.
func randomFernetKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

func GenerateSecrets() (GeneratedSecrets, error) {
	access, err := randomURLSafe(48)
	if err != nil {
		return GeneratedSecrets{}, err
	}
	refresh, err := randomURLSafe(48)
	if err != nil {
		return GeneratedSecrets{}, err
	}
	fernet, err := randomFernetKey()
	if err != nil {
		return GeneratedSecrets{}, err
	}
	hdrVal, err := randomURLSafe(36)
	if err != nil {
		return GeneratedSecrets{}, err
	}
	pgPass, err := randomURLSafe(24)
	if err != nil {
		return GeneratedSecrets{}, err
	}
	redisPass, err := randomURLSafe(24)
	if err != nil {
		return GeneratedSecrets{}, err
	}
	minioPass, err := randomURLSafe(24)
	if err != nil {
		return GeneratedSecrets{}, err
	}
	return GeneratedSecrets{
		AccessJWTSecret:  access,
		RefreshJWTSecret: refresh,
		MCPEncryptionKey: fernet,
		SecretHeaderName: "X-Internal-Secret",
		SecretHeaderVal:  hdrVal,
		PostgresPassword: pgPass,
		RedisPassword:    redisPass,
		MinIORootUser:    "remminio",
		MinIORootPass:    minioPass,
	}, nil
}

func EnsureHomeLayout(remHome string) error {
	dirs := []string{
		remHome,
		filepath.Join(remHome, "manifest"),
		filepath.Join(remHome, "compose"),
		filepath.Join(remHome, "caddy"),
		filepath.Join(remHome, "config"),
		filepath.Join(remHome, "run"),
		filepath.Join(remHome, "snapshots"),
		filepath.Join(remHome, "backups"),
	}
	for _, d := range dirs {
		perm := os.FileMode(0o700)
		if filepath.Base(d) == "config" {
			perm = 0o755
		}
		if err := os.MkdirAll(d, perm); err != nil {
			return fmt.Errorf("create dir %s: %w", d, err)
		}
	}
	return nil
}

func WriteSecretFile(path string, content []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	return os.Rename(tmp, path)
}

func LoadOrCreateSecrets(remHome string) (GeneratedSecrets, error) {
	path := filepath.Join(remHome, "secrets.json")
	if data, err := os.ReadFile(path); err == nil {
		var s GeneratedSecrets
		if err := json.Unmarshal(data, &s); err == nil && s.AccessJWTSecret != "" {
			return s, nil
		}
	}
	s, err := GenerateSecrets()
	if err != nil {
		return GeneratedSecrets{}, err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return GeneratedSecrets{}, err
	}
	if err := WriteSecretFile(path, raw); err != nil {
		return GeneratedSecrets{}, err
	}
	return s, nil
}

func SaveIntent(remHome string, intent ClusterIntent) error {
	raw, err := json.MarshalIndent(intent, "", "  ")
	if err != nil {
		return err
	}
	return WriteSecretFile(filepath.Join(remHome, "rem.yaml"), raw)
}

func LoadIntent(remHome string) (ClusterIntent, error) {
	data, err := os.ReadFile(filepath.Join(remHome, "rem.yaml"))
	if err != nil {
		return DefaultIntent(), err
	}
	intent := DefaultIntent()
	if err := json.Unmarshal(data, &intent); err != nil {
		return DefaultIntent(), err
	}
	if intent.Tier0Overrides == nil {
		intent.Tier0Overrides = map[string]string{}
	}
	intent.Memory = NormalizeMemoryConfig(intent.Memory)
	return intent, nil
}

func SaveState(remHome string, st HostState) error {
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return WriteSecretFile(filepath.Join(remHome, "state.json"), raw)
}

func LoadState(remHome string) HostState {
	data, err := os.ReadFile(filepath.Join(remHome, "state.json"))
	if err != nil {
		return HostState{}
	}
	var st HostState
	_ = json.Unmarshal(data, &st)
	return st
}

func normalizeHost(domain string) string {
	d := strings.TrimSpace(strings.ToLower(domain))
	d = strings.TrimPrefix(d, "https://")
	d = strings.TrimPrefix(d, "http://")
	d = strings.TrimSuffix(d, "/")
	if idx := strings.IndexByte(d, '/'); idx != -1 {
		d = d[:idx]
	}
	if host, _, err := net.SplitHostPort(d); err == nil {
		d = host
	}
	return strings.Trim(d, "[]")
}

func isCGNATIP(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	// RFC 6598 Shared Address Space: 100.64.0.0/10 (Tailscale, CGNAT, private meshes)
	return v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127
}

func IsLocalhost(domain string) bool {
	d := normalizeHost(domain)
	return d == "" || d == "localhost" || d == "127.0.0.1" || d == "::1"
}

// IsLANHost reports whether domain is a private/LAN IP address (RFC 1918, link-local,
// RFC 6598/Tailscale) or a local network hostname (.local, .lan, .home, .internal, or single-label).
func IsLANHost(domain string) bool {
	d := normalizeHost(domain)
	if d == "" || IsLocalhost(d) {
		return false
	}
	if ip := net.ParseIP(d); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || isCGNATIP(ip)
	}
	for _, suffix := range []string{".local", ".lan", ".home", ".home.arpa", ".internal", ".localdomain"} {
		if strings.HasSuffix(d, suffix) {
			return true
		}
	}
	return !strings.Contains(d, ".")
}

// IsPlainHTTPDomain reports whether the deployment should run in plain HTTP mode
// (auto_https off, COOKIE_SECURE=false, same-origin Caddy S3 proxy) instead of Let's Encrypt HTTPS.
func IsPlainHTTPDomain(domain string) bool {
	return IsLocalhost(domain) || IsLANHost(domain)
}

// PublicURL returns the user-facing browser URL for the configured domain and HTTP port.
func PublicURL(domain string, httpPort int) string {
	host := normalizeHost(domain)
	if host == "" {
		host = "localhost"
	}
	if IsPlainHTTPDomain(host) {
		formattedHost := host
		if strings.Contains(host, ":") {
			formattedHost = "[" + host + "]"
		}
		port := nonZero(httpPort, 80)
		if port == 80 {
			return "http://" + formattedHost
		}
		return fmt.Sprintf("http://%s:%d", formattedHost, port)
	}
	return "https://" + host
}

// RenderEnvMap compiles ClusterIntent + GeneratedSecrets + Lockfile into the composite
// Tier 0 environment map passed to Docker Compose.
func RenderEnvMap(intent ClusterIntent, secrets GeneratedSecrets, lock Lockfile, remHome string) map[string]string {
	isLocal := IsLocalhost(intent.Domain)
	isPlainHTTP := IsPlainHTTPDomain(intent.Domain)
	env := map[string]string{
		"APP_NAME":                 "rem_ai",
		"ENVIRONMENT":              "prod",
		"DEBUG":                    "false",
		"LOG_LEVEL":                "INFO",
		"HOST":                     "0.0.0.0",
		"PORT":                     "8000",
		"WORKERS":                  "1",
		"RUN_MIGRATIONS_ON_START":  "false",
		"ENABLE_QDRANT":            "true",
		"ENABLE_S3":                "true",
		"ENABLE_DUCKDB":            "true",
		"ENABLE_REDIS":             "true",
		"ENABLE_LANGGRAPH_CHECKPOINTER": "true",
		"ENABLE_AUTH_MIDDLEWARE":   "true",
		"ENABLE_WEB_SEARCH":        boolStr(!intent.OfflineMode),

		// Auto-generated security secrets
		"ACCESS_JWT_SECRET_KEY":         secrets.AccessJWTSecret,
		"REFRESH_JWT_SECRET_KEY":        secrets.RefreshJWTSecret,
		"MCP_CREDENTIAL_ENCRYPTION_KEY": secrets.MCPEncryptionKey,
		"MCP_CREDENTIAL_KEY_VERSION":    "v1",
		"SECRET_HEADER_NAME":            secrets.SecretHeaderName,
		"SECRET_HEADER_VALUE":           secrets.SecretHeaderVal,
		"JWT_ALGORITHM":                 "HS256",
		"ACCESS_JWT_EXPIRY_SEC":         "900",
		"REFRESH_JWT_EXPIRY_SEC":        "604800",
		"COOKIE_SAMESITE":               "lax",
		"COOKIE_SECURE":                 boolStr(!isPlainHTTP),

		// Compose & image wiring
		"REM_ENV_FILE":            filepath.ToSlash(filepath.Join(remHome, ".env")),
		"REM_CADDY_DIR":           filepath.ToSlash(filepath.Join(remHome, "caddy")),
		"REM_CONFIG_DIR":          filepath.ToSlash(filepath.Join(remHome, "config")),
		"REM_RUN_DIR":             filepath.ToSlash(filepath.Join(remHome, "run")),
		"SYSTEM_CONFIG_SEED_PATH": "/etc/rem/config/system-config.seed.json",
		"REM_HTTP_PORT":           fmt.Sprintf("%d", nonZero(intent.HTTPPort, 80)),
		"REM_HTTPS_PORT":     fmt.Sprintf("%d", nonZero(intent.HTTPSPort, 443)),
		"REM_WEB_IMAGE":      lock.Images["rem_web"],
		"REM_CADDY_IMAGE":    lock.Images["caddy"],
		"REM_POSTGRES_IMAGE": lock.Images["postgres"],
		"REM_REDIS_IMAGE":    lock.Images["redis"],
		"REM_QDRANT_IMAGE":   lock.Images["qdrant"],
		"REM_MINIO_IMAGE":    lock.Images["minio"],
		"REM_OLLAMA_IMAGE":   lock.Images["ollama"],
	}

	if intent.OfflineMode {
		env["REM_SERVER_IMAGE"] = lock.Images["rem_offline"]
		env["DOCLING_ARTIFACTS_PATH"] = "/app/.cache/docling"
		env["WORKSPACE_CLASSIFIER_LOCAL_FILES_ONLY"] = "true"
	} else {
		env["REM_SERVER_IMAGE"] = lock.Images["rem_slim"]
	}

	if isLocal {
		env["CORS_PROD_ORIGIN"] = PublicURL("localhost", intent.HTTPPort)
	} else if isPlainHTTP {
		env["CORS_PROD_ORIGIN"] = PublicURL("localhost", intent.HTTPPort) + "," + PublicURL(intent.Domain, intent.HTTPPort)
	} else {
		env["CORS_PROD_ORIGIN"] = PublicURL(intent.Domain, intent.HTTPPort)
	}

	// PostgreSQL
	if intent.Services.Postgres.Mode == ModeExternal && strings.TrimSpace(intent.Services.Postgres.ExternalURL) != "" {
		env["DATABASE_URL"] = strings.TrimSpace(intent.Services.Postgres.ExternalURL)
		if strings.Contains(env["DATABASE_URL"], ":6543") || strings.Contains(env["DATABASE_URL"], "pgbouncer=true") {
			env["DB_DISABLE_PREPARED_STATEMENTS"] = "true"
		}
	} else {
		env["POSTGRES_USER"] = "postgres"
		env["POSTGRES_PASSWORD"] = secrets.PostgresPassword
		env["POSTGRES_DB"] = "rem_app"
		env["DATABASE_URL"] = fmt.Sprintf("postgresql+asyncpg://postgres:%s@postgres:5432/rem_app", secrets.PostgresPassword)
	}

	// Redis
	if intent.Services.Redis.Mode == ModeExternal && strings.TrimSpace(intent.Services.Redis.ExternalURL) != "" {
		env["REDIS_URL"] = strings.TrimSpace(intent.Services.Redis.ExternalURL)
		env["REDIS_KEY"] = strings.TrimSpace(intent.Services.Redis.Key)
	} else {
		env["REDIS_URL"] = "redis://redis:6379/0"
		env["REDIS_KEY"] = secrets.RedisPassword
	}

	// Qdrant
	if intent.Services.Qdrant.Mode == ModeExternal && strings.TrimSpace(intent.Services.Qdrant.ExternalURL) != "" {
		env["QDRANT_CLUSTER_ENDPOINT"] = strings.TrimSpace(intent.Services.Qdrant.ExternalURL)
		env["QDRANT_API_KEY"] = strings.TrimSpace(intent.Services.Qdrant.APIKey)
	} else {
		env["QDRANT_CLUSTER_ENDPOINT"] = "http://qdrant:6333"
		env["QDRANT_API_KEY"] = ""
	}
	env["QDRANT_COLLECTION_PREFIX"] = "rem_ai"
	env["MCP_TOOLS_COLLECTION_NAME"] = "mcp_tools_catalog"

	// S3 / MinIO split-horizon (O8)
	if intent.Services.S3.Mode == ModeExternal {
		env["S3_ENDPOINT_URL"] = strings.TrimSpace(intent.Services.S3.EndpointURL)
		env["S3_PUBLIC_ENDPOINT_URL"] = strings.TrimSpace(intent.Services.S3.PublicEndpointURL)
		env["S3_BUCKET_NAME"] = nonEmpty(intent.Services.S3.Bucket, "project-storage")
		env["S3_REGION"] = nonEmpty(intent.Services.S3.Region, "us-east-1")
		env["S3_ACCESS_KEY"] = strings.TrimSpace(intent.Services.S3.AccessKey)
		env["S3_SECRET_KEY"] = strings.TrimSpace(intent.Services.S3.SecretKey)
		env["S3_AUTO_CREATE_BUCKET"] = "false"
	} else {
		env["MINIO_ROOT_USER"] = secrets.MinIORootUser
		env["MINIO_ROOT_PASSWORD"] = secrets.MinIORootPass
		env["S3_ENDPOINT_URL"] = "http://minio:9000"
		env["S3_ACCESS_KEY"] = secrets.MinIORootUser
		env["S3_SECRET_KEY"] = secrets.MinIORootPass
		env["S3_BUCKET_NAME"] = nonEmpty(intent.Services.S3.Bucket, "project-storage")
		env["S3_REGION"] = "local"
		env["S3_AUTO_CREATE_BUCKET"] = "true"
		if isPlainHTTP {
			// Proxy Managed MinIO bucket path through Caddy on the primary HTTP port (same-origin, single-port LAN & localhost)
			env["S3_PUBLIC_ENDPOINT_URL"] = PublicURL(intent.Domain, intent.HTTPPort)
			env["REM_MINIO_BIND"] = "127.0.0.1"
		} else {
			sub := strings.TrimSpace(intent.MinIOSubdomain)
			if sub == "" {
				sub = "s3." + normalizeHost(intent.Domain)
			}
			env["S3_PUBLIC_ENDPOINT_URL"] = "https://" + sub
			env["REM_MINIO_BIND"] = "127.0.0.1"
		}
	}

	// DuckDB (default s3_parquet per O11)
	backend := intent.Services.DuckDB.Backend
	if backend == "" {
		backend = DuckDBS3Parquet
	}
	env["DUCKDB_BACKEND"] = string(backend)
	env["DUCKDB_NAME"] = "/app/data/tabular_store.duckdb"
	env["DUCKDB_S3_PARQUET_PREFIX"] = "rag/tabular"
	if backend == DuckDBMotherDuck {
		env["DUCKDB_MOTHERDUCK_TOKEN"] = strings.TrimSpace(intent.Services.DuckDB.MotherDuckToken)
	}

	// Unified Multimodal LLM (D14-D16, D20)
	if intent.Services.LLM.Mode == ModeExternal {
		env["LLM_PROVIDER_URL"] = nonEmpty(intent.Services.LLM.ProviderURL, "https://api.openai.com/v1")
		env["LLM_API_KEY"] = strings.TrimSpace(intent.Services.LLM.APIKey)
	} else {
		env["LLM_PROVIDER_URL"] = nonEmpty(intent.Services.LLM.ProviderURL, "http://ollama:11434/v1")
		env["LLM_API_KEY"] = "" // Keyless local endpoint -> enables D20 local auto-detection
	}
	env["MAIN_LLM_MODEL_NAME"] = nonEmpty(intent.Services.LLM.MainModel, "qwen2.5vl:7b")
	env["ROUTER_LLM_MODEL_NAME"] = strings.TrimSpace(intent.Services.LLM.RouterModel)
	if re := strings.TrimSpace(intent.Services.LLM.ReasoningEffort); re != "" {
		env["LLM_REASONING_EFFORT"] = re
	}
	env["LLM_IMAGE_DELIVERY"] = nonEmpty(intent.Services.LLM.ImageDelivery, "auto")
	env["LLM_VALIDATE_VISION_ON_STARTUP"] = "false"

	// Embeddings (Index-Bound D6)
	if intent.Services.Embeddings.Mode == ModeExternal {
		embURL := strings.TrimSpace(intent.Services.Embeddings.ProviderURL)
		embKey := strings.TrimSpace(intent.Services.Embeddings.APIKey)
		if (embURL == "" || embURL == "http://ollama:11434/v1") && intent.Services.LLM.Mode == ModeExternal {
			embURL = strings.TrimSpace(intent.Services.LLM.ProviderURL)
			if embKey == "" {
				embKey = strings.TrimSpace(intent.Services.LLM.APIKey)
			}
		}
		env["EMBEDDING_MODEL_PROVIDER_URL"] = nonEmpty(embURL, "https://api.openai.com/v1")
		env["EMBEDDING_MODEL_API_KEY"] = embKey
	} else {
		env["EMBEDDING_MODEL_PROVIDER_URL"] = nonEmpty(intent.Services.Embeddings.ProviderURL, "http://ollama:11434/v1")
		env["EMBEDDING_MODEL_API_KEY"] = ""
	}
	env["EMBEDDING_MODEL_NAME"] = nonEmpty(intent.Services.Embeddings.Model, "nomic-embed-text")
	env["EMBEDDING_DIMENSIONS"] = strings.TrimSpace(intent.Services.Embeddings.Dimensions)
	env["EMBEDDING_SEND_DIMENSIONS"] = boolStr(intent.Services.Embeddings.SendDimensions)
	env["SPARSE_ENABLED"] = "true"
	env["SPARSE_MODEL_NAME"] = "Qdrant/bm25"

	// Reranker
	env["RERANKER_ENABLED"] = boolStr(intent.Services.Reranker.Enabled)
	if intent.Services.Reranker.Enabled {
		env["RERANKER_BACKEND"] = nonEmpty(intent.Services.Reranker.Backend, "litellm_rerank")
		env["RERANKER_PROVIDER"] = nonEmpty(intent.Services.Reranker.Provider, "cohere")
		env["RERANKER_MODEL_PROVIDER_URL"] = strings.TrimSpace(intent.Services.Reranker.ProviderURL)
		env["RERANKER_MODEL_API_KEY"] = strings.TrimSpace(intent.Services.Reranker.APIKey)
		env["RERANKER_MODEL_MODEL_NAME"] = strings.TrimSpace(intent.Services.Reranker.Model)
	} else {
		env["RERANKER_BACKEND"] = "none"
	}

	// Explicit Tier 0 overrides (validated by caller against manifest)
	for k, v := range intent.Tier0Overrides {
		if strings.TrimSpace(k) != "" {
			env[k] = v
		}
	}

	return env
}

func FormatDotEnv(env map[string]string) []byte {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("# Generated by remctl — DO NOT EDIT MANUALLY (mode 0600)\n")
	for _, k := range keys {
		v := env[k]
		if strings.ContainsAny(v, " \t#\"'\n") {
			v = fmt.Sprintf("%q", v)
		}
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(v)
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// CreateSnapshot stores a rolling Tier 0 snapshot (retaining the latest 10).
func CreateSnapshot(remHome string, st HostState) (string, error) {
	id := time.Now().UTC().Format("20060102T150405Z")
	dir := filepath.Join(remHome, "snapshots", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for _, name := range []string{"rem.yaml", "secrets.json", ".env", "state.json"} {
		src := filepath.Join(remHome, name)
		if data, err := os.ReadFile(src); err == nil {
			_ = WriteSecretFile(filepath.Join(dir, name), data)
		}
	}
	if seedData, err := os.ReadFile(filepath.Join(remHome, "config", "system-config.seed.json")); err == nil {
		_ = WriteSecretFile(filepath.Join(dir, "system-config.seed.json"), seedData)
	}
	meta := SnapshotMeta{
		ID:             id,
		CreatedAt:      time.Now().UTC().Format(time.RFC3339),
		ReleaseVersion: st.ReleaseVersion,
		ActiveSlot:     st.ActiveSlot,
	}
	raw, _ := json.MarshalIndent(meta, "", "  ")
	_ = WriteSecretFile(filepath.Join(dir, "meta.json"), raw)

	// Prune older snapshots beyond 10
	snaps, _ := ListSnapshots(remHome)
	if len(snaps) > 10 {
		for _, old := range snaps[10:] {
			_ = os.RemoveAll(filepath.Join(remHome, "snapshots", old.ID))
		}
	}
	return id, nil
}

func ListSnapshots(remHome string) ([]SnapshotMeta, error) {
	entries, err := os.ReadDir(filepath.Join(remHome, "snapshots"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []SnapshotMeta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(remHome, "snapshots", e.Name(), "meta.json"))
		if err != nil {
			continue
		}
		var meta SnapshotMeta
		if json.Unmarshal(data, &meta) == nil {
			out = append(out, meta)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

func RestoreSnapshot(remHome string, snapshotID string) error {
	dir := filepath.Join(remHome, "snapshots", snapshotID)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("snapshot %s not found: %w", snapshotID, err)
	}
	for _, name := range []string{"rem.yaml", "secrets.json", ".env", "state.json"} {
		src := filepath.Join(dir, name)
		if data, err := os.ReadFile(src); err == nil {
			if err := WriteSecretFile(filepath.Join(remHome, name), data); err != nil {
				return err
			}
		}
	}
	if seedData, err := os.ReadFile(filepath.Join(dir, "system-config.seed.json")); err == nil {
		cfgDir := filepath.Join(remHome, "config")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "system-config.seed.json"), seedData, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func boolStr(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func nonZero(v, fallback int) int {
	if v == 0 {
		return fallback
	}
	return v
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimSpace(v)
}
