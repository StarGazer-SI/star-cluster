import { useEffect, useMemo, useRef, useState } from 'react'
import {
  Activity,
  AlertTriangle,
  Brain,
  Check,
  Copy,
  Cpu,
  Database,
  Download,
  ExternalLink,
  Eye,
  EyeOff,
  Globe,
  HardDrive,
  Lock,
  Menu,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  Shield,
  Sliders,
  Sparkles,
  Trash2,
  UserCheck,
  X,
} from 'lucide-react'
import {
  checkLocalModels,
  fetchBootstrap,
  runProbes,
  saveIntent,
  streamAction,
} from '@/shared/api/opsClient'
import type {
  AccountRole,
  BackendMode,
  ClusterIntent,
  LocalModelStatus,
  MemorySeedConfig,
  OpsBootstrapResponse,
  ProbeResult,
  RerankerBackend,
} from '@/shared/types/ops'
import { ConfirmDialog } from '@/shared/ui/ConfirmDialog'
import { StatusBadge } from '@/shared/ui/StatusBadge'

type NavSection = 'host' | 'superadmin' | 'infra' | 'models' | 'memory' | 'tier0' | 'deploy'

const DEFAULT_MEMORY_CONFIG: MemorySeedConfig = {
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
}

interface SetupWizardPageProps {
  onOpenDownloadPage: () => void
}

const NAV_ITEMS: Array<{ id: NavSection; label: string; icon: typeof Globe }> = [
  { id: 'host', label: 'Domain & Reboot', icon: Globe },
  { id: 'superadmin', label: 'Admin Account', icon: UserCheck },
  { id: 'infra', label: 'Infrastructure', icon: Database },
  { id: 'models', label: 'Models', icon: Cpu },
  { id: 'memory', label: 'Memory', icon: Brain },
  { id: 'tier0', label: 'Advanced', icon: Sliders },
  { id: 'deploy', label: 'Verify & Deploy', icon: Play },
]

const ROLE_OPTIONS: Array<{ value: AccountRole; label: string }> = [
  { value: 'SUPER_ADMIN', label: 'Super Admin (Full Root Access)' },
  { value: 'ADMIN', label: 'Admin (Users & System Settings)' },
  { value: 'STAFF_USER', label: 'Staff User (Internal Team Member)' },
  { value: 'PUBLIC_USER', label: 'Public User (Limited Access)' },
]

const ROLLOUT_STAGES = [
  { id: 'infra', label: 'Infra', tag: '[infra]' },
  { id: 'pull', label: 'Pull', tag: '[pull]' },
  { id: 'migrate', label: 'Migrate', tag: '[migrate]' },
  { id: 'seed', label: 'Seed', tag: '[seed]' },
  { id: 'rollout', label: 'Boot', tag: '[rollout]' },
  { id: 'ready', label: 'Ready', tag: '[ready]' },
  { id: 'done', label: 'Live', tag: '[done]' },
] as const

const DOCKER_LAYER_PROGRESS_RE =
  /^([0-9a-f]{12})\s+(?:Waiting|Pulling fs layer|Downloading|Verifying Checksum|Download complete|Extracting|Pull complete|Already exists|Retrying)\b/i

function appendRolloutLog(prev: string[], rawLine: string): string[] {
  const layerMatch = DOCKER_LAYER_PROGRESS_RE.exec(rawLine)
  if (layerMatch) {
    const layerId = layerMatch[1].toLowerCase()
    for (let i = prev.length - 1; i >= 0; i--) {
      const existing = DOCKER_LAYER_PROGRESS_RE.exec(prev[i])
      if (existing && existing[1].toLowerCase() === layerId) {
        if (prev[i] === rawLine) return prev
        const next = prev.slice()
        next[i] = rawLine
        return next
      }
    }
  }
  return [...prev, rawLine]
}

function normalizeSetupHost(domain: string): string {
  let d = domain.trim().toLowerCase()
  d = d.replace(/^https?:\/\//, '').replace(/\/.*$/, '')
  if (d.startsWith('[') && d.includes(']')) {
    return d.slice(1, d.indexOf(']'))
  }
  const colonIdx = d.indexOf(':')
  if (colonIdx !== -1 && d.indexOf(':', colonIdx + 1) === -1) {
    d = d.slice(0, colonIdx)
  }
  return d
}

function isPlainHTTPDomain(domain: string): boolean {
  const d = normalizeSetupHost(domain)
  if (!d || d === 'localhost' || d === '127.0.0.1' || d === '::1') return true
  if (/^10\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(d)) return true
  if (/^192\.168\.\d{1,3}\.\d{1,3}$/.test(d)) return true
  if (/^169\.254\.\d{1,3}\.\d{1,3}$/.test(d)) return true
  if (/^172\.(1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3}$/.test(d)) return true
  if (/^100\.(6[4-9]|[7-9]\d|1[0-1]\d|12[0-7])\.\d{1,3}\.\d{1,3}$/.test(d)) return true
  if (/^(fc|fd|fe80)/i.test(d) && d.includes(':')) return true
  if (/\.(local|lan|home|home\.arpa|internal|localdomain)$/.test(d)) return true
  return !d.includes('.')
}

export function SetupWizardPage({ onOpenDownloadPage }: SetupWizardPageProps) {
  const [bootstrap, setBootstrap] = useState<OpsBootstrapResponse | null>(null)
  const [previewMode, setPreviewMode] = useState(false)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)

  const [section, setSection] = useState<NavSection>('host')
  const [mobileNavOpen, setMobileNavOpen] = useState(false)

  const [intent, setIntent] = useState<ClusterIntent | null>(null)
  const [confirmPassword, setConfirmPassword] = useState('')
  const [saving, setSaving] = useState(false)
  const [feedback, setFeedback] = useState<{ tone: 'ready' | 'error' | 'pending'; text: string } | null>(null)

  // Local model checking & explicit ask-before-download modal state
  const [modelStatus, setModelStatus] = useState<LocalModelStatus | null>(null)
  const [checkingModels, setCheckingModels] = useState(false)
  const [modelDownloadModalOpen, setModelDownloadModalOpen] = useState(false)
  const [pullingModels, setPullingModels] = useState(false)

  // Index-bound unlock modal state
  const [indexBoundUnlocked, setIndexBoundUnlocked] = useState(false)
  const [indexBoundModalOpen, setIndexBoundModalOpen] = useState(false)
  const savedExternalLLMUrlRef = useRef<string>('')
  const savedExternalLLMKeyRef = useRef<string>('')
  const savedExternalEmbedUrlRef = useRef<string>('')
  const savedExternalEmbedKeyRef = useRef<string>('')

  // Live probes & deploy stream
  const [probes, setProbes] = useState<ProbeResult[]>([])
  const [probing, setProbing] = useState(false)
  const [deploying, setDeploying] = useState(false)
  const [logs, setLogs] = useState<string[]>([])

  // Password / secret visibility toggles
  const [showPrimaryPassword, setShowPrimaryPassword] = useState(false)
  const [showConfirmPassword, setShowConfirmPassword] = useState(false)
  const [showLLMKey, setShowLLMKey] = useState(false)
  const [showEmbedKey, setShowEmbedKey] = useState(false)
  const [showRerankerKey, setShowRerankerKey] = useState(false)
  const [showS3Secret, setShowS3Secret] = useState(false)
  const [showMotherDuckToken, setShowMotherDuckToken] = useState(false)
  const [visibleAccountPasswords, setVisibleAccountPasswords] = useState<Record<number, boolean>>({})

  // Interactive Rollout Activity controls
  const [logFilter, setLogFilter] = useState<'all' | 'steps' | 'errors'>('all')
  const [logSearch, setLogSearch] = useState('')
  const [autoScroll, setAutoScroll] = useState(true)
  const [logsCopied, setLogsCopied] = useState(false)
  const logContainerRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    const container = logContainerRef.current
    if (autoScroll && container) {
      // Scroll ONLY inside the log container — never call scrollIntoView, which yanks the outer page viewport.
      container.scrollTop = container.scrollHeight
    }
  }, [logs, autoScroll])

  const loadData = async () => {
    setLoading(true)
    setLoadError(null)
    try {
      const res = await fetchBootstrap()
      const rawLLM = res.data.intent?.services?.llm
      const rawEmb = res.data.intent?.services?.embeddings
      const resolvedLLMUrl = (rawLLM?.provider_url ?? '').trim()
      let resolvedEmbUrl = (rawEmb?.provider_url ?? '').trim()
      if (
        rawEmb?.mode === 'external' &&
        (!resolvedEmbUrl || resolvedEmbUrl === 'http://ollama:11434/v1') &&
        rawLLM?.mode === 'external' &&
        resolvedLLMUrl
      ) {
        resolvedEmbUrl = resolvedLLMUrl
      }
      if (rawLLM?.mode === 'external' && resolvedLLMUrl && !resolvedLLMUrl.includes('11434')) {
        savedExternalLLMUrlRef.current = resolvedLLMUrl
      }
      if (rawLLM?.api_key) {
        savedExternalLLMKeyRef.current = rawLLM.api_key
      }
      if (rawEmb?.mode === 'external' && resolvedEmbUrl && !resolvedEmbUrl.includes('11434')) {
        savedExternalEmbedUrlRef.current = resolvedEmbUrl
      }
      if (rawEmb?.api_key) {
        savedExternalEmbedKeyRef.current = rawEmb.api_key
      }
      const normalizedIntent: ClusterIntent = {
        ...res.data.intent,
        services: {
          ...res.data.intent.services,
          llm: {
            ...res.data.intent.services.llm,
            provider_url: resolvedLLMUrl,
            reasoning_effort: res.data.intent?.services?.llm?.reasoning_effort ?? '',
          },
          embeddings: {
            ...res.data.intent.services.embeddings,
            provider_url: resolvedEmbUrl,
            send_dimensions: Boolean(res.data.intent?.services?.embeddings?.send_dimensions),
          },
          reranker: {
            enabled: Boolean(res.data.intent?.services?.reranker?.enabled),
            backend: (res.data.intent?.services?.reranker?.backend || 'litellm_rerank') as RerankerBackend,
            provider: res.data.intent?.services?.reranker?.provider ?? 'cohere',
            provider_url: res.data.intent?.services?.reranker?.provider_url ?? 'https://api.cohere.com/v1/rerank',
            api_key: res.data.intent?.services?.reranker?.api_key ?? '',
            model: res.data.intent?.services?.reranker?.model ?? 'rerank-v3.5',
          },
        },
        memory: {
          ...DEFAULT_MEMORY_CONFIG,
          ...(res.data.intent?.memory ?? {}),
        },
        superadmin: {
          username: res.data.intent?.superadmin?.username ?? 'admin',
          email: res.data.intent?.superadmin?.email ?? '',
          password: res.data.intent?.superadmin?.password ?? '',
        },
        additional_accounts: Array.isArray(res.data.intent?.additional_accounts)
          ? res.data.intent.additional_accounts
          : [],
        tier0_overrides: res.data.intent?.tier0_overrides ?? {},
      }
      setBootstrap({
        ...res.data,
        intent: normalizedIntent,
        snapshots: Array.isArray(res.data.snapshots) ? res.data.snapshots : [],
      })
      setIntent(normalizedIntent)
      setPreviewMode(res.previewMode)
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : 'Unable to connect to local orchestrator.')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void loadData()
  }, [])

  const manifestGroups = useMemo(() => {
    if (!bootstrap) return []
    const map = new Map<string, { group: string; label: string; items: typeof bootstrap.manifest.tier0_env_vars }>()
    for (const item of bootstrap.manifest.tier0_env_vars) {
      const existing = map.get(item.group)
      if (existing) {
        existing.items.push(item)
      } else {
        map.set(item.group, { group: item.group, label: item.group_label, items: [item] })
      }
    }
    return Array.from(map.values())
  }, [bootstrap])

  if (loading) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-surface-canvas p-6">
        <div className="w-full max-w-md space-y-3 rounded-2xl border border-border-subtle bg-surface-elevated p-6">
          <div className="h-5 w-40 animate-pulse rounded bg-surface-subtle" />
          <div className="h-3.5 w-full animate-pulse rounded bg-surface-subtle" />
          <div className="h-3.5 w-3/4 animate-pulse rounded bg-surface-subtle" />
        </div>
      </div>
    )
  }

  if (loadError || !bootstrap || !intent) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-surface-canvas p-6">
        <div className="w-full max-w-md rounded-2xl border border-border-subtle bg-surface-elevated p-6">
          <StatusBadge status="error" label="Orchestrator unreachable" />
          <h1 className="mt-3 font-serif text-xl font-medium text-ink-primary">
            Unable to load setup state
          </h1>
          <p className="mt-1.5 text-sm text-ink-secondary">{loadError}</p>
          <button
            type="button"
            onClick={() => void loadData()}
            className="mt-4 min-h-11 rounded-lg bg-accent px-4 text-sm font-medium text-accent-ink hover:bg-accent-hover"
          >
            Retry Connection
          </button>
        </div>
      </div>
    )
  }

  const isPlainHTTP = isPlainHTTPDomain(intent.domain)
  const memoryHysteresisInvalid =
    intent.memory.active_sticky_threshold <= intent.memory.return_topic_threshold
  const superadminPassword = intent.superadmin?.password ?? ''
  const superadminPasswordValid =
    bootstrap.initialized ||
    (superadminPassword.length >= 12 && superadminPassword === confirmPassword)

  const updateMemoryField = <K extends keyof MemorySeedConfig>(
    key: K,
    raw: string,
    kind: 'int' | 'float',
  ) => {
    const parsed = kind === 'int' ? parseInt(raw, 10) : parseFloat(raw)
    if (Number.isNaN(parsed)) return
    setIntent((prev) =>
      prev
        ? {
            ...prev,
            memory: {
              ...prev.memory,
              [key]: parsed,
            },
          }
        : prev,
    )
  }

  const updateServiceMode = (
    svc: 'postgres' | 'redis' | 'qdrant' | 's3' | 'llm' | 'embeddings',
    mode: BackendMode,
  ) => {
    setIntent((prev) => {
      if (!prev) return prev
      return {
        ...prev,
        services: {
          ...prev.services,
          [svc]: {
            ...prev.services[svc],
            mode,
          },
        },
      }
    })
  }

  const handleSaveConfig = async () => {
    if (!bootstrap.initialized && !superadminPasswordValid) {
      setFeedback({
        tone: 'error',
        text: 'Please set and confirm an initial SuperAdmin password (at least 12 characters).',
      })
      setSection('superadmin')
      return
    }
    if (memoryHysteresisInvalid) {
      setFeedback({
        tone: 'error',
        text: 'Stay-on-Topic threshold must be strictly greater than Resume Prior Topic threshold.',
      })
      setSection('memory')
      return
    }
    setSaving(true)
    setFeedback(null)
    try {
      if (previewMode) {
        setFeedback({
          tone: 'pending',
          text: 'Preview mode active — start this UI via `remctl ui` to write changes to your host.',
        })
      } else {
        const res = await saveIntent(intent, indexBoundUnlocked)
        setFeedback({ tone: 'ready', text: res.message || 'Configuration saved to host.' })
      }
    } catch (err) {
      setFeedback({
        tone: 'error',
        text: err instanceof Error ? err.message : 'Failed to save configuration.',
      })
    } finally {
      setSaving(false)
    }
  }

  const handleCheckLocalModels = async () => {
    setCheckingModels(true)
    setFeedback(null)
    try {
      if (previewMode) {
        const missing = [
          {
            name: intent.services.llm.main_model || bootstrap.hardware.recommended_llm,
            role: 'multimodal_llm' as const,
            estimated_size_gb: bootstrap.hardware.recommended_llm_size_gb,
          },
          {
            name: intent.services.embeddings.model || bootstrap.hardware.recommended_embed,
            role: 'embedding' as const,
            estimated_size_gb: bootstrap.hardware.recommended_embed_size_gb,
          },
        ]
        setModelStatus({
          ollama_reachable: true,
          installed_models: [],
          missing_models: missing,
          hardware: bootstrap.hardware,
        })
        setModelDownloadModalOpen(true)
        return
      }
      const status = await checkLocalModels(intent)
      setModelStatus(status)
      if (status.missing_models.length > 0) {
        // Hard Rule (O6): Never auto-download missing models — explicitly ask user first!
        setModelDownloadModalOpen(true)
      } else {
        setFeedback({
          tone: 'ready',
          text: 'All selected local Ollama models are already installed on this host.',
        })
      }
    } catch (err) {
      setFeedback({
        tone: 'error',
        text: err instanceof Error ? err.message : 'Failed to inspect local Ollama models.',
      })
    } finally {
      setCheckingModels(false)
    }
  }

  const handleConfirmModelDownload = async () => {
    if (!modelStatus) return
    setPullingModels(true)
    setLogs((prev) => [...prev, '[models] User confirmed download of missing Ollama models...'])
    try {
      if (previewMode) {
        setLogs((prev) => [...prev, '[preview] Run via `remctl ui` to stream live Ollama pulls.'])
      } else {
        await streamAction(
          '/api/ops/models/pull',
          {
            models: modelStatus.missing_models.map((m) => m.name),
            confirmed: true,
          },
          (line) => setLogs((prev) => [...prev, line]),
        )
      }
      setModelDownloadModalOpen(false)
      setFeedback({ tone: 'ready', text: 'Requested local models downloaded and verified.' })
    } catch (err) {
      setFeedback({
        tone: 'error',
        text: err instanceof Error ? err.message : 'Model download failed.',
      })
    } finally {
      setPullingModels(false)
    }
  }

  const handleRunProbes = async () => {
    setProbing(true)
    setFeedback(null)
    try {
      if (previewMode) {
        setProbes([
          { id: 'docker', label: 'Docker & Compose v2', status: 'ready', detail: 'Preview check OK' },
          { id: 'postgres', label: 'PostgreSQL', status: 'ready', detail: 'Managed profile selected' },
          { id: 'redis', label: 'Redis', status: 'ready', detail: 'Managed profile selected' },
          { id: 'qdrant', label: 'Qdrant Vector Store', status: 'ready', detail: 'Managed profile selected' },
          { id: 's3', label: 'Object Storage (MinIO / S3)', status: 'ready', detail: 's3_parquet ready' },
          {
            id: 'vision',
            label: 'Multimodal Vision Probe',
            status: 'pending',
            detail: 'Connect via `remctl ui` to execute live 1x1 PNG vision probe.',
          },
        ])
      } else {
        const results = await runProbes(intent)
        setProbes(results)
      }
    } catch (err) {
      setFeedback({
        tone: 'error',
        text: err instanceof Error ? err.message : 'Pre-flight check failed.',
      })
    } finally {
      setProbing(false)
    }
  }

  const normalizedDomain = normalizeSetupHost(intent.domain || 'localhost') || 'localhost'
  const formattedHost = normalizedDomain.includes(':') ? `[${normalizedDomain}]` : normalizedDomain
  const liveUrl = isPlainHTTP
    ? (intent.http_port || 80) === 80
      ? `http://${formattedHost}`
      : `http://${formattedHost}:${intent.http_port}`
    : `https://${normalizedDomain}`

  const handleDeploy = async () => {
    setDeploying(true)
    setLogs(['[deploy] Starting configuration validation and rollout...'])
    try {
      if (previewMode) {
        setLogs((prev) => [
          ...prev,
          '[preview] Start via `remctl ui` or `remctl deploy` on the target host to execute live rollout.',
        ])
      } else {
        let sawError = false
        await streamAction(
          '/api/ops/deploy',
          { intent, force_reindex_ack: indexBoundUnlocked },
          (line) => {
            if (line.startsWith('ERROR:')) sawError = true
            setLogs((prev) => appendRolloutLog(prev, line))
          },
        )
        await loadData()
        if (sawError) {
          setFeedback({
            tone: 'error',
            text: 'Deployment failed. Check Rollout Activity logs below.',
          })
        } else {
          setFeedback({
            tone: 'ready',
            text: `Rem is live and ready at ${liveUrl}.`,
          })
        }
      }
    } catch (err) {
      setFeedback({
        tone: 'error',
        text: err instanceof Error ? err.message : 'Deployment failed.',
      })
    } finally {
      setDeploying(false)
    }
  }

  const handleRollback = async (snapshotId: string) => {
    setDeploying(true)
    setLogs([`[rollback] Restoring snapshot ${snapshotId}...`])
    try {
      await streamAction('/api/ops/rollback', { snapshot_id: snapshotId }, (line) => {
        setLogs((prev) => appendRolloutLog(prev, line))
      })
      await loadData()
      setFeedback({ tone: 'ready', text: `Rolled back to snapshot ${snapshotId}.` })
    } catch (err) {
      setFeedback({
        tone: 'error',
        text: err instanceof Error ? err.message : 'Rollback failed.',
      })
    } finally {
      setDeploying(false)
    }
  }

  const sidebarContent = (
    <div className="flex h-full flex-col bg-surface-sidebar">
      <div className="border-b border-border-subtle px-4 py-4">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2.5">
            <img
              src="/favicon.png"
              alt="Rem"
              className="h-9 w-9 shrink-0 rounded-xl border border-border-subtle bg-surface-elevated object-cover"
            />
            <div>
              <p className="font-serif text-base font-medium leading-tight text-ink-primary">
                Rem Agentic Workspace
              </p>
              <p className="font-mono text-[11px] text-ink-muted">
                StarGazer-SI · v{bootstrap.version}
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={() => setMobileNavOpen(false)}
            aria-label="Close navigation menu"
            className="flex h-11 w-11 items-center justify-center rounded-lg text-ink-secondary hover:bg-surface-hover md:hidden"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <StatusBadge
            status={bootstrap.initialized ? 'ready' : 'pending'}
            label={bootstrap.initialized ? `Active (${bootstrap.active_slot})` : 'Setup Required'}
          />
        </div>
      </div>

      <nav aria-label="Deployment sections" className="flex-1 space-y-1 overflow-y-auto p-2.5">
        {NAV_ITEMS.map(({ id, label, icon: Icon }) => {
          const active = section === id
          return (
            <button
              key={id}
              type="button"
              onClick={() => {
                setSection(id)
                setMobileNavOpen(false)
              }}
              className={`min-h-11 flex w-full items-center gap-2.5 rounded-lg px-3 text-left text-sm font-medium transition-colors ${
                active
                  ? 'bg-accent-soft text-accent'
                  : 'text-ink-secondary hover:bg-surface-subtle hover:text-ink-primary'
              }`}
            >
              <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
              <span>{label}</span>
            </button>
          )
        })}
      </nav>

      <div className="space-y-2 border-t border-border-subtle p-3">
        <p className="truncate font-mono text-[11px] text-ink-muted" title={bootstrap.rem_home}>
          Home: {bootstrap.rem_home}
        </p>
        <button
          type="button"
          onClick={onOpenDownloadPage}
          className="min-h-11 flex w-full items-center justify-center gap-2 rounded-lg border border-border-strong bg-surface-elevated px-3 text-xs font-medium text-ink-primary hover:bg-surface-subtle"
        >
          <Download className="h-3.5 w-3.5" aria-hidden="true" />
          <span>Installer Download Page</span>
        </button>
      </div>
    </div>
  )

  return (
    <div className="flex h-dvh min-h-dvh w-full overflow-hidden bg-surface-canvas text-ink-primary">
      {/* Desktop persistent left rail (248px) */}
      <aside className="hidden w-[248px] shrink-0 border-r border-border-subtle md:block">
        {sidebarContent}
      </aside>

      {/* Mobile slide-over drawer */}
      {mobileNavOpen ? (
        <div className="fixed inset-0 z-40 flex bg-ink-primary/35 md:hidden overscroll-contain">
          <div className="w-[272px] max-w-[85vw] border-r border-border-subtle">{sidebarContent}</div>
          <button
            type="button"
            className="flex-1"
            aria-label="Dismiss navigation drawer"
            onClick={() => setMobileNavOpen(false)}
          />
        </div>
      ) : null}

      {/* Main workspace column */}
      <div className="flex min-w-0 flex-1 flex-col">
        {/* Compact operational bar */}
        <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border-subtle bg-surface-elevated px-4 py-3 sm:px-6">
          <div className="flex min-w-0 items-center gap-2.5">
            <button
              type="button"
              onClick={() => setMobileNavOpen(true)}
              aria-label="Open navigation menu"
              className="flex h-11 w-11 items-center justify-center rounded-lg border border-border-subtle text-ink-secondary hover:bg-surface-subtle md:hidden"
            >
              <Menu className="h-4 w-4" />
            </button>
            <div className="min-w-0">
              <h1 className="truncate font-serif text-lg font-medium text-ink-primary">
                {NAV_ITEMS.find((n) => n.id === section)?.label}
              </h1>
              <p className="truncate text-xs text-ink-muted">
                Host infrastructure, secrets, and boot configuration
              </p>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => void handleSaveConfig()}
              disabled={saving}
              className="min-h-11 inline-flex items-center gap-2 rounded-lg border border-border-strong bg-surface-elevated px-3.5 text-sm font-medium text-ink-primary hover:bg-surface-subtle active:bg-surface-hover disabled:opacity-50"
            >
              <Save className="h-4 w-4" aria-hidden="true" />
              <span className="hidden sm:inline">{saving ? 'Saving...' : 'Save Config'}</span>
            </button>
            <button
              type="button"
              onClick={() => {
                setSection('deploy')
                void handleDeploy()
              }}
              disabled={deploying}
              className="min-h-11 inline-flex items-center gap-2 rounded-lg bg-accent px-4 text-sm font-medium text-accent-ink hover:bg-accent-hover active:opacity-90 disabled:opacity-50"
            >
              <Play className="h-4 w-4" aria-hidden="true" />
              <span>{deploying ? 'Deploying...' : 'Deploy'}</span>
            </button>
          </div>
        </header>

        {/* Scrollable canvas */}
        <main className="min-h-0 flex-1 overflow-y-auto px-4 py-6 sm:px-6">
          <div className="mx-auto max-w-4xl space-y-6">
            {previewMode ? (
              <div className="rounded-xl border border-status-pending/30 bg-status-pending-soft px-4 py-3 text-sm text-ink-primary">
                <span className="font-medium text-status-pending">Standalone UI Preview:</span>{' '}
                Launch via <code className="font-mono text-xs">remctl ui</code> on your host to
                apply live configuration changes, run probes, and deploy containers.
              </div>
            ) : null}

            {bootstrap.initialized ? (
              <div className="rounded-2xl border border-accent/25 bg-surface-elevated p-4 sm:p-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="inline-flex items-center gap-1.5 rounded-full bg-accent-soft px-2.5 py-0.5 text-xs font-medium text-accent">
                        {bootstrap.discovery?.upgrade_available
                          ? `Upgrade Ready · v${bootstrap.discovery.installed_version} → v${bootstrap.discovery.target_version}`
                          : `Existing Installation · v${bootstrap.discovery?.installed_version || bootstrap.version}`}
                      </span>
                      <span className="font-mono text-xs text-ink-muted">
                        slot: api-{bootstrap.active_slot}
                      </span>
                    </div>
                    <p className="text-xs text-ink-secondary">
                      Your databases, uploaded files, client connections, and cached local models
                      are preserved across redeployment. Superseded old images are cleaned up
                      automatically after readiness checks pass.
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <button
                      type="button"
                      onClick={() => setSection('models')}
                      className="min-h-9 rounded-lg border border-border-strong bg-surface-canvas px-3 text-xs font-medium text-ink-primary hover:bg-surface-subtle"
                    >
                      Review Models
                    </button>
                    <button
                      type="button"
                      disabled={deploying}
                      onClick={() => {
                        setSection('deploy')
                        void handleDeploy()
                      }}
                      className="min-h-9 rounded-lg bg-accent px-3 text-xs font-medium text-accent-ink hover:bg-accent-hover disabled:opacity-50"
                    >
                      {bootstrap.discovery?.upgrade_available ? 'Deploy Update' : 'Redeploy'}
                    </button>
                  </div>
                </div>
                {(bootstrap.discovery?.preserved_volumes?.length ||
                  bootstrap.discovery?.ollama_models?.length ||
                  bootstrap.discovery?.cached_hf_models?.length) ? (
                  <div className="mt-3 flex flex-wrap items-center gap-1.5 border-t border-border-subtle pt-3">
                    {bootstrap.discovery?.preserved_volumes?.map((vol) => (
                      <span
                        key={vol}
                        className="rounded-md bg-status-ready-soft px-2 py-0.5 text-[11px] font-medium text-status-ready"
                      >
                        Preserved: {vol}
                      </span>
                    ))}
                    {bootstrap.discovery?.ollama_models?.length ? (
                      <span className="rounded-md bg-surface-sidebar px-2 py-0.5 font-mono text-[11px] text-ink-secondary">
                        Ollama models: {bootstrap.discovery.ollama_models.length}
                      </span>
                    ) : null}
                    {bootstrap.discovery?.cached_hf_models?.length ? (
                      <span className="rounded-md bg-surface-sidebar px-2 py-0.5 font-mono text-[11px] text-ink-secondary">
                        Cached ML models: {bootstrap.discovery.cached_hf_models.length}
                      </span>
                    ) : null}
                  </div>
                ) : null}
              </div>
            ) : null}

            {feedback ? (
              <div
                className={`flex items-center justify-between gap-3 rounded-xl border px-4 py-3 text-sm ${
                  feedback.tone === 'ready'
                    ? 'border-status-ready/30 bg-status-ready-soft text-ink-primary'
                    : feedback.tone === 'error'
                      ? 'border-status-error/30 bg-status-error-soft text-ink-primary'
                      : 'border-status-pending/30 bg-status-pending-soft text-ink-primary'
                }`}
              >
                <span>{feedback.text}</span>
                <button
                  type="button"
                  onClick={() => setFeedback(null)}
                  aria-label="Dismiss notification"
                  className="text-ink-muted hover:text-ink-primary"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
            ) : null}

            {/* SECTION 1: Host, Domain & Reboot Recovery */}
            {section === 'host' ? (
              <section className="space-y-6 rounded-2xl border border-border-subtle bg-surface-elevated p-5 sm:p-6">
                <div>
                  <h2 className="text-base font-semibold text-ink-primary">
                    Network Address &amp; Automatic HTTPS
                  </h2>
                  <p className="mt-1 text-sm text-ink-secondary">
                    Use <code className="font-mono text-xs">localhost</code> for this machine only,
                    a private LAN IP / hostname (e.g.{' '}
                    <code className="font-mono text-xs">192.168.1.50</code> or{' '}
                    <code className="font-mono text-xs">rem.local</code>) for shared network access
                    over HTTP (single port via Caddy), or a public domain for automatic Let&apos;s
                    Encrypt HTTPS.
                  </p>
                </div>

                <div className="grid gap-4 sm:grid-cols-2">
                  <label className="block space-y-1.5">
                    <span className="text-sm font-medium text-ink-primary">Primary Domain</span>
                    <input
                      type="text"
                      value={intent.domain}
                      onChange={(e) => setIntent({ ...intent, domain: e.target.value })}
                      placeholder="localhost, 192.168.1.50, or rem.example.com"
                      className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                    />
                  </label>

                  <label className="block space-y-1.5">
                    <span className="text-sm font-medium text-ink-primary">HTTP Port</span>
                    <input
                      type="number"
                      value={intent.http_port}
                      onChange={(e) =>
                        setIntent({ ...intent, http_port: Number(e.target.value) || 80 })
                      }
                      className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                    />
                  </label>

                  {!isPlainHTTP ? (
                    <>
                      <label className="block space-y-1.5">
                        <span className="text-sm font-medium text-ink-primary">HTTPS Port</span>
                        <input
                          type="number"
                          value={intent.https_port}
                          onChange={(e) =>
                            setIntent({ ...intent, https_port: Number(e.target.value) || 443 })
                          }
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                        />
                      </label>
                      <label className="block space-y-1.5">
                        <span className="text-sm font-medium text-ink-primary">
                          TLS Certificate Contact Email
                        </span>
                        <input
                          type="email"
                          value={intent.acme_email}
                          onChange={(e) => setIntent({ ...intent, acme_email: e.target.value })}
                          placeholder="ops@example.com"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                        />
                      </label>
                      <label className="block space-y-1.5 sm:col-span-2">
                        <span className="text-sm font-medium text-ink-primary">
                          Storage Subdomain (Split-Horizon S3)
                        </span>
                        <input
                          type="text"
                          value={intent.minio_subdomain}
                          onChange={(e) =>
                            setIntent({ ...intent, minio_subdomain: e.target.value })
                          }
                          placeholder={`s3.${intent.domain}`}
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm text-ink-primary"
                        />
                      </label>
                    </>
                  ) : null}
                </div>

                <div className="space-y-4 border-t border-border-subtle pt-5">
                  <label className="flex cursor-pointer items-start gap-3">
                    <input
                      type="checkbox"
                      checked={intent.autostart}
                      onChange={(e) => setIntent({ ...intent, autostart: e.target.checked })}
                      className="mt-1 h-4 w-4 accent-[var(--rem-accent)]"
                    />
                    <div>
                      <p className="text-sm font-medium text-ink-primary">
                        Automatically recover after host reboot
                      </p>
                      <p className="mt-0.5 text-sm text-ink-secondary">
                        Registers an OS startup service and persists the active Blue/Green slot to
                        disk so Rem returns online automatically whenever the server restarts.
                      </p>
                    </div>
                  </label>
                  <label className="flex cursor-pointer items-start gap-3">
                    <input
                      type="checkbox"
                      checked={intent.offline_mode}
                      onChange={(e) => setIntent({ ...intent, offline_mode: e.target.checked })}
                      className="mt-1 h-4 w-4 accent-[var(--rem-accent)]"
                    />
                    <div>
                      <p className="text-sm font-medium text-ink-primary">
                        Offline / Air-Gapped Mode
                      </p>
                      <p className="mt-0.5 text-sm text-ink-secondary">
                        Uses the preloaded offline server image (<code className="font-mono text-xs">-offline</code>)
                        and disables outbound web search (<code className="font-mono text-xs">ENABLE_WEB_SEARCH=false</code>).
                      </p>
                    </div>
                  </label>
                </div>
              </section>
            ) : null}

            {/* SECTION 2: Admin Account & Additional Initial Accounts */}
            {section === 'superadmin' ? (
              <section className="space-y-6 rounded-2xl border border-border-subtle bg-surface-elevated p-5 sm:p-6">
                <div>
                  <h2 className="text-base font-semibold text-ink-primary">
                    Initial Admin Accounts
                  </h2>
                  <p className="mt-1 text-sm text-ink-secondary">
                    Configure the primary root administrator and any additional team accounts to
                    create on first boot. Internal signing keys and service passwords are generated
                    automatically in restricted host storage.
                  </p>
                </div>

                {bootstrap.initialized ? (
                  <div className="rounded-xl border border-status-ready/30 bg-status-ready-soft p-4 text-sm text-ink-primary">
                    Initial accounts have already been seeded. Manage users and roles inside Rem
                    Admin Settings.
                  </div>
                ) : (
                  <div className="space-y-6">
                    {/* Primary SuperAdmin */}
                    <div className="space-y-4">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <h3 className="text-sm font-semibold text-ink-primary">
                          Primary Administrator
                        </h3>
                        <span className="rounded-full bg-accent-soft px-2.5 py-0.5 font-mono text-[11px] font-medium text-accent">
                          SUPER_ADMIN
                        </span>
                      </div>
                      <div className="grid gap-4 sm:grid-cols-2">
                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">Username</span>
                          <input
                            type="text"
                            value={intent.superadmin.username}
                            onChange={(e) =>
                              setIntent({
                                ...intent,
                                superadmin: { ...intent.superadmin, username: e.target.value },
                              })
                            }
                            placeholder="admin"
                            className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                          />
                        </label>
                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">Email Address</span>
                          <input
                            type="email"
                            value={intent.superadmin.email}
                            onChange={(e) =>
                              setIntent({
                                ...intent,
                                superadmin: { ...intent.superadmin, email: e.target.value },
                              })
                            }
                            placeholder="admin@company.com"
                            className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                          />
                        </label>
                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">
                            Password (min 12 characters)
                          </span>
                          <div className="relative flex items-center">
                            <input
                              type={showPrimaryPassword ? 'text' : 'password'}
                              value={intent.superadmin.password}
                              onChange={(e) =>
                                setIntent({
                                  ...intent,
                                  superadmin: { ...intent.superadmin, password: e.target.value },
                                })
                              }
                              className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas pl-3 pr-11 text-sm text-ink-primary"
                            />
                            <button
                              type="button"
                              onClick={() => setShowPrimaryPassword((v) => !v)}
                              aria-label={showPrimaryPassword ? 'Hide password' : 'Show password'}
                              className="absolute right-0 flex h-11 w-11 items-center justify-center rounded-r-lg text-ink-muted hover:text-ink-primary"
                            >
                              {showPrimaryPassword ? (
                                <EyeOff className="h-4 w-4" aria-hidden="true" />
                              ) : (
                                <Eye className="h-4 w-4" aria-hidden="true" />
                              )}
                            </button>
                          </div>
                        </label>
                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">
                            Confirm Password
                          </span>
                          <div className="relative flex items-center">
                            <input
                              type={showConfirmPassword ? 'text' : 'password'}
                              value={confirmPassword}
                              onChange={(e) => setConfirmPassword(e.target.value)}
                              className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas pl-3 pr-11 text-sm text-ink-primary"
                            />
                            <button
                              type="button"
                              onClick={() => setShowConfirmPassword((v) => !v)}
                              aria-label={
                                showConfirmPassword ? 'Hide confirm password' : 'Show confirm password'
                              }
                              className="absolute right-0 flex h-11 w-11 items-center justify-center rounded-r-lg text-ink-muted hover:text-ink-primary"
                            >
                              {showConfirmPassword ? (
                                <EyeOff className="h-4 w-4" aria-hidden="true" />
                              ) : (
                                <Eye className="h-4 w-4" aria-hidden="true" />
                              )}
                            </button>
                          </div>
                        </label>
                      </div>
                    </div>

                    {/* Additional Initial Accounts */}
                    <div className="space-y-4 border-t border-border-subtle pt-5">
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <div>
                          <h3 className="text-sm font-semibold text-ink-primary">
                            Additional Initial Accounts
                          </h3>
                          <p className="mt-0.5 text-xs text-ink-secondary">
                            Optionally pre-create extra admins or team members with assigned roles.
                          </p>
                        </div>
                        <button
                          type="button"
                          onClick={() =>
                            setIntent({
                              ...intent,
                              additional_accounts: [
                                ...(intent.additional_accounts ?? []),
                                { username: '', email: '', password: '', role: 'ADMIN' },
                              ],
                            })
                          }
                          className="min-h-11 inline-flex items-center gap-1.5 rounded-lg border border-border-strong bg-surface-elevated px-3.5 text-xs font-medium text-ink-primary hover:bg-surface-subtle active:bg-surface-hover"
                        >
                          <Plus className="h-4 w-4 text-accent" aria-hidden="true" />
                          <span>Add Account</span>
                        </button>
                      </div>

                      {(intent.additional_accounts ?? []).length === 0 ? (
                        <p className="rounded-xl bg-surface-sidebar px-4 py-3 text-xs text-ink-secondary">
                          No additional accounts added yet. Click <strong>Add Account</strong> to
                          seed more users on first boot.
                        </p>
                      ) : (
                        <div className="divide-y divide-border-subtle">
                          {(intent.additional_accounts ?? []).map((acc, idx) => {
                            const pwVisible = Boolean(visibleAccountPasswords[idx])
                            const updateAcc = (patch: Partial<typeof acc>) => {
                              const next = [...(intent.additional_accounts ?? [])]
                              next[idx] = { ...next[idx], ...patch }
                              setIntent({ ...intent, additional_accounts: next })
                            }
                            const removeAcc = () => {
                              const next = (intent.additional_accounts ?? []).filter(
                                (_, i) => i !== idx,
                              )
                              setIntent({ ...intent, additional_accounts: next })
                            }
                            return (
                              <div key={idx} className="space-y-3 py-4 first:pt-1">
                                <div className="flex items-center justify-between gap-2">
                                  <span className="font-mono text-xs font-medium text-ink-muted tabular-nums">
                                    Account #{idx + 2}
                                  </span>
                                  <button
                                    type="button"
                                    onClick={removeAcc}
                                    aria-label={`Remove account ${idx + 2}`}
                                    className="min-h-9 inline-flex items-center gap-1 rounded-md px-2.5 text-xs font-medium text-status-error hover:bg-status-error-soft"
                                  >
                                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                                    <span>Remove</span>
                                  </button>
                                </div>
                                <div className="grid gap-3 sm:grid-cols-2">
                                  <label className="block space-y-1">
                                    <span className="text-xs font-medium text-ink-secondary">
                                      Username
                                    </span>
                                    <input
                                      type="text"
                                      value={acc.username}
                                      onChange={(e) => updateAcc({ username: e.target.value })}
                                      placeholder="teammate"
                                      className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                                    />
                                  </label>
                                  <label className="block space-y-1">
                                    <span className="text-xs font-medium text-ink-secondary">
                                      Email Address
                                    </span>
                                    <input
                                      type="email"
                                      value={acc.email}
                                      onChange={(e) => updateAcc({ email: e.target.value })}
                                      placeholder="teammate@company.com"
                                      className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                                    />
                                  </label>
                                  <label className="block space-y-1">
                                    <span className="text-xs font-medium text-ink-secondary">
                                      Role
                                    </span>
                                    <select
                                      value={acc.role}
                                      onChange={(e) =>
                                        updateAcc({ role: e.target.value as AccountRole })
                                      }
                                      className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                                    >
                                      {ROLE_OPTIONS.map((opt) => (
                                        <option key={opt.value} value={opt.value}>
                                          {opt.label}
                                        </option>
                                      ))}
                                    </select>
                                  </label>
                                  <label className="block space-y-1">
                                    <span className="text-xs font-medium text-ink-secondary">
                                      Password (min 12 chars)
                                    </span>
                                    <div className="relative flex items-center">
                                      <input
                                        type={pwVisible ? 'text' : 'password'}
                                        value={acc.password}
                                        onChange={(e) => updateAcc({ password: e.target.value })}
                                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas pl-3 pr-11 text-sm text-ink-primary"
                                      />
                                      <button
                                        type="button"
                                        onClick={() =>
                                          setVisibleAccountPasswords((prev) => ({
                                            ...prev,
                                            [idx]: !prev[idx],
                                          }))
                                        }
                                        aria-label={pwVisible ? 'Hide password' : 'Show password'}
                                        className="absolute right-0 flex h-11 w-11 items-center justify-center rounded-r-lg text-ink-muted hover:text-ink-primary"
                                      >
                                        {pwVisible ? (
                                          <EyeOff className="h-4 w-4" aria-hidden="true" />
                                        ) : (
                                          <Eye className="h-4 w-4" aria-hidden="true" />
                                        )}
                                      </button>
                                    </div>
                                  </label>
                                </div>
                              </div>
                            )
                          })}
                        </div>
                      )}
                    </div>
                  </div>
                )}
              </section>
            ) : null}

            {/* SECTION 3: Granular Per-Service Infrastructure */}
            {section === 'infra' ? (
              <section className="space-y-4 rounded-2xl border border-border-subtle bg-surface-elevated p-5 sm:p-6">
                <div>
                  <h2 className="text-base font-semibold text-ink-primary">
                    Infrastructure Services
                  </h2>
                  <p className="mt-1 text-sm text-ink-secondary">
                    Choose <strong>Auto-Managed</strong> to provision a local container
                    automatically, or <strong>External</strong> to connect your own cloud service.
                  </p>
                </div>

                <div className="divide-y divide-border-subtle">
                  {/* PostgreSQL */}
                  <div className="py-4">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div>
                        <p className="text-sm font-semibold text-ink-primary">PostgreSQL</p>
                        <p className="text-xs text-ink-secondary">
                          Primary application database &amp; LangGraph checkpoint store
                        </p>
                      </div>
                      <ModeToggle
                        mode={intent.services.postgres.mode}
                        onChange={(m) => updateServiceMode('postgres', m)}
                      />
                    </div>
                    {intent.services.postgres.mode === 'external' ? (
                      <input
                        type="password"
                        value={intent.services.postgres.external_url}
                        onChange={(e) =>
                          setIntent({
                            ...intent,
                            services: {
                              ...intent.services,
                              postgres: { ...intent.services.postgres, external_url: e.target.value },
                            },
                          })
                        }
                        placeholder="postgresql://user:pass@host:5432/dbname?sslmode=require"
                        className="mt-3 min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                      />
                    ) : null}
                  </div>

                  {/* Redis */}
                  <div className="py-4">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div>
                        <p className="text-sm font-semibold text-ink-primary">Redis</p>
                        <p className="text-xs text-ink-secondary">
                          Session cache, SSE streams &amp; live runtime config sync
                        </p>
                      </div>
                      <ModeToggle
                        mode={intent.services.redis.mode}
                        onChange={(m) => updateServiceMode('redis', m)}
                      />
                    </div>
                    {intent.services.redis.mode === 'external' ? (
                      <div className="mt-3 grid gap-3 sm:grid-cols-2">
                        <input
                          type="text"
                          value={intent.services.redis.external_url}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                redis: { ...intent.services.redis, external_url: e.target.value },
                              },
                            })
                          }
                          placeholder="rediss://host:6379/0"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                        />
                        <input
                          type="password"
                          value={intent.services.redis.key}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                redis: { ...intent.services.redis, key: e.target.value },
                              },
                            })
                          }
                          placeholder="Optional Redis password"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                        />
                      </div>
                    ) : null}
                  </div>

                  {/* Qdrant */}
                  <div className="py-4">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div>
                        <p className="text-sm font-semibold text-ink-primary">Qdrant Vector Store</p>
                        <p className="text-xs text-ink-secondary">
                          Hybrid dense + BM25 sparse semantic retrieval
                        </p>
                      </div>
                      <ModeToggle
                        mode={intent.services.qdrant.mode}
                        onChange={(m) => updateServiceMode('qdrant', m)}
                      />
                    </div>
                    {intent.services.qdrant.mode === 'external' ? (
                      <div className="mt-3 grid gap-3 sm:grid-cols-2">
                        <input
                          type="text"
                          value={intent.services.qdrant.external_url}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                qdrant: { ...intent.services.qdrant, external_url: e.target.value },
                              },
                            })
                          }
                          placeholder="https://<cluster>.cloud.qdrant.io:6333"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                        />
                        <input
                          type="password"
                          value={intent.services.qdrant.api_key}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                qdrant: { ...intent.services.qdrant, api_key: e.target.value },
                              },
                            })
                          }
                          placeholder="Qdrant API Key"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                        />
                      </div>
                    ) : null}
                  </div>

                  {/* Object Storage */}
                  <div className="py-4">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div>
                        <p className="text-sm font-semibold text-ink-primary">
                          Object Storage (MinIO / S3)
                        </p>
                        <p className="text-xs text-ink-secondary">
                          Document uploads, image assets &amp; DuckDB Parquet tables
                        </p>
                      </div>
                      <ModeToggle
                        mode={intent.services.s3.mode}
                        onChange={(m) => updateServiceMode('s3', m)}
                      />
                    </div>
                    {intent.services.s3.mode === 'external' ? (
                      <div className="mt-3 grid gap-3 sm:grid-cols-2">
                        <input
                          type="text"
                          value={intent.services.s3.endpoint_url}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                s3: { ...intent.services.s3, endpoint_url: e.target.value },
                              },
                            })
                          }
                          placeholder="S3 Endpoint URL (blank for native AWS S3)"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                        />
                        <input
                          type="text"
                          value={intent.services.s3.public_endpoint_url}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                s3: { ...intent.services.s3, public_endpoint_url: e.target.value },
                              },
                            })
                          }
                          placeholder="Public Endpoint URL (optional split-horizon)"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                        />
                        <input
                          type="text"
                          value={intent.services.s3.bucket}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                s3: { ...intent.services.s3, bucket: e.target.value },
                              },
                            })
                          }
                          placeholder="Bucket name (e.g. project-storage)"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                        />
                        <input
                          type="text"
                          value={intent.services.s3.region}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                s3: { ...intent.services.s3, region: e.target.value },
                              },
                            })
                          }
                          placeholder="Region (e.g. us-east-1 or auto)"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                        />
                        <input
                          type="text"
                          value={intent.services.s3.access_key}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                s3: { ...intent.services.s3, access_key: e.target.value },
                              },
                            })
                          }
                          placeholder="Access Key ID (blank for IAM/IRSA)"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                        />
                        <div className="relative flex items-center">
                          <input
                            type={showS3Secret ? 'text' : 'password'}
                            value={intent.services.s3.secret_key}
                            onChange={(e) =>
                              setIntent({
                                ...intent,
                                services: {
                                  ...intent.services,
                                  s3: { ...intent.services.s3, secret_key: e.target.value },
                                },
                              })
                            }
                            placeholder="Secret Access Key (blank for IAM/IRSA)"
                            className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas pl-3 pr-11 font-mono text-xs text-ink-primary"
                          />
                          <button
                            type="button"
                            onClick={() => setShowS3Secret((v) => !v)}
                            aria-label={showS3Secret ? 'Hide S3 secret key' : 'Show S3 secret key'}
                            className="absolute right-0 flex h-11 w-11 items-center justify-center rounded-r-lg text-ink-muted hover:text-ink-primary"
                          >
                            {showS3Secret ? (
                              <EyeOff className="h-4 w-4" aria-hidden="true" />
                            ) : (
                              <Eye className="h-4 w-4" aria-hidden="true" />
                            )}
                          </button>
                        </div>
                      </div>
                    ) : null}
                  </div>

                  {/* DuckDB Backend */}
                  <div className="py-4">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div>
                        <p className="text-sm font-semibold text-ink-primary">
                          DuckDB Tabular Backend
                        </p>
                        <p className="text-xs text-ink-secondary">
                          <code className="font-mono">s3_parquet</code> avoids local file locks and
                          enables zero-downtime Blue-Green swaps.
                        </p>
                      </div>
                      <select
                        aria-label="DuckDB backend"
                        value={intent.services.duckdb.backend}
                        onChange={(e) =>
                          setIntent({
                            ...intent,
                            services: {
                              ...intent.services,
                              duckdb: {
                                ...intent.services.duckdb,
                                backend: e.target.value as 's3_parquet' | 'local' | 'motherduck',
                              },
                            },
                          })
                        }
                        className="min-h-11 rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                      >
                        <option value="s3_parquet">s3_parquet (Recommended — Zero-Downtime)</option>
                        <option value="local">local (Single-file lock — ~3-5s restart swap)</option>
                        <option value="motherduck">motherduck (Cloud)</option>
                      </select>
                    </div>
                    {intent.services.duckdb.backend === 'motherduck' ? (
                      <div className="relative mt-3 flex items-center">
                        <input
                          type={showMotherDuckToken ? 'text' : 'password'}
                          value={intent.services.duckdb.motherduck_token}
                          onChange={(e) =>
                            setIntent({
                              ...intent,
                              services: {
                                ...intent.services,
                                duckdb: {
                                  ...intent.services.duckdb,
                                  motherduck_token: e.target.value,
                                },
                              },
                            })
                          }
                          placeholder="MotherDuck Service Token"
                          className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas pl-3 pr-11 font-mono text-xs text-ink-primary"
                        />
                        <button
                          type="button"
                          onClick={() => setShowMotherDuckToken((v) => !v)}
                          aria-label={
                            showMotherDuckToken ? 'Hide MotherDuck token' : 'Show MotherDuck token'
                          }
                          className="absolute right-0 flex h-11 w-11 items-center justify-center rounded-r-lg text-ink-muted hover:text-ink-primary"
                        >
                          {showMotherDuckToken ? (
                            <EyeOff className="h-4 w-4" aria-hidden="true" />
                          ) : (
                            <Eye className="h-4 w-4" aria-hidden="true" />
                          )}
                        </button>
                      </div>
                    ) : null}
                  </div>
                </div>
              </section>
            ) : null}

            {/* SECTION 4: Models — 3 Independent Sections (Main LLM, Embedding Model, Reranker) */}
            {section === 'models' ? (
              <section className="space-y-6 rounded-2xl border border-border-subtle bg-surface-elevated p-5 sm:p-6">
                <div>
                  <h2 className="text-base font-semibold text-ink-primary">Models</h2>
                  <p className="mt-1 text-sm text-ink-secondary">
                    Configure Main LLM, Embedding Model, and optional Reranker independently. Local
                    models are <strong>never</strong> downloaded without your explicit confirmation.
                  </p>
                </div>

                {/* Hardware summary strip */}
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-surface-sidebar px-4 py-3 text-xs text-ink-secondary">
                  <div className="flex items-center gap-2">
                    <HardDrive className="h-4 w-4 text-accent" aria-hidden="true" />
                    <span>
                      Detected hardware:{' '}
                      <strong className="text-ink-primary">{bootstrap.hardware.gpu_name}</strong> (
                      <span className="tabular-nums">{bootstrap.hardware.ram_gb} GB RAM</span>)
                    </span>
                  </div>
                  <span className="font-mono text-ink-primary">
                    Suggested local: {bootstrap.hardware.recommended_llm} (
                    {bootstrap.hardware.recommended_llm_size_gb} GB)
                  </span>
                </div>

                {/* Auto-detected local runtimes (Host Ollama, Local Reranker, Cached HF/Docling Models) */}
                {bootstrap.discovery &&
                (bootstrap.discovery.ollama_running ||
                  bootstrap.discovery.reranker_running ||
                  bootstrap.discovery.cached_hf_models.length > 0) ? (
                  <div className="space-y-3 rounded-xl border border-status-ready/30 bg-status-ready-soft/60 p-4 text-xs">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2 font-medium text-ink-primary">
                        <Sparkles className="h-4 w-4 text-status-ready" aria-hidden="true" />
                        <span>Detected Local Models &amp; Runtimes on This Machine</span>
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        {bootstrap.discovery.ollama_running && bootstrap.discovery.ollama_on_host ? (
                          <button
                            type="button"
                            onClick={() => {
                              const canUpdateEmbeddings = !bootstrap.initialized || indexBoundUnlocked
                              setIntent((prev) => {
                                if (!prev) return prev
                                if (
                                  prev.services.llm.provider_url.trim() &&
                                  !prev.services.llm.provider_url.includes('11434')
                                ) {
                                  savedExternalLLMUrlRef.current =
                                    prev.services.llm.provider_url.trim()
                                }
                                if (prev.services.llm.api_key) {
                                  savedExternalLLMKeyRef.current = prev.services.llm.api_key
                                }
                                if (
                                  prev.services.embeddings.provider_url.trim() &&
                                  !prev.services.embeddings.provider_url.includes('11434')
                                ) {
                                  savedExternalEmbedUrlRef.current =
                                    prev.services.embeddings.provider_url.trim()
                                }
                                if (prev.services.embeddings.api_key) {
                                  savedExternalEmbedKeyRef.current =
                                    prev.services.embeddings.api_key
                                }
                                return {
                                  ...prev,
                                  services: {
                                    ...prev.services,
                                    llm: {
                                      ...prev.services.llm,
                                      mode: 'external',
                                      provider_url: 'http://host.docker.internal:11434/v1',
                                      api_key: '',
                                    },
                                    embeddings: canUpdateEmbeddings
                                      ? {
                                          ...prev.services.embeddings,
                                          mode: 'external',
                                          provider_url: 'http://host.docker.internal:11434/v1',
                                          api_key: '',
                                        }
                                      : prev.services.embeddings,
                                  },
                                }
                              })
                              setFeedback({
                                tone: 'ready',
                                text: canUpdateEmbeddings
                                  ? 'Routed LLM & Embeddings to native host Ollama (http://host.docker.internal:11434/v1) for direct GPU acceleration.'
                                  : 'Routed Main LLM to native host Ollama. Embeddings stayed locked to protect your Qdrant index (click Unlock Embedding Fields to change them).',
                              })
                            }}
                            className="min-h-8 rounded-lg bg-accent px-3 text-xs font-medium text-accent-ink hover:bg-accent-hover"
                          >
                            Use Host Ollama (GPU)
                          </button>
                        ) : null}
                        {bootstrap.discovery.reranker_running &&
                        bootstrap.discovery.reranker_endpoint ? (
                          <button
                            type="button"
                            onClick={() => {
                              const endpoint = bootstrap.discovery?.reranker_endpoint ?? ''
                              const backend = bootstrap.discovery?.reranker_backend ?? 'tei_http'
                              setIntent((prev) => {
                                if (!prev) return prev
                                return {
                                  ...prev,
                                  services: {
                                    ...prev.services,
                                    reranker: {
                                      ...prev.services.reranker,
                                      enabled: true,
                                      backend,
                                      provider_url: endpoint,
                                      api_key: '',
                                    },
                                  },
                                }
                              })
                              setFeedback({
                                tone: 'ready',
                                text: `Enabled detected local reranker at ${endpoint}.`,
                              })
                            }}
                            className="min-h-8 rounded-lg border border-border-strong bg-surface-elevated px-3 text-xs font-medium text-ink-primary hover:bg-surface-subtle"
                          >
                            Use Local Reranker
                          </button>
                        ) : null}
                      </div>
                    </div>

                    {bootstrap.discovery.ollama_running ? (
                      <div className="space-y-1.5 text-ink-secondary">
                        <p>
                          <strong>
                            {bootstrap.discovery.ollama_on_host
                              ? 'Native Host Ollama'
                              : 'Managed Docker Ollama'}
                          </strong>{' '}
                          is running on port 11434
                          {bootstrap.discovery.ollama_models.length > 0
                            ? ` with ${bootstrap.discovery.ollama_models.length} installed model(s):`
                            : ' (no models pulled yet).'}
                        </p>
                        {bootstrap.discovery.ollama_models.length > 0 ? (
                          <div className="flex flex-wrap gap-1.5">
                            {bootstrap.discovery.ollama_models.map((m) => (
                              <span
                                key={m}
                                className="rounded-md border border-border-subtle bg-surface-elevated px-2 py-0.5 font-mono text-[11px] text-ink-primary"
                              >
                                {m}
                              </span>
                            ))}
                          </div>
                        ) : null}
                      </div>
                    ) : null}

                    {bootstrap.discovery.reranker_running ? (
                      <p className="text-ink-secondary">
                        <strong>Local Reranker</strong> detected at{' '}
                        <code className="font-mono text-ink-primary">
                          {bootstrap.discovery.reranker_endpoint}
                        </code>
                        .
                      </p>
                    ) : null}

                    {bootstrap.discovery.cached_hf_models.length > 0 ? (
                      <div className="space-y-1 text-ink-secondary">
                        <p>
                          <strong>Cached in persistent model volume</strong> (survives redeploys):
                        </p>
                        <div className="flex flex-wrap gap-1.5">
                          {bootstrap.discovery.cached_hf_models.map((m) => (
                            <span
                              key={m}
                              className="rounded-md border border-border-subtle bg-surface-elevated px-2 py-0.5 font-mono text-[11px] text-ink-primary"
                            >
                              {m}
                            </span>
                          ))}
                        </div>
                      </div>
                    ) : null}
                  </div>
                ) : null}

                {/* 1. Main Multimodal LLM */}
                <div className="space-y-4 border-t border-border-subtle pt-5">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                      <h3 className="text-sm font-semibold text-ink-primary">
                        Main Multimodal LLM
                      </h3>
                      <p className="mt-0.5 text-xs text-ink-secondary">
                        Vision-capable primary chat &amp; document understanding model.
                      </p>
                    </div>
                    <ModeToggle
                      mode={intent.services.llm.mode}
                      managedLabel="Local Ollama"
                      externalLabel="Cloud / External API"
                      onChange={(m) => {
                        setIntent((prev) => {
                          if (!prev) return prev
                          if (
                            prev.services.llm.mode === 'external' &&
                            prev.services.llm.provider_url.trim() &&
                            !prev.services.llm.provider_url.includes('11434')
                          ) {
                            savedExternalLLMUrlRef.current = prev.services.llm.provider_url.trim()
                          }
                          if (prev.services.llm.api_key) {
                            savedExternalLLMKeyRef.current = prev.services.llm.api_key
                          }
                          const nextURL =
                            m === 'external'
                              ? prev.services.llm.provider_url.includes('11434') ||
                                !prev.services.llm.provider_url.trim()
                                ? savedExternalLLMUrlRef.current
                                : prev.services.llm.provider_url
                              : 'http://ollama:11434/v1'
                          const nextKey =
                            m === 'external'
                              ? prev.services.llm.api_key || savedExternalLLMKeyRef.current
                              : prev.services.llm.api_key
                          return {
                            ...prev,
                            services: {
                              ...prev.services,
                              llm: {
                                ...prev.services.llm,
                                mode: m,
                                provider_url: nextURL,
                                api_key: nextKey,
                              },
                            },
                          }
                        })
                      }}
                    />
                  </div>

                  <div className="grid gap-4 sm:grid-cols-2">
                    {intent.services.llm.mode === 'external' ? (
                      <>
                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">
                            LLM Provider Base URL
                          </span>
                          <input
                            type="text"
                            value={intent.services.llm.provider_url}
                            onChange={(e) => {
                              const val = e.target.value
                              if (val.trim() && !val.includes('11434')) {
                                savedExternalLLMUrlRef.current = val.trim()
                              }
                              setIntent({
                                ...intent,
                                services: {
                                  ...intent.services,
                                  llm: { ...intent.services.llm, provider_url: val },
                                },
                              })
                            }}
                            className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                          />
                        </label>
                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">LLM API Key</span>
                          <div className="relative flex items-center">
                            <input
                              type={showLLMKey ? 'text' : 'password'}
                              value={intent.services.llm.api_key}
                              onChange={(e) => {
                                const val = e.target.value
                                if (val) savedExternalLLMKeyRef.current = val
                                setIntent({
                                  ...intent,
                                  services: {
                                    ...intent.services,
                                    llm: { ...intent.services.llm, api_key: val },
                                  },
                                })
                              }}
                              className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas pl-3 pr-11 font-mono text-xs text-ink-primary"
                            />
                            <button
                              type="button"
                              onClick={() => setShowLLMKey((v) => !v)}
                              aria-label={showLLMKey ? 'Hide LLM API key' : 'Show LLM API key'}
                              className="absolute right-0 flex h-11 w-11 items-center justify-center rounded-r-lg text-ink-muted hover:text-ink-primary"
                            >
                              {showLLMKey ? (
                                <EyeOff className="h-4 w-4" aria-hidden="true" />
                              ) : (
                                <Eye className="h-4 w-4" aria-hidden="true" />
                              )}
                            </button>
                          </div>
                        </label>
                      </>
                    ) : null}

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Primary Vision-Capable Model
                      </span>
                      <input
                        type="text"
                        value={intent.services.llm.main_model}
                        onChange={(e) =>
                          setIntent({
                            ...intent,
                            services: {
                              ...intent.services,
                              llm: { ...intent.services.llm, main_model: e.target.value },
                            },
                          })
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                      />
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Optional Router Model
                      </span>
                      <input
                        type="text"
                        value={intent.services.llm.router_model}
                        onChange={(e) =>
                          setIntent({
                            ...intent,
                            services: {
                              ...intent.services,
                              llm: { ...intent.services.llm, router_model: e.target.value },
                            },
                          })
                        }
                        placeholder="Blank defaults to Primary Model"
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                      />
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Image Delivery Mode
                      </span>
                      <select
                        value={intent.services.llm.image_delivery}
                        onChange={(e) =>
                          setIntent({
                            ...intent,
                            services: {
                              ...intent.services,
                              llm: {
                                ...intent.services.llm,
                                image_delivery: e.target.value as
                                  | 'auto'
                                  | 'base64'
                                  | 'presigned_url',
                              },
                            },
                          })
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                      >
                        <option value="auto">auto (Recommended)</option>
                        <option value="base64">base64 (Inline images)</option>
                        <option value="presigned_url">presigned_url (Public S3 links)</option>
                      </select>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Reasoning Effort (Optional)
                      </span>
                      <select
                        value={intent.services.llm.reasoning_effort}
                        onChange={(e) =>
                          setIntent({
                            ...intent,
                            services: {
                              ...intent.services,
                              llm: {
                                ...intent.services.llm,
                                reasoning_effort: e.target.value as
                                  | ''
                                  | 'none'
                                  | 'minimal'
                                  | 'low'
                                  | 'medium'
                                  | 'high',
                              },
                            },
                          })
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                      >
                        <option value="">Omit (Provider default)</option>
                        <option value="none">none</option>
                        <option value="minimal">minimal</option>
                        <option value="low">low</option>
                        <option value="medium">medium</option>
                        <option value="high">high</option>
                      </select>
                    </label>
                  </div>
                </div>

                {/* 2. Embedding Model (Completely Independent) */}
                <div className="space-y-4 border-t border-border-subtle pt-5">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                      <h3 className="flex items-center gap-1.5 text-sm font-semibold text-ink-primary">
                        <span>Embedding Model</span>
                        {bootstrap.initialized && !indexBoundUnlocked ? (
                          <Lock className="h-3.5 w-3.5 text-status-pending" aria-hidden="true" />
                        ) : null}
                      </h3>
                      <p className="mt-0.5 text-xs text-ink-secondary">
                        Independent dense embedding provider and model for Qdrant semantic search.
                      </p>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      {bootstrap.initialized && !indexBoundUnlocked ? (
                        <button
                          type="button"
                          onClick={() => setIndexBoundModalOpen(true)}
                          className="min-h-9 inline-flex items-center gap-1.5 rounded-lg border border-status-pending/40 bg-status-pending-soft px-3 text-xs font-medium text-status-pending hover:opacity-90"
                        >
                          <Lock className="h-3.5 w-3.5" aria-hidden="true" />
                          <span>Unlock Embedding Fields</span>
                        </button>
                      ) : null}
                      <ModeToggle
                        mode={intent.services.embeddings.mode}
                        managedLabel="Local Ollama"
                        externalLabel="Cloud / External API"
                        disabled={bootstrap.initialized && !indexBoundUnlocked}
                        onChange={(m) => {
                          setIntent((prev) => {
                            if (!prev) return prev
                            if (
                              prev.services.embeddings.mode === 'external' &&
                              prev.services.embeddings.provider_url.trim() &&
                              !prev.services.embeddings.provider_url.includes('11434')
                            ) {
                              savedExternalEmbedUrlRef.current =
                                prev.services.embeddings.provider_url.trim()
                            }
                            if (prev.services.embeddings.api_key) {
                              savedExternalEmbedKeyRef.current = prev.services.embeddings.api_key
                            }
                            const fallbackExternalUrl =
                              savedExternalEmbedUrlRef.current ||
                              (prev.services.llm.mode === 'external' &&
                              !prev.services.llm.provider_url.includes('11434')
                                ? prev.services.llm.provider_url.trim()
                                : '')
                            const nextURL =
                              m === 'external'
                                ? prev.services.embeddings.provider_url.includes('11434') ||
                                  !prev.services.embeddings.provider_url.trim()
                                  ? fallbackExternalUrl
                                  : prev.services.embeddings.provider_url
                                : 'http://ollama:11434/v1'
                            const nextKey =
                              m === 'external'
                                ? prev.services.embeddings.api_key ||
                                  savedExternalEmbedKeyRef.current
                                : prev.services.embeddings.api_key
                            return {
                              ...prev,
                              services: {
                                ...prev.services,
                                embeddings: {
                                  ...prev.services.embeddings,
                                  mode: m,
                                  provider_url: nextURL,
                                  api_key: nextKey,
                                },
                              },
                            }
                          })
                        }}
                      />
                    </div>
                  </div>

                  <div className="grid gap-4 sm:grid-cols-2">
                    {intent.services.embeddings.mode === 'external' ? (
                      <>
                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">
                            Embedding Provider Base URL
                          </span>
                          <input
                            type="text"
                            disabled={bootstrap.initialized && !indexBoundUnlocked}
                            value={intent.services.embeddings.provider_url}
                            placeholder={
                              intent.services.llm.mode === 'external' &&
                              intent.services.llm.provider_url.trim()
                                ? intent.services.llm.provider_url.trim()
                                : 'https://api.openai.com/v1'
                            }
                            onChange={(e) => {
                              const val = e.target.value
                              if (val.trim() && val.trim() !== 'http://ollama:11434/v1') {
                                savedExternalEmbedUrlRef.current = val.trim()
                              }
                              setIntent({
                                ...intent,
                                services: {
                                  ...intent.services,
                                  embeddings: {
                                    ...intent.services.embeddings,
                                    provider_url: val,
                                  },
                                },
                              })
                            }}
                            className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary disabled:opacity-60"
                          />
                        </label>
                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">
                            Embedding API Key
                          </span>
                          <div className="relative flex items-center">
                            <input
                              type={showEmbedKey ? 'text' : 'password'}
                              value={intent.services.embeddings.api_key}
                              onChange={(e) =>
                                setIntent({
                                  ...intent,
                                  services: {
                                    ...intent.services,
                                    embeddings: {
                                      ...intent.services.embeddings,
                                      api_key: e.target.value,
                                    },
                                  },
                                })
                              }
                              className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas pl-3 pr-11 font-mono text-xs text-ink-primary"
                            />
                            <button
                              type="button"
                              onClick={() => setShowEmbedKey((v) => !v)}
                              aria-label={
                                showEmbedKey ? 'Hide embedding API key' : 'Show embedding API key'
                              }
                              className="absolute right-0 flex h-11 w-11 items-center justify-center rounded-r-lg text-ink-muted hover:text-ink-primary"
                            >
                              {showEmbedKey ? (
                                <EyeOff className="h-4 w-4" aria-hidden="true" />
                              ) : (
                                <Eye className="h-4 w-4" aria-hidden="true" />
                              )}
                            </button>
                          </div>
                        </label>
                      </>
                    ) : null}

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">Embedding Model</span>
                      <input
                        type="text"
                        disabled={bootstrap.initialized && !indexBoundUnlocked}
                        value={intent.services.embeddings.model}
                        onChange={(e) =>
                          setIntent({
                            ...intent,
                            services: {
                              ...intent.services,
                              embeddings: { ...intent.services.embeddings, model: e.target.value },
                            },
                          })
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary disabled:opacity-60"
                      />
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Embedding Dimensions (Optional)
                      </span>
                      <input
                        type="text"
                        disabled={bootstrap.initialized && !indexBoundUnlocked}
                        value={intent.services.embeddings.dimensions}
                        onChange={(e) =>
                          setIntent({
                            ...intent,
                            services: {
                              ...intent.services,
                              embeddings: {
                                ...intent.services.embeddings,
                                dimensions: e.target.value,
                              },
                            },
                          })
                        }
                        placeholder="Auto-detected (e.g. 768, 1536, 3072)"
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary disabled:opacity-60"
                      />
                    </label>
                  </div>

                  <label className="flex cursor-pointer items-center gap-2.5 text-xs text-ink-secondary">
                    <input
                      type="checkbox"
                      disabled={bootstrap.initialized && !indexBoundUnlocked}
                      checked={intent.services.embeddings.send_dimensions}
                      onChange={(e) =>
                        setIntent({
                          ...intent,
                          services: {
                            ...intent.services,
                            embeddings: {
                              ...intent.services.embeddings,
                              send_dimensions: e.target.checked,
                            },
                          },
                        })
                      }
                      className="h-4 w-4 accent-[var(--rem-accent)] disabled:opacity-60"
                    />
                    <span>
                      Send <code className="font-mono">dimensions</code> parameter in embedding
                      requests (enable only for Matryoshka-capable providers)
                    </span>
                  </label>
                </div>

                {/* 3. Reranker Configuration (Optional — Off by default, never auto-downloads) */}
                <div className="space-y-4 border-t border-border-subtle pt-5">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                      <h3 className="text-sm font-semibold text-ink-primary">
                        Reranker Model (Optional)
                      </h3>
                      <p className="mt-0.5 text-xs text-ink-secondary">
                        Off by default (Rem falls back cleanly to hybrid dense + BM25 RRF). Enable
                        to re-score retrieved chunks via Cohere, Jina, TEI, or a local cross-encoder.
                      </p>
                    </div>
                    <label className="inline-flex cursor-pointer items-center gap-2 text-sm font-medium text-ink-primary">
                      <input
                        type="checkbox"
                        checked={intent.services.reranker.enabled}
                        onChange={(e) =>
                          setIntent({
                            ...intent,
                            services: {
                              ...intent.services,
                              reranker: {
                                ...intent.services.reranker,
                                enabled: e.target.checked,
                              },
                            },
                          })
                        }
                        className="h-4 w-4 accent-[var(--rem-accent)]"
                      />
                      <span>Enable Reranker</span>
                    </label>
                  </div>

                  {intent.services.reranker.enabled ? (
                    <div className="space-y-4">
                      <div className="grid gap-4 sm:grid-cols-2">
                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">
                            Reranker Backend
                          </span>
                          <select
                            value={intent.services.reranker.backend}
                            onChange={(e) =>
                              setIntent({
                                ...intent,
                                services: {
                                  ...intent.services,
                                  reranker: {
                                    ...intent.services.reranker,
                                    backend: e.target.value as RerankerBackend,
                                  },
                                },
                              })
                            }
                            className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 text-sm text-ink-primary"
                          >
                            <option value="litellm_rerank">
                              litellm_rerank (Cohere / Jina / Cloud API)
                            </option>
                            <option value="tei_http">
                              tei_http (Self-hosted HuggingFace TEI)
                            </option>
                            <option value="local_cross_encoder">
                              local_cross_encoder (Local CPU/GPU model)
                            </option>
                          </select>
                        </label>

                        <label className="block space-y-1.5">
                          <span className="text-sm font-medium text-ink-primary">
                            Reranker Model Name
                          </span>
                          <input
                            type="text"
                            value={intent.services.reranker.model}
                            onChange={(e) =>
                              setIntent({
                                ...intent,
                                services: {
                                  ...intent.services,
                                  reranker: {
                                    ...intent.services.reranker,
                                    model: e.target.value,
                                  },
                                },
                              })
                            }
                            className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                          />
                        </label>

                        {intent.services.reranker.backend === 'litellm_rerank' ? (
                          <label className="block space-y-1.5">
                            <span className="text-sm font-medium text-ink-primary">
                              Reranker Provider
                            </span>
                            <input
                              type="text"
                              value={intent.services.reranker.provider}
                              onChange={(e) =>
                                setIntent({
                                  ...intent,
                                  services: {
                                    ...intent.services,
                                    reranker: {
                                      ...intent.services.reranker,
                                      provider: e.target.value,
                                    },
                                  },
                                })
                              }
                              className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                            />
                          </label>
                        ) : null}

                        {intent.services.reranker.backend !== 'local_cross_encoder' ? (
                          <>
                            <label className="block space-y-1.5">
                              <span className="text-sm font-medium text-ink-primary">
                                Reranker Endpoint URL
                              </span>
                              <input
                                type="text"
                                value={intent.services.reranker.provider_url}
                                onChange={(e) =>
                                  setIntent({
                                    ...intent,
                                    services: {
                                      ...intent.services,
                                      reranker: {
                                        ...intent.services.reranker,
                                        provider_url: e.target.value,
                                      },
                                    },
                                  })
                                }
                                className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary"
                              />
                            </label>
                            <label className="block space-y-1.5">
                              <span className="text-sm font-medium text-ink-primary">
                                Reranker API Key
                              </span>
                              <div className="relative flex items-center">
                                <input
                                  type={showRerankerKey ? 'text' : 'password'}
                                  value={intent.services.reranker.api_key}
                                  onChange={(e) =>
                                    setIntent({
                                      ...intent,
                                      services: {
                                        ...intent.services,
                                        reranker: {
                                          ...intent.services.reranker,
                                          api_key: e.target.value,
                                        },
                                      },
                                    })
                                  }
                                  placeholder="Optional for local TEI"
                                  className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas pl-3 pr-11 font-mono text-xs text-ink-primary"
                                />
                                <button
                                  type="button"
                                  onClick={() => setShowRerankerKey((v) => !v)}
                                  aria-label={showRerankerKey ? 'Hide reranker API key' : 'Show reranker API key'}
                                  className="absolute right-0 flex h-11 w-11 items-center justify-center rounded-r-lg text-ink-muted hover:text-ink-primary"
                                >
                                  {showRerankerKey ? (
                                    <EyeOff className="h-4 w-4" aria-hidden="true" />
                                  ) : (
                                    <Eye className="h-4 w-4" aria-hidden="true" />
                                  )}
                                </button>
                              </div>
                            </label>
                          </>
                        ) : (
                          <div className="sm:col-span-2 space-y-2.5 rounded-xl border border-status-pending/30 bg-status-pending-soft px-4 py-3 text-xs text-ink-primary">
                            <p>
                              {bootstrap.discovery?.cached_hf_models?.some(
                                (m) =>
                                  m.toLowerCase() ===
                                  intent.services.reranker.model.trim().toLowerCase(),
                              ) ? (
                                <>
                                  <strong className="text-status-ready">Already cached:</strong>{' '}
                                  <code className="font-mono">{intent.services.reranker.model}</code>{' '}
                                  is stored in <code className="font-mono">rem_model_cache</code> and
                                  will be reused immediately.
                                </>
                              ) : (
                                <>
                                  <strong>Persistent local cache:</strong> Selecting{' '}
                                  <code className="font-mono">local_cross_encoder</code> downloads
                                  the HuggingFace weights once into{' '}
                                  <code className="font-mono">rem_model_cache</code> so they survive
                                  all future redeploys.
                                </>
                              )}
                            </p>
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="text-ink-secondary">Recommended CPU models:</span>
                              {[
                                'cross-encoder/ms-marco-MiniLM-L-6-v2',
                                'BAAI/bge-reranker-base',
                              ].map((preset) => (
                                <button
                                  key={preset}
                                  type="button"
                                  onClick={() =>
                                    setIntent({
                                      ...intent,
                                      services: {
                                        ...intent.services,
                                        reranker: {
                                          ...intent.services.reranker,
                                          model: preset,
                                        },
                                      },
                                    })
                                  }
                                  className="rounded-md border border-border-strong bg-surface-elevated px-2 py-1 font-mono text-[11px] text-ink-primary hover:bg-surface-subtle"
                                >
                                  {preset}
                                </button>
                              ))}
                            </div>
                          </div>
                        )}
                      </div>
                    </div>
                  ) : null}
                </div>

                {intent.services.llm.mode === 'managed' ||
                intent.services.embeddings.mode === 'managed' ||
                intent.services.llm.provider_url.includes('11434') ||
                intent.services.embeddings.provider_url.includes('11434') ? (
                  <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border-subtle pt-4">
                    <p className="text-sm text-ink-secondary">
                      Check whether these models are already present in Ollama before deploying.
                    </p>
                    <button
                      type="button"
                      onClick={() => void handleCheckLocalModels()}
                      disabled={checkingModels}
                      className="min-h-11 inline-flex items-center gap-2 rounded-lg border border-border-strong bg-surface-elevated px-4 text-sm font-medium text-ink-primary hover:bg-surface-subtle"
                    >
                      <Sparkles className="h-4 w-4 text-accent" aria-hidden="true" />
                      <span>{checkingModels ? 'Checking Ollama...' : 'Check Local Models'}</span>
                    </button>
                  </div>
                ) : null}
              </section>
            ) : null}

            {/* SECTION 5: Model Memory & Compaction Seed */}
            {section === 'memory' ? (
              <section className="space-y-6 rounded-2xl border border-border-subtle bg-surface-elevated p-5 sm:p-6">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div>
                    <h2 className="text-base font-semibold text-ink-primary">
                      Model Memory &amp; Compaction Defaults
                    </h2>
                    <p className="mt-1 text-sm text-ink-secondary">
                      Configure Topic Bucket compaction thresholds, recall budgets, and user/project
                      memory limits seeded into PostgreSQL &amp; Redis on initial deployment. After
                      boot, administrators can live-tune these values without restart in{' '}
                      <span className="font-medium text-ink-primary">Rem Admin Settings</span>.
                    </p>
                  </div>
                  <button
                    type="button"
                    onClick={() =>
                      setIntent({
                        ...intent,
                        memory: { ...DEFAULT_MEMORY_CONFIG },
                      })
                    }
                    className="min-h-11 inline-flex items-center gap-1.5 rounded-lg border border-border-strong bg-surface-elevated px-3.5 text-xs font-medium text-ink-primary hover:bg-surface-subtle"
                  >
                    <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
                    <span>Reset Defaults</span>
                  </button>
                </div>

                {bootstrap.initialized ? (
                  <div className="rounded-xl border border-accent/25 bg-accent-soft/60 px-4 py-3 text-xs text-ink-secondary">
                    <span className="font-medium text-accent">Seed-if-absent behavior:</span>{' '}
                    Because this cluster is already initialized, changing these values updates the
                    deployment seed file for fresh installs without overwriting existing live edits
                    made inside Rem Admin Settings.
                  </div>
                ) : null}

                {memoryHysteresisInvalid ? (
                  <div className="flex items-start gap-2 rounded-xl border border-status-error/30 bg-status-error-soft px-4 py-3 text-xs text-status-error">
                    <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                    <span>
                      <strong>Stay-on-Topic Threshold</strong> (
                      {intent.memory.active_sticky_threshold}) must be strictly greater than{' '}
                      <strong>Resume Prior Topic Threshold</strong> (
                      {intent.memory.return_topic_threshold}).
                    </span>
                  </div>
                ) : null}

                {/* Group 1: Compaction & Living Topic Briefs */}
                <div className="space-y-4 border-t border-border-subtle pt-5">
                  <div>
                    <h3 className="text-sm font-semibold text-ink-primary">
                      Compaction &amp; Living Topic Briefs
                    </h3>
                    <p className="mt-0.5 text-xs text-ink-secondary">
                      Controls when uncompacted conversation turns inside a topic are summarized
                      into a Two-Band Living Topic Brief.
                    </p>
                  </div>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Compaction Token Threshold
                      </span>
                      <input
                        type="number"
                        min={200}
                        max={32000}
                        step={100}
                        value={intent.memory.compaction_token_threshold}
                        onChange={(e) =>
                          updateMemoryField('compaction_token_threshold', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Uncompacted raw tokens per topic before background compaction runs (200–32,000; default 4,000).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Target Topic Brief Size (Tokens)
                      </span>
                      <input
                        type="number"
                        min={100}
                        max={8000}
                        step={50}
                        value={intent.memory.default_max_brief_tokens}
                        onChange={(e) =>
                          updateMemoryField('default_max_brief_tokens', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Target token budget for each compressed topic brief (100–8,000; default 1,500).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Max Raw Turns Safety Cap
                      </span>
                      <input
                        type="number"
                        min={1}
                        max={100}
                        step={1}
                        value={intent.memory.max_uncompacted_batch}
                        onChange={(e) =>
                          updateMemoryField('max_uncompacted_batch', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Forces compaction when a topic reaches this many raw turns even for short messages (default 40).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Summarizer Max Output Tokens
                      </span>
                      <input
                        type="number"
                        min={256}
                        max={32768}
                        step={100}
                        value={intent.memory.summarizer_max_tokens}
                        onChange={(e) =>
                          updateMemoryField('summarizer_max_tokens', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Output token ceiling per compaction call (default 2,500).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Recent Verbatim Turns Kept
                      </span>
                      <input
                        type="number"
                        min={1}
                        max={20}
                        step={1}
                        value={intent.memory.recent_turns_limit}
                        onChange={(e) =>
                          updateMemoryField('recent_turns_limit', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Latest turns always kept verbatim in short-term memory (default 3).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Cold Archive Inactivity Gap (Turns)
                      </span>
                      <input
                        type="number"
                        min={5}
                        max={1000}
                        step={5}
                        value={intent.memory.cold_archive_turn_gap}
                        onChange={(e) =>
                          updateMemoryField('cold_archive_turn_gap', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Turns without activity before an older topic is archived (default 50).
                      </span>
                    </label>
                  </div>
                </div>

                {/* Group 2: Cross-Conversation Memory Budgets (Tier 2 & Tier 3) */}
                <div className="space-y-4 border-t border-border-subtle pt-5">
                  <div>
                    <h3 className="text-sm font-semibold text-ink-primary">
                      Global &amp; Project Memory Budgets
                    </h3>
                    <p className="mt-0.5 text-xs text-ink-secondary">
                      Token budgets for private standing user preferences (Tier 2) and per-folder
                      project memory (Tier 3) injected into the cached system prefix.
                    </p>
                  </div>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Global User Memory Budget (Tokens)
                      </span>
                      <input
                        type="number"
                        min={100}
                        max={4000}
                        step={50}
                        value={intent.memory.global_memory_token_budget}
                        onChange={(e) =>
                          updateMemoryField('global_memory_token_budget', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Applies to each user&apos;s personal rules &amp; preferences (default 450).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Project / Folder Memory Budget (Tokens)
                      </span>
                      <input
                        type="number"
                        min={100}
                        max={4000}
                        step={50}
                        value={intent.memory.folder_memory_token_budget}
                        onChange={(e) =>
                          updateMemoryField('folder_memory_token_budget', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Applies to folder-scoped project context inherited by conversations (default 600).
                      </span>
                    </label>
                  </div>
                </div>

                {/* Group 3: Dynamic Topic RAG & Drift Routing */}
                <div className="space-y-4 border-t border-border-subtle pt-5">
                  <div>
                    <h3 className="text-sm font-semibold text-ink-primary">
                      Dynamic Topic Recall &amp; Drift Routing
                    </h3>
                    <p className="mt-0.5 text-xs text-ink-secondary">
                      Similarity thresholds and token budgets governing how Rem matches queries to
                      active or past topic buckets.
                    </p>
                  </div>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Max Recalled Topics (K)
                      </span>
                      <input
                        type="number"
                        min={1}
                        max={50}
                        step={1}
                        value={intent.memory.topic_prune_max_k}
                        onChange={(e) =>
                          updateMemoryField('topic_prune_max_k', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Maximum topic buckets retrieved per query (default 2).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Recalled Topic Token Budget
                      </span>
                      <input
                        type="number"
                        min={64}
                        max={32000}
                        step={100}
                        value={intent.memory.topic_prune_token_budget}
                        onChange={(e) =>
                          updateMemoryField('topic_prune_token_budget', e.target.value, 'int')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Max tokens injected from recalled topic briefs (default 3,500).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Min Topic Recall Score
                      </span>
                      <input
                        type="number"
                        min={0}
                        max={1}
                        step={0.01}
                        value={intent.memory.topic_prune_min_score}
                        onChange={(e) =>
                          updateMemoryField('topic_prune_min_score', e.target.value, 'float')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Minimum hybrid relevance score to recall a topic (default 0.45).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Topic Deduplication Threshold
                      </span>
                      <input
                        type="number"
                        min={0}
                        max={1}
                        step={0.01}
                        value={intent.memory.dedup_threshold}
                        onChange={(e) =>
                          updateMemoryField('dedup_threshold', e.target.value, 'float')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Cosine similarity cutoff to reuse an existing topic instead of creating a duplicate (default 0.85).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Stay-on-Topic Threshold
                      </span>
                      <input
                        type="number"
                        min={0}
                        max={1}
                        step={0.01}
                        value={intent.memory.active_sticky_threshold}
                        onChange={(e) =>
                          updateMemoryField('active_sticky_threshold', e.target.value, 'float')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Similarity needed to keep a turn inside the active topic (default 0.78).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Resume Prior Topic Threshold
                      </span>
                      <input
                        type="number"
                        min={0}
                        max={1}
                        step={0.01}
                        value={intent.memory.return_topic_threshold}
                        onChange={(e) =>
                          updateMemoryField('return_topic_threshold', e.target.value, 'float')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Minimum similarity to reopen an earlier topic bucket (must stay below Stay-on-Topic; default 0.72).
                      </span>
                    </label>

                    <label className="block space-y-1.5">
                      <span className="text-sm font-medium text-ink-primary">
                        Topic Switch Margin
                      </span>
                      <input
                        type="number"
                        min={0}
                        max={1}
                        step={0.01}
                        value={intent.memory.return_margin}
                        onChange={(e) =>
                          updateMemoryField('return_margin', e.target.value, 'float')
                        }
                        className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-sm tabular-nums text-ink-primary"
                      />
                      <span className="block text-xs text-ink-muted">
                        Score lead required over the active topic before switching back (default 0.08).
                      </span>
                    </label>
                  </div>
                </div>
              </section>
            ) : null}

            {/* SECTION 6: Advanced Tier 0 Manifest Editor */}
            {section === 'tier0' ? (
              <section className="space-y-5 rounded-2xl border border-border-subtle bg-surface-elevated p-5 sm:p-6">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div>
                    <h2 className="text-base font-semibold text-ink-primary">
                      Advanced Infrastructure Configuration
                    </h2>
                    <p className="mt-1 text-sm text-ink-secondary">
                      Generated dynamically from the server manifest (v{bootstrap.manifest.schema_version}).
                      AI retrieval weights, budgets, and thresholds are tuned live inside Rem Admin
                      Settings and are intentionally excluded here.
                    </p>
                  </div>
                  {bootstrap.initialized && !indexBoundUnlocked ? (
                    <button
                      type="button"
                      onClick={() => setIndexBoundModalOpen(true)}
                      className="min-h-11 inline-flex items-center gap-1.5 rounded-lg border border-status-pending/40 bg-status-pending-soft px-3.5 text-xs font-medium text-status-pending hover:opacity-90"
                    >
                      <Lock className="h-3.5 w-3.5" aria-hidden="true" />
                      <span>Unlock Index-Bound Fields</span>
                    </button>
                  ) : null}
                </div>

                <div className="space-y-6">
                  {manifestGroups.map((grp) => (
                    <div key={grp.group} className="border-t border-border-subtle pt-4">
                      <h3 className="text-sm font-semibold text-ink-primary">{grp.label}</h3>
                      <div className="mt-3 divide-y divide-border-subtle">
                        {grp.items.map((field) => {
                          const locked = field.index_bound && bootstrap.initialized && !indexBoundUnlocked
                          const currentVal =
                            intent.tier0_overrides[field.env_var] ??
                            (field.default != null ? String(field.default) : '')
                          return (
                            <div
                              key={field.env_var}
                              className="grid gap-3 py-3 sm:grid-cols-12 sm:items-center"
                            >
                              <div className="sm:col-span-6">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <span className="text-sm font-medium text-ink-primary">
                                    {field.label}
                                  </span>
                                  {field.bridged_to_tier1 ? (
                                    <span className="rounded-full bg-accent-soft px-2 py-0.5 text-[11px] font-medium text-accent">
                                      Live in Admin UI
                                    </span>
                                  ) : null}
                                  {field.index_bound ? (
                                    <span className="inline-flex items-center gap-1 rounded-full bg-status-pending-soft px-2 py-0.5 text-[11px] font-medium text-status-pending">
                                      <Lock className="h-3 w-3" aria-hidden="true" />
                                      Index-Bound
                                    </span>
                                  ) : null}
                                </div>
                                <p className="mt-0.5 font-mono text-[11px] text-ink-muted">
                                  {field.env_var}
                                </p>
                                <p className="mt-0.5 text-xs text-ink-secondary">
                                  {field.description}
                                </p>
                              </div>
                              <div className="sm:col-span-6">
                                <input
                                  type={field.is_secret ? 'password' : 'text'}
                                  disabled={locked}
                                  value={currentVal}
                                  placeholder={field.is_secret ? '••••••••' : 'Default'}
                                  onChange={(e) =>
                                    setIntent({
                                      ...intent,
                                      tier0_overrides: {
                                        ...intent.tier0_overrides,
                                        [field.env_var]: e.target.value,
                                      },
                                    })
                                  }
                                  className="min-h-11 w-full rounded-lg border border-border-strong bg-surface-canvas px-3 font-mono text-xs text-ink-primary disabled:opacity-60"
                                />
                              </div>
                            </div>
                          )
                        })}
                      </div>
                    </div>
                  ))}
                </div>
              </section>
            ) : null}

            {/* SECTION 6: Pre-Flight Probes, Deploy & Rollback */}
            {section === 'deploy' ? (
              <section className="space-y-5">
                <div className="rounded-2xl border border-border-subtle bg-surface-elevated p-5 sm:p-6">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                      <h2 className="text-base font-semibold text-ink-primary">
                        Pre-Flight Connectivity &amp; Vision Probes
                      </h2>
                      <p className="mt-1 text-sm text-ink-secondary">
                        Verify database, cache, vector store, storage, and multimodal vision before
                        switching live traffic.
                      </p>
                    </div>
                    <button
                      type="button"
                      onClick={() => void handleRunProbes()}
                      disabled={probing}
                      className="min-h-11 inline-flex items-center gap-2 rounded-lg border border-border-strong bg-surface-elevated px-4 text-sm font-medium text-ink-primary hover:bg-surface-subtle"
                    >
                      <RefreshCw className={`h-4 w-4 ${probing ? 'animate-spin' : ''}`} />
                      <span>{probing ? 'Checking...' : 'Run Pre-Flight Check'}</span>
                    </button>
                  </div>

                  {probes.length === 0 ? (
                    <div className="mt-4 rounded-xl bg-surface-sidebar px-4 py-6 text-center text-sm text-ink-secondary">
                      No checks run yet. Click <strong>Run Pre-Flight Check</strong> to verify all
                      configured connections.
                    </div>
                  ) : (
                    <ul className="mt-4 divide-y divide-border-subtle">
                      {probes.map((probe) => (
                        <li
                          key={probe.id}
                          className="flex flex-wrap items-center justify-between gap-2 py-3"
                        >
                          <div>
                            <p className="text-sm font-medium text-ink-primary">{probe.label}</p>
                            <p className="text-xs text-ink-secondary">{probe.detail}</p>
                            {probe.remediation ? (
                              <p className="mt-0.5 text-xs text-status-error">{probe.remediation}</p>
                            ) : null}
                          </div>
                          <StatusBadge
                            status={probe.status}
                            label={
                              probe.status === 'ready'
                                ? 'Connected'
                                : probe.status === 'error'
                                  ? 'Action Needed'
                                  : 'Pending'
                            }
                          />
                        </li>
                      ))}
                    </ul>
                  )}
                </div>

                {/* Interactive Rollout Activity Console */}
                <div className="space-y-4 rounded-2xl border border-border-subtle bg-surface-elevated p-5 sm:p-6">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex items-center gap-2">
                      <Activity className="h-4 w-4 text-accent" aria-hidden="true" />
                      <h2 className="text-base font-semibold text-ink-primary">Rollout Activity</h2>
                      {logs.length > 0 ? (
                        <span className="rounded-full bg-surface-sidebar px-2 py-0.5 font-mono text-[11px] text-ink-secondary tabular-nums">
                          {logs.length} lines
                        </span>
                      ) : null}
                    </div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => setAutoScroll((v) => !v)}
                        className={`min-h-9 rounded-lg border px-2.5 text-xs font-medium ${
                          autoScroll
                            ? 'border-accent/30 bg-accent-soft text-accent'
                            : 'border-border-strong bg-surface-elevated text-ink-secondary hover:bg-surface-subtle'
                        }`}
                      >
                        {autoScroll ? 'Auto-scroll: On' : 'Auto-scroll: Paused'}
                      </button>
                      <button
                        type="button"
                        disabled={logs.length === 0}
                        onClick={async () => {
                          try {
                            await navigator.clipboard.writeText(logs.join('\n'))
                            setLogsCopied(true)
                            window.setTimeout(() => setLogsCopied(false), 1800)
                          } catch {
                            // Ignore clipboard restriction
                          }
                        }}
                        className="min-h-9 inline-flex items-center gap-1.5 rounded-lg border border-border-strong bg-surface-elevated px-2.5 text-xs font-medium text-ink-primary hover:bg-surface-subtle disabled:opacity-40"
                      >
                        {logsCopied ? (
                          <Check className="h-3.5 w-3.5 text-status-ready" aria-hidden="true" />
                        ) : (
                          <Copy className="h-3.5 w-3.5" aria-hidden="true" />
                        )}
                        <span>{logsCopied ? 'Copied' : 'Copy'}</span>
                      </button>
                      <button
                        type="button"
                        disabled={logs.length === 0 || deploying}
                        onClick={() => setLogs([])}
                        className="min-h-9 rounded-lg border border-border-strong bg-surface-elevated px-2.5 text-xs font-medium text-ink-secondary hover:bg-surface-subtle hover:text-ink-primary disabled:opacity-40"
                      >
                        Clear
                      </button>
                    </div>
                  </div>

                  {/* Live Access Banner once server is running */}
                  {!deploying &&
                  !logs.some((l) => l.startsWith('ERROR:')) &&
                  (logs.some((l) => l.includes('[done]')) ||
                    (bootstrap.initialized && bootstrap.active_slot !== 'none')) ? (
                    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-status-ready/30 bg-status-ready-soft px-4 py-3">
                      <div className="flex items-center gap-2 text-sm text-ink-primary">
                        <Check className="h-4 w-4 shrink-0 text-status-ready" aria-hidden="true" />
                        <span>
                          Rem is live and accepting requests at{' '}
                          <code className="font-mono text-xs font-medium">{liveUrl}</code>
                        </span>
                      </div>
                      <a
                        href={liveUrl}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="min-h-9 inline-flex items-center gap-1.5 rounded-lg bg-accent px-3.5 text-xs font-medium text-accent-ink hover:bg-accent-hover"
                      >
                        <span>Open Rem</span>
                        <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
                      </a>
                    </div>
                  ) : null}

                  {/* Live Stage Progress Stepper */}
                  <div className="grid grid-cols-3 gap-1.5 sm:grid-cols-7">
                    {ROLLOUT_STAGES.map((stage) => {
                      const hasError = logs.some((l) => l.startsWith('ERROR:') || l.includes('failed'))
                      const seenIdx = logs.findIndex((l) => l.includes(stage.tag))
                      const isDone =
                        seenIdx !== -1 &&
                        (stage.id === 'done' ||
                          ROLLOUT_STAGES.slice(
                            ROLLOUT_STAGES.findIndex((s) => s.id === stage.id) + 1,
                          ).some((next) => logs.some((l) => l.includes(next.tag))))
                      const isActive = seenIdx !== -1 && !isDone
                      return (
                        <div
                          key={stage.id}
                          className={`rounded-lg border px-2.5 py-2 text-center text-xs font-medium ${
                            isDone
                              ? 'border-status-ready/30 bg-status-ready-soft text-status-ready'
                              : isActive && hasError
                                ? 'border-status-error/30 bg-status-error-soft text-status-error'
                                : isActive
                                  ? 'border-accent/30 bg-accent-soft text-accent'
                                  : 'border-border-subtle bg-surface-sidebar text-ink-muted'
                          }`}
                        >
                          {stage.label}
                        </div>
                      )
                    })}
                  </div>

                  {/* Filter & Search Bar */}
                  <div className="flex flex-wrap items-center gap-2">
                    <div className="inline-flex rounded-lg bg-surface-sidebar p-1">
                      {(['all', 'steps', 'errors'] as const).map((f) => (
                        <button
                          key={f}
                          type="button"
                          onClick={() => setLogFilter(f)}
                          className={`min-h-8 rounded-md px-2.5 text-xs font-medium capitalize ${
                            logFilter === f
                              ? 'bg-surface-elevated text-accent shadow-[var(--shadow-elevated)]'
                              : 'text-ink-secondary hover:text-ink-primary'
                          }`}
                        >
                          {f}
                        </button>
                      ))}
                    </div>
                    <div className="relative min-w-[180px] flex-1">
                      <Search
                        className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-muted"
                        aria-hidden="true"
                      />
                      <input
                        type="text"
                        value={logSearch}
                        onChange={(e) => setLogSearch(e.target.value)}
                        placeholder="Filter rollout logs..."
                        className="min-h-9 w-full rounded-lg border border-border-strong bg-surface-canvas pl-8 pr-3 font-mono text-xs text-ink-primary"
                      />
                    </div>
                  </div>

                  {/* Interactive Log Viewer */}
                  <div
                    ref={logContainerRef}
                    onScroll={() => {
                      const el = logContainerRef.current
                      if (!el) return
                      const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight <= 24
                      if (!atBottom && autoScroll) {
                        setAutoScroll(false)
                      }
                    }}
                    className="max-h-72 overflow-y-auto overscroll-contain rounded-xl border border-border-subtle bg-surface-sidebar p-3 font-mono text-xs leading-relaxed"
                  >
                    {logs.length === 0 ? (
                      <p className="text-ink-secondary">
                        Ready. Click <strong>Deploy</strong> to run migrations, seed your initial
                        accounts, and start Rem.
                      </p>
                    ) : (
                      <div className="space-y-0.5">
                        {logs
                          .map((line, idx) => ({ line, idx }))
                          .filter(({ line }) => {
                            if (logFilter === 'errors') {
                              return /error|failed|unhealthy|denied/i.test(line)
                            }
                            if (logFilter === 'steps') {
                              return /^\[(deploy|infra|pull|build|migrate|seed|rollout|ready|caddy|drain|done|snapshot|rollback|ollama)\]/i.test(
                                line,
                              )
                            }
                            return true
                          })
                          .filter(({ line }) =>
                            logSearch.trim()
                              ? line.toLowerCase().includes(logSearch.trim().toLowerCase())
                              : true,
                          )
                          .map(({ line, idx }) => {
                            const isErr = /ERROR:|error|unhealthy|failed/i.test(line)
                            const isOk = /^\[done\]|Healthy|Pulled|Created|Started/i.test(line)
                            const isStage = /^\[[a-z]+\]/i.test(line)
                            return (
                              <div
                                key={idx}
                                className={`flex gap-3 rounded px-1.5 py-0.5 ${
                                  isErr
                                    ? 'bg-status-error-soft text-status-error'
                                    : isOk
                                      ? 'text-status-ready'
                                      : isStage
                                        ? 'font-medium text-accent'
                                        : 'text-ink-primary'
                                }`}
                              >
                                <span className="w-7 shrink-0 select-none text-right text-ink-muted tabular-nums">
                                  {idx + 1}
                                </span>
                                <span className="min-w-0 break-all whitespace-pre-wrap">{line}</span>
                              </div>
                            )
                          })}
                      </div>
                    )}
                  </div>
                </div>

                {/* Rollback Snapshots */}
                {bootstrap.snapshots.length > 0 ? (
                  <div className="rounded-2xl border border-border-subtle bg-surface-elevated p-5 sm:p-6">
                    <div className="flex items-center gap-2">
                      <Shield className="h-4 w-4 text-accent" aria-hidden="true" />
                      <h2 className="text-base font-semibold text-ink-primary">
                        Saved Configuration Snapshots
                      </h2>
                    </div>
                    <ul className="mt-3 divide-y divide-border-subtle">
                      {bootstrap.snapshots.map((snap) => (
                        <li
                          key={snap.id}
                          className="flex flex-wrap items-center justify-between gap-3 py-3"
                        >
                          <div>
                            <p className="font-mono text-xs font-medium text-ink-primary">
                              {snap.id}
                            </p>
                            <p className="text-xs text-ink-secondary tabular-nums">
                              v{snap.release_version} · Slot {snap.active_slot} · {snap.created_at}
                            </p>
                          </div>
                          <button
                            type="button"
                            onClick={() => void handleRollback(snap.id)}
                            disabled={deploying}
                            className="min-h-11 inline-flex items-center gap-1.5 rounded-lg border border-border-strong px-3 text-xs font-medium text-ink-primary hover:bg-surface-subtle"
                          >
                            <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
                            <span>Rollback</span>
                          </button>
                        </li>
                      ))}
                    </ul>
                  </div>
                ) : null}
              </section>
            ) : null}
          </div>
        </main>
      </div>

      {/* Explicit Ask-Before-Download Modal (O6 Hard Rule) */}
      <ConfirmDialog
        open={modelDownloadModalOpen}
        title="Download Missing Local Models?"
        description="The following local Ollama models are not installed on this host yet. Confirm if you would like to download them now, or cancel to pick an installed model or switch to a cloud provider."
        confirmLabel={pullingModels ? 'Downloading...' : 'Download Models Now'}
        cancelLabel="Not Now"
        busy={pullingModels}
        onConfirm={() => void handleConfirmModelDownload()}
        onCancel={() => setModelDownloadModalOpen(false)}
      >
        {modelStatus ? (
          <ul className="divide-y divide-border-subtle rounded-xl border border-border-subtle bg-surface-sidebar px-3.5">
            {modelStatus.missing_models.map((m) => (
              <li key={m.name} className="flex items-center justify-between gap-3 py-2.5 text-sm">
                <div>
                  <p className="font-mono text-xs font-medium text-ink-primary">{m.name}</p>
                  <p className="text-xs text-ink-secondary">
                    {m.role === 'multimodal_llm' ? 'Multimodal Vision LLM' : 'Dense Embedding Model'}
                  </p>
                </div>
                <span className="font-mono text-xs text-ink-secondary tabular-nums">
                  ~{m.estimated_size_gb.toFixed(2)} GB
                </span>
              </li>
            ))}
          </ul>
        ) : null}
      </ConfirmDialog>

      {/* Index-Bound Danger Zone Confirmation Modal (D6 / O12) */}
      <ConfirmDialog
        open={indexBoundModalOpen}
        title="Unlock Index-Bound Vector Settings?"
        description="Changing embedding model, dimensions, sparse model, or Qdrant collection prefix after initial setup will mismatch existing indexed documents until collections are rebuilt."
        confirmLabel="I Understand, Unlock Fields"
        tone="danger"
        onConfirm={() => {
          setIndexBoundUnlocked(true)
          setIndexBoundModalOpen(false)
        }}
        onCancel={() => setIndexBoundModalOpen(false)}
      >
        <div className="flex items-start gap-2.5 rounded-xl bg-status-error-soft p-3.5 text-xs text-ink-primary">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-status-error" aria-hidden="true" />
          <span>
            API key rotation does not require re-indexing. Only unlock if you intend to migrate or
            re-index your vector collections.
          </span>
        </div>
      </ConfirmDialog>
    </div>
  )
}

interface ModeToggleProps {
  mode: BackendMode
  managedLabel?: string
  externalLabel?: string
  disabled?: boolean
  onChange: (mode: BackendMode) => void
}

function ModeToggle({
  mode,
  managedLabel = 'Auto-Managed',
  externalLabel = 'External',
  disabled = false,
  onChange,
}: ModeToggleProps) {
  return (
    <div className={`inline-flex rounded-lg bg-surface-sidebar p-1 ${disabled ? 'opacity-60' : ''}`}>
      {(['managed', 'external'] as const).map((val) => {
        const active = mode === val
        return (
          <button
            key={val}
            type="button"
            disabled={disabled}
            onClick={() => onChange(val)}
            className={`min-h-9 rounded-md px-3 text-xs font-medium transition-colors disabled:cursor-not-allowed ${
              active
                ? 'bg-surface-elevated text-accent shadow-[var(--shadow-elevated)]'
                : 'text-ink-secondary hover:text-ink-primary'
            }`}
          >
            {val === 'managed' ? managedLabel : externalLabel}
          </button>
        )
      })}
    </div>
  )
}
