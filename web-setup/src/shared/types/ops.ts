export type BackendMode = 'managed' | 'external'
export type DuckDBBackend = 's3_parquet' | 'local' | 'motherduck'
export type RerankerBackend = 'litellm_rerank' | 'tei_http' | 'local_cross_encoder' | 'none'
export type ProbeStatus = 'ready' | 'pending' | 'error' | 'idle'

export interface Tier0FieldManifest {
  env_var: string
  label: string
  group: string
  group_label: string
  type: string
  default: unknown
  is_secret: boolean
  required_in_prod: boolean
  index_bound: boolean
  bridged_to_tier1: boolean
  restart_required: boolean
  description: string
}

export interface ConfigManifest {
  schema_version: string
  tier0_managed_by: string
  tier0_env_vars: Tier0FieldManifest[]
  tier_minus_1_excluded_env_vars: string[]
}

export type AccountRole = 'SUPER_ADMIN' | 'ADMIN' | 'STAFF_USER' | 'PUBLIC_USER'

export interface SuperAdminDraft {
  username: string
  email: string
  password: string
}

export interface InitialAccountDraft {
  username: string
  email: string
  password: string
  role: AccountRole
}

export interface MemorySeedConfig {
  compaction_token_threshold: number
  default_max_brief_tokens: number
  max_uncompacted_batch: number
  recent_turns_limit: number
  cold_archive_turn_gap: number
  active_sticky_threshold: number
  return_topic_threshold: number
  return_margin: number
  dedup_threshold: number
  topic_prune_max_k: number
  topic_prune_min_score: number
  topic_prune_token_budget: number
  global_memory_token_budget: number
  folder_memory_token_budget: number
  summarizer_max_tokens: number
}

export interface ClusterIntent {
  domain: string
  http_port: number
  https_port: number
  acme_email: string
  minio_subdomain: string
  autostart: boolean
  offline_mode: boolean
  services: {
    postgres: { mode: BackendMode; external_url: string }
    redis: { mode: BackendMode; external_url: string; key: string }
    qdrant: { mode: BackendMode; external_url: string; api_key: string }
    s3: {
      mode: BackendMode
      endpoint_url: string
      public_endpoint_url: string
      bucket: string
      region: string
      access_key: string
      secret_key: string
    }
    duckdb: {
      backend: DuckDBBackend
      motherduck_token: string
    }
    llm: {
      mode: BackendMode
      provider_url: string
      api_key: string
      main_model: string
      router_model: string
      reasoning_effort: '' | 'none' | 'minimal' | 'low' | 'medium' | 'high'
      image_delivery: 'auto' | 'base64' | 'presigned_url'
    }
    embeddings: {
      mode: BackendMode
      provider_url: string
      api_key: string
      model: string
      dimensions: string
      send_dimensions: boolean
    }
    reranker: {
      enabled: boolean
      backend: RerankerBackend
      provider: string
      provider_url: string
      api_key: string
      model: string
    }
  }
  memory: MemorySeedConfig
  superadmin: SuperAdminDraft
  additional_accounts: InitialAccountDraft[]
  tier0_overrides: Record<string, string>
}

export interface HardwareProfile {
  gpu_name: string
  vram_gb: number
  ram_gb: number
  tier: 'high_vram' | 'medium_vram' | 'cpu_fallback'
  recommended_llm: string
  recommended_llm_size_gb: number
  recommended_embed: string
  recommended_embed_size_gb: number
  recommended_embed_dim: number
}

export interface LocalModelStatus {
  ollama_reachable: boolean
  installed_models: string[]
  missing_models: Array<{
    name: string
    role: 'multimodal_llm' | 'embedding'
    estimated_size_gb: number
  }>
  hardware: HardwareProfile
}

export interface ProbeResult {
  id: string
  label: string
  status: ProbeStatus
  detail: string
  remediation?: string
}

export interface SnapshotSummary {
  id: string
  created_at: string
  release_version: string
  active_slot: 'blue' | 'green'
}

export interface LocalDiscovery {
  ollama_running: boolean
  ollama_on_host: boolean
  ollama_models: string[]
  reranker_running: boolean
  reranker_endpoint?: string
  reranker_backend?: RerankerBackend
  preserved_volumes: string[]
  cached_hf_models: string[]
  installed_version: string
  target_version: string
  upgrade_available: boolean
}

export interface OpsBootstrapResponse {
  version: string
  rem_home: string
  initialized: boolean
  active_slot: 'blue' | 'green' | 'none'
  intent: ClusterIntent
  manifest: ConfigManifest
  hardware: HardwareProfile
  snapshots: SnapshotSummary[]
  discovery?: LocalDiscovery
}
