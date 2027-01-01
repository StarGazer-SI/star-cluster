import type {
  ClusterIntent,
  LocalModelStatus,
  OpsBootstrapResponse,
  ProbeResult,
} from '@/shared/types/ops'

const DEMO_BOOTSTRAP: OpsBootstrapResponse = {
  version: '0.1.0',
  rem_home: '~/.rem',
  initialized: false,
  active_slot: 'none',
  intent: {
    domain: 'localhost',
    http_port: 80,
    https_port: 443,
    acme_email: '',
    minio_subdomain: '',
    autostart: true,
    offline_mode: false,
    services: {
      postgres: { mode: 'managed', external_url: '' },
      redis: { mode: 'managed', external_url: '', key: '' },
      qdrant: { mode: 'managed', external_url: '', api_key: '' },
      s3: {
        mode: 'managed',
        endpoint_url: '',
        public_endpoint_url: '',
        bucket: 'project-storage',
        region: 'local',
        access_key: '',
        secret_key: '',
      },
      duckdb: { backend: 's3_parquet', motherduck_token: '' },
      llm: {
        mode: 'managed',
        provider_url: 'http://ollama:11434/v1',
        api_key: '',
        main_model: 'qwen2.5vl:7b',
        router_model: '',
        reasoning_effort: '',
        image_delivery: 'auto',
      },
      embeddings: {
        mode: 'managed',
        provider_url: 'http://ollama:11434/v1',
        api_key: '',
        model: 'nomic-embed-text',
        dimensions: '',
        send_dimensions: false,
      },
      reranker: {
        enabled: false,
        backend: 'litellm_rerank',
        provider: 'cohere',
        provider_url: 'https://api.cohere.com/v1/rerank',
        api_key: '',
        model: 'rerank-v3.5',
      },
    },
    memory: {
      compaction_token_threshold: 4000,
      default_max_brief_tokens: 1500,
      max_uncompacted_batch: 40,
      recent_turns_limit: 3,
      cold_archive_turn_gap: 50,
      active_sticky_threshold: 0.78,
      return_topic_threshold: 0.72,
      return_margin: 0.08,
      dedup_threshold: 0.85,
      topic_prune_max_k: 2,
      topic_prune_min_score: 0.45,
      topic_prune_token_budget: 3500,
      global_memory_token_budget: 450,
      folder_memory_token_budget: 600,
      summarizer_max_tokens: 2500,
    },
    superadmin: {
      username: 'admin',
      email: '',
      password: '',
    },
    additional_accounts: [],
    tier0_overrides: {},
  },
  manifest: {
    schema_version: '1.0.0',
    tier0_managed_by: 'orchestrator_env',
    tier_minus_1_excluded_env_vars: [
      'CRAG_MIN_CONFIDENCE',
      'RERANKER_MIN_SCORE',
      'AGENT_GRAPH_RECURSION_LIMIT',
    ],
    tier0_env_vars: [
      {
        env_var: 'APP_NAME',
        label: 'Application Name',
        group: 'core',
        group_label: 'Core & Server',
        type: 'str',
        default: 'rem_ai',
        is_secret: false,
        required_in_prod: false,
        index_bound: false,
        bridged_to_tier1: false,
        restart_required: true,
        description: 'Display name for the Rem server instance.',
      },
      {
        env_var: 'LOG_LEVEL',
        label: 'Log Level',
        group: 'core',
        group_label: 'Core & Server',
        type: 'str',
        default: 'INFO',
        is_secret: false,
        required_in_prod: false,
        index_bound: false,
        bridged_to_tier1: false,
        restart_required: true,
        description: 'Server logging verbosity (DEBUG, INFO, WARNING, ERROR).',
      },
      {
        env_var: 'MAIN_LLM_MODEL_NAME',
        label: 'Main Multimodal LLM',
        group: 'llm',
        group_label: 'Multimodal LLM',
        type: 'str',
        default: 'qwen2.5vl:7b',
        is_secret: false,
        required_in_prod: true,
        index_bound: false,
        bridged_to_tier1: true,
        restart_required: false,
        description: 'Vision-capable primary chat & ingestion model (live-editable in Admin Settings).',
      },
      {
        env_var: 'EMBEDDING_MODEL_NAME',
        label: 'Embedding Model',
        group: 'embeddings',
        group_label: 'Embeddings & Vector Index',
        type: 'str',
        default: 'nomic-embed-text',
        is_secret: false,
        required_in_prod: true,
        index_bound: true,
        bridged_to_tier1: false,
        restart_required: true,
        description: 'Dense embedding model ID. Locked after initial indexing to prevent vector mismatch.',
      },
    ],
  },
  hardware: {
    gpu_name: 'Host hardware check (connect via remctl ui)',
    vram_gb: 16,
    ram_gb: 32,
    tier: 'high_vram',
    recommended_llm: 'qwen2.5vl:7b',
    recommended_llm_size_gb: 6.0,
    recommended_embed: 'nomic-embed-text',
    recommended_embed_size_gb: 0.27,
    recommended_embed_dim: 768,
  },
  snapshots: [],
  discovery: {
    ollama_running: false,
    ollama_on_host: false,
    ollama_models: [],
    reranker_running: false,
    preserved_volumes: [],
    cached_hf_models: [],
    installed_version: '',
    target_version: '0.1.0',
    upgrade_available: false,
  },
}

async function opsFetch<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    ...init,
  })
  if (!res.ok) {
    const text = await res.text()
    throw new Error(text || `Request failed (${res.status})`)
  }
  return (await res.json()) as T
}

export async function fetchBootstrap(): Promise<{ data: OpsBootstrapResponse; previewMode: boolean }> {
  try {
    const data = await opsFetch<OpsBootstrapResponse>('/api/ops/bootstrap')
    return { data, previewMode: false }
  } catch (err) {
    // Only allow standalone DEMO_BOOTSTRAP preview during local `vite dev` — NEVER in production remctl builds
    if (import.meta.env.DEV) {
      return { data: DEMO_BOOTSTRAP, previewMode: true }
    }
    throw err
  }
}

export async function saveIntent(
  intent: ClusterIntent,
  forceReindexAck = false,
): Promise<{ saved: boolean; message: string }> {
  return opsFetch('/api/ops/config', {
    method: 'PUT',
    body: JSON.stringify({ intent, force_reindex_ack: forceReindexAck }),
  })
}

export async function checkLocalModels(intent: ClusterIntent): Promise<LocalModelStatus> {
  return opsFetch('/api/ops/models/check', {
    method: 'POST',
    body: JSON.stringify({ intent }),
  })
}

export async function runProbes(intent: ClusterIntent): Promise<ProbeResult[]> {
  const res = await opsFetch<{ probes: ProbeResult[] }>('/api/ops/probes', {
    method: 'POST',
    body: JSON.stringify({ intent }),
  })
  return res.probes
}

export async function streamAction(
  endpoint: '/api/ops/models/pull' | '/api/ops/deploy' | '/api/ops/rollback',
  payload: Record<string, unknown>,
  onLine: (line: string) => void,
): Promise<void> {
  const res = await fetch(endpoint, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  })
  if (!res.ok) {
    const text = await res.text()
    throw new Error(text || `Action failed (${res.status})`)
  }
  if (!res.body) return
  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    const parts = buffer.split('\n')
    buffer = parts.pop() ?? ''
    for (const part of parts) {
      const trimmed = part.trim()
      if (!trimmed) continue
      if (trimmed.startsWith('data:')) {
        onLine(trimmed.slice(5).trim())
      } else {
        onLine(trimmed)
      }
    }
  }
  if (buffer.trim()) {
    onLine(buffer.trim())
  }
}
