package manifest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	ErrTierMinus1Forbidden = errors.New("tier -1 tuning variable is managed by Rem Admin UI, not Tier 0")
	ErrUnknownTier0Key     = errors.New("unknown Tier 0 environment variable")
	ErrIndexBoundLocked    = errors.New("index-bound variable is locked after initial deployment")
)

// VectorSchemaIndexBoundKeys are the subset of index_bound keys that affect Qdrant
// vector geometry or collection layout. Rotating EMBEDDING_MODEL_API_KEY or
// EMBEDDING_AUTH_REQUIRED does NOT alter vector space and remains allowed.
var VectorSchemaIndexBoundKeys = map[string]bool{
	"EMBEDDING_MODEL_PROVIDER_URL": true,
	"EMBEDDING_MODEL_NAME":         true,
	"EMBEDDING_DIMENSIONS":         true,
	"EMBEDDING_SEND_DIMENSIONS":    true,
	"SPARSE_ENABLED":               true,
	"SPARSE_MODEL_NAME":            true,
	"QDRANT_COLLECTION_PREFIX":     true,
	"MCP_TOOLS_COLLECTION_NAME":    true,
}

// ContainerProcessKeys are runtime entrypoint variables outside Settings.
var ContainerProcessKeys = map[string]bool{
	"HOST":                  true,
	"PORT":                  true,
	"WORKERS":               true,
	"RUN_MIGRATIONS_ON_START": true,
}

type Tier0Field struct {
	EnvVar          string `json:"env_var"`
	Label           string `json:"label"`
	Group           string `json:"group"`
	GroupLabel      string `json:"group_label"`
	Type            string `json:"type"`
	Default         any    `json:"default"`
	IsSecret        bool   `json:"is_secret"`
	RequiredInProd  bool   `json:"required_in_prod"`
	IndexBound      bool   `json:"index_bound"`
	BridgedToTier1  bool   `json:"bridged_to_tier1"`
	RestartRequired bool   `json:"restart_required"`
	Description     string `json:"description"`
}

type Manifest struct {
	SchemaVersion             string       `json:"schema_version"`
	Tier0ManagedBy            string       `json:"tier0_managed_by"`
	Tier0EnvVars              []Tier0Field `json:"tier0_env_vars"`
	TierMinus1ExcludedEnvVars []string     `json:"tier_minus_1_excluded_env_vars"`

	byKey      map[string]Tier0Field
	excluded   map[string]bool
}

func Parse(data []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse tier0 manifest: %w", err)
	}
	m.byKey = make(map[string]Tier0Field, len(m.Tier0EnvVars))
	for _, f := range m.Tier0EnvVars {
		m.byKey[f.EnvVar] = f
	}
	m.excluded = make(map[string]bool, len(m.TierMinus1ExcludedEnvVars))
	for _, k := range m.TierMinus1ExcludedEnvVars {
		m.excluded[k] = true
	}
	return &m, nil
}

func (m *Manifest) Lookup(key string) (Tier0Field, bool) {
	f, ok := m.byKey[key]
	return f, ok
}

func (m *Manifest) IsTierMinus1Excluded(key string) bool {
	return m.excluded[key]
}

// ValidateMutation enforces ADR D18 (Tier -1 exclusion) and ADR D6 / O12 (index_bound lock).
func (m *Manifest) ValidateMutation(key string, initialized bool, forceReindexAck bool) error {
	key = strings.TrimSpace(key)
	if m.IsTierMinus1Excluded(key) {
		return fmt.Errorf(
			"%w: %s — tune it live without restart in Rem Admin Settings (/api/private/admin/system/config) or via SYSTEM_CONFIG_SEED_PATH",
			ErrTierMinus1Forbidden,
			key,
		)
	}
	if ContainerProcessKeys[key] {
		return nil
	}
	field, ok := m.Lookup(key)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownTier0Key, key)
	}
	if initialized && field.IndexBound && VectorSchemaIndexBoundKeys[key] && !forceReindexAck {
		return fmt.Errorf(
			"%w: %s affects Qdrant vector dimensions/schema (ADR D6). Pass --force-reindex-ack only if you intend to wipe/re-index collections",
			ErrIndexBoundLocked,
			key,
		)
	}
	return nil
}

// ValidateEnvMap validates a rendered Tier 0 env map before deployment.
func (m *Manifest) ValidateEnvMap(env map[string]string, isProd bool) []string {
	var errs []string
	for k := range env {
		if m.IsTierMinus1Excluded(k) {
			errs = append(errs, fmt.Sprintf("Tier -1 key %s must not be set in Tier 0 .env", k))
		}
	}
	if isProd {
		for _, f := range m.Tier0EnvVars {
			if f.RequiredInProd && strings.TrimSpace(env[f.EnvVar]) == "" {
				errs = append(errs, fmt.Sprintf("required production Tier 0 variable %s is empty", f.EnvVar))
			}
		}
	}
	sort.Strings(errs)
	return errs
}

// IndexBoundFingerprint computes a stable SHA-256 fingerprint over vector-schema index_bound keys
// (excluding API keys so secret rotation never triggers a false re-index lock).
func IndexBoundFingerprint(env map[string]string) string {
	keys := make([]string, 0, len(VectorSchemaIndexBoundKeys))
	for k := range VectorSchemaIndexBoundKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		val := strings.TrimSpace(env[k])
		if k == "EMBEDDING_MODEL_PROVIDER_URL" {
			val = strings.TrimRight(val, "/")
		}
		h.Write([]byte(k))
		h.Write([]byte("="))
		h.Write([]byte(val))
		h.Write([]byte("\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}
