import { useEffect, useMemo, useState } from 'react'
import { Check, Copy, Download, ExternalLink, Laptop, Server, ShieldCheck, Terminal } from 'lucide-react'

type TargetOS = 'windows' | 'macos' | 'linux'

interface ReleaseAsset {
  name: string
  browser_download_url: string
}

interface ReleaseInfo {
  tag: string
  version: string
  htmlUrl: string
  assets: ReleaseAsset[]
  loadedFromGitHub: boolean
}


const GITHUB_REPO = 'StarGazer-SI/star-cluster'
const FALLBACK_VERSION = '0.1.0'
const FALLBACK_RELEASE: ReleaseInfo = {
  tag: `v${FALLBACK_VERSION}`,
  version: FALLBACK_VERSION,
  htmlUrl: `https://github.com/${GITHUB_REPO}/releases`,
  assets: [],
  loadedFromGitHub: false,
}

function detectVisitorOS(): TargetOS {
  if (typeof navigator === 'undefined') return 'linux'
  const ua = navigator.userAgent.toLowerCase()
  if (ua.includes('win')) return 'windows'
  if (ua.includes('mac')) return 'macos'
  return 'linux'
}

function findAssetUrl(release: ReleaseInfo, matchers: RegExp[], fallbackFilename: string): string {
  for (const matcher of matchers) {
    const found = release.assets.find((a) => matcher.test(a.name))
    if (found) return found.browser_download_url
  }
  return `https://github.com/${GITHUB_REPO}/releases/download/${release.tag}/${fallbackFilename}`
}

interface DownloadPageProps {
  onOpenSetup?: () => void
}

export function DownloadPage({ onOpenSetup }: DownloadPageProps) {
  const detected = useMemo(() => detectVisitorOS(), [])
  const [selectedOS, setSelectedOS] = useState<TargetOS>(detected)
  const [release, setRelease] = useState<ReleaseInfo>(FALLBACK_RELEASE)
  const [copiedKey, setCopiedKey] = useState<string | null>(null)

  const siteOrigin = useMemo(() => {
    if (typeof window !== 'undefined' && window.location.origin.startsWith('http')) {
      return window.location.origin
    }
    return `https://raw.githubusercontent.com/${GITHUB_REPO}/main/packaging/scripts`
  }, [])

  useEffect(() => {
    let active = true
    fetch(`https://api.github.com/repos/${GITHUB_REPO}/releases/latest`)
      .then((res) => (res.ok ? res.json() : null))
      .then((data: { tag_name?: string; html_url?: string; assets?: ReleaseAsset[] } | null) => {
        if (!active || !data?.tag_name) return
        const tag = data.tag_name
        const version = tag.replace(/^v/, '')
        setRelease({
          tag,
          version,
          htmlUrl: data.html_url || FALLBACK_RELEASE.htmlUrl,
          assets: Array.isArray(data.assets) ? data.assets : [],
          loadedFromGitHub: true,
        })
      })
      .catch(() => {
        // Keep fallback metadata if repo has no published release yet or API is rate-limited
      })
    return () => {
      active = false
    }
  }, [])

  const options = useMemo(() => {
    const v = release.version
    return {
      windows: {
        os: 'windows' as TargetOS,
        label: 'Windows',
        subtitle: 'Windows 10 / 11 (x64) · Native MSI Installer',
        primaryLabel: 'Download Installer (.msi)',
        downloadUrl: findAssetUrl(
          release,
          [/\.msi$/i, /remctl_windows_amd64\.zip$/i],
          `Rem-Setup-${v}-x64.msi`,
        ),
        cliCommand: `irm ${siteOrigin}/install.ps1 | iex`,
        altPackageLabel: 'Direct Portable Archive (.zip)',
        altPackageCommand: `curl -LO ${findAssetUrl(release, [/remctl_windows_amd64\.zip$/i], 'remctl_windows_amd64.zip')}`,
        sha256Hint: 'Unsigned OSS preview: if Windows SmartScreen appears, click "More info" → "Run anyway" (or use the PowerShell installer below).',
      },
      macos: {
        os: 'macos' as TargetOS,
        label: 'macOS',
        subtitle: 'Apple Silicon (ARM64) & Intel · Native Installer Package',
        primaryLabel: release.assets.some((a) => /\.pkg$/i.test(a.name)) || !release.loadedFromGitHub
          ? 'Download Installer (.pkg)'
          : 'Download Archive (.tar.gz)',
        downloadUrl: findAssetUrl(
          release,
          [/\.pkg$/i, /remctl_darwin_arm64\.tar\.gz$/i],
          `Rem-Setup-${v}-arm64.pkg`,
        ),
        cliCommand: `curl -fsSL ${siteOrigin}/install.sh | sh`,
        altPackageLabel: 'Direct Archive (Apple Silicon)',
        altPackageCommand: `curl -LO ${findAssetUrl(release, [/remctl_darwin_arm64\.tar\.gz$/i], 'remctl_darwin_arm64.tar.gz')}`,
        sha256Hint: 'Verified against GitHub Release checksums.txt',
      },
      linux: {
        os: 'linux' as TargetOS,
        label: 'Linux & VPS',
        subtitle: 'Ubuntu, Debian, Fedora, RHEL & Headless Servers',
        primaryLabel: 'Download Package (.deb)',
        downloadUrl: findAssetUrl(
          release,
          [/linux_amd64\.deb$/i, /\.deb$/i, /remctl_linux_amd64\.tar\.gz$/i],
          `remctl_${v}_linux_amd64.deb`,
        ),
        cliCommand: `curl -fsSL ${siteOrigin}/install.sh | sh`,
        altPackageLabel: 'RPM Package (.rpm)',
        altPackageCommand: `curl -LO ${findAssetUrl(release, [/linux_amd64\.rpm$/i, /\.rpm$/i], `remctl_${v}_linux_amd64.rpm`)}`,
        sha256Hint: 'Includes systemd rem-cluster.service reboot recovery',
      },
    }
  }, [release, siteOrigin])

  const active = options[selectedOS]

  const copyCommand = async (key: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(key)
      window.setTimeout(() => setCopiedKey(null), 1800)
    } catch {
      // Clipboard may be unavailable in restricted contexts
    }
  }

  return (
    <div className="min-h-dvh bg-surface-canvas text-ink-primary">
      <div className="mx-auto max-w-4xl px-4 py-8 sm:px-6 sm:py-12">
        <header className="flex flex-wrap items-center justify-between gap-4 border-b border-border-subtle pb-6">
          <div className="flex items-start gap-4">
            <img
              src="/favicon.png"
              alt="Rem"
              className="mt-0.5 h-12 w-12 shrink-0 rounded-2xl border border-border-subtle bg-surface-elevated object-cover"
            />
            <div>
              <p className="font-mono text-xs font-medium tracking-wide text-accent uppercase">
                Rem (StarGazer-SI) · Release {release.tag}
              </p>
              <h1 className="mt-1 font-serif text-3xl font-medium tracking-tight text-ink-primary">
                Install Rem Agentic Workspace
              </h1>
              <p className="mt-2 max-w-2xl text-sm leading-relaxed text-ink-secondary">
                Download the guided installer for your system. It checks Docker readiness, installs the
                local orchestrator, configures reboot recovery, and opens your private browser setup
                wizard.
              </p>
            </div>
          </div>
          {onOpenSetup ? (
            <button
              type="button"
              onClick={onOpenSetup}
              className="min-h-11 rounded-lg border border-border-strong bg-surface-elevated px-4 text-sm font-medium text-ink-primary hover:bg-surface-subtle active:bg-surface-hover"
            >
              Open Local Setup Control
            </button>
          ) : (
            <a
              href={release.htmlUrl}
              target="_blank"
              rel="noreferrer"
              className="min-h-11 inline-flex items-center gap-1.5 rounded-lg border border-border-strong bg-surface-elevated px-4 text-sm font-medium text-ink-primary hover:bg-surface-subtle"
            >
              <span>All Releases</span>
              <ExternalLink className="h-3.5 w-3.5 text-ink-muted" aria-hidden="true" />
            </a>
          )}
        </header>

        {/* OS Switcher */}
        <section aria-label="Select operating system" className="mt-6">
          <div className="inline-flex flex-wrap gap-1.5 rounded-xl bg-surface-sidebar p-1.5">
            {(Object.keys(options) as TargetOS[]).map((osKey) => {
              const opt = options[osKey]
              const isSelected = selectedOS === osKey
              return (
                <button
                  key={osKey}
                  type="button"
                  onClick={() => setSelectedOS(osKey)}
                  className={`min-h-11 inline-flex items-center gap-2 rounded-lg px-4 text-sm font-medium transition-colors ${
                    isSelected
                      ? 'bg-surface-elevated text-accent shadow-[var(--shadow-elevated)]'
                      : 'text-ink-secondary hover:bg-surface-subtle hover:text-ink-primary'
                  }`}
                >
                  {osKey === 'linux' ? (
                    <Server className="h-4 w-4" aria-hidden="true" />
                  ) : (
                    <Laptop className="h-4 w-4" aria-hidden="true" />
                  )}
                  <span>{opt.label}</span>
                  {osKey === detected ? (
                    <span className="rounded-full bg-accent-soft px-2 py-0.5 text-[11px] font-medium text-accent">
                      Detected
                    </span>
                  ) : null}
                </button>
              )
            })}
          </div>
        </section>

        {/* Primary Download Panel */}
        <section className="mt-5 rounded-2xl border border-border-subtle bg-surface-elevated p-5 shadow-[var(--shadow-elevated)] sm:p-7">
          <div className="flex flex-col gap-5 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <h2 className="font-serif text-xl font-medium text-ink-primary">{active.label}</h2>
              <p className="mt-1 text-sm text-ink-secondary">{active.subtitle}</p>
              <p className="mt-2 inline-flex items-center gap-1.5 text-xs text-ink-muted">
                <ShieldCheck className="h-4 w-4 text-status-ready" aria-hidden="true" />
                <span>{active.sha256Hint}</span>
              </p>
            </div>
            <a
              href={active.downloadUrl}
              className="min-h-11 inline-flex items-center justify-center gap-2 rounded-xl bg-accent px-5 py-3 text-sm font-medium text-accent-ink hover:bg-accent-hover active:opacity-90"
            >
              <Download className="h-4 w-4" aria-hidden="true" />
              <span>{active.primaryLabel}</span>
            </a>
          </div>

          <div className="mt-6 grid gap-4 border-t border-border-subtle pt-5 sm:grid-cols-2">
            <div>
              <p className="flex items-center gap-1.5 text-xs font-medium text-ink-secondary">
                <Terminal className="h-3.5 w-3.5 text-ink-muted" aria-hidden="true" />
                <span>Terminal / SSH One-Line Install</span>
              </p>
              <div className="mt-2 flex items-center gap-2 rounded-lg border border-border-subtle bg-surface-sidebar px-3 py-2">
                <code className="min-w-0 flex-1 overflow-x-auto font-mono text-xs text-ink-primary">
                  {active.cliCommand}
                </code>
                <button
                  type="button"
                  onClick={() => copyCommand('cli', active.cliCommand)}
                  aria-label="Copy terminal install command"
                  className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-ink-secondary hover:bg-surface-hover hover:text-ink-primary"
                >
                  {copiedKey === 'cli' ? (
                    <Check className="h-4 w-4 text-status-ready" />
                  ) : (
                    <Copy className="h-4 w-4" />
                  )}
                </button>
              </div>
            </div>

            <div>
              <p className="text-xs font-medium text-ink-secondary">{active.altPackageLabel}</p>
              <div className="mt-2 flex items-center gap-2 rounded-lg border border-border-subtle bg-surface-sidebar px-3 py-2">
                <code className="min-w-0 flex-1 overflow-x-auto font-mono text-xs text-ink-primary">
                  {active.altPackageCommand}
                </code>
                <button
                  type="button"
                  onClick={() => copyCommand('alt', active.altPackageCommand)}
                  aria-label="Copy package download command"
                  className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-ink-secondary hover:bg-surface-hover hover:text-ink-primary"
                >
                  {copiedKey === 'alt' ? (
                    <Check className="h-4 w-4 text-status-ready" />
                  ) : (
                    <Copy className="h-4 w-4" />
                  )}
                </button>
              </div>
            </div>
          </div>
        </section>

        {/* Guided 3-Step Process */}
        <section className="mt-8 grid gap-6 border-t border-border-subtle pt-7 sm:grid-cols-3">
          {[
            {
              step: '01',
              title: 'Run the Installer',
              body: 'Checks Docker Engine or Docker Desktop availability, installs remctl, and sets up clean auto-recovery after server reboots.',
            },
            {
              step: '02',
              title: 'Configure Infrastructure & Models',
              body: 'Opens a private localhost setup wizard. Leave any service on Auto-Managed to provision it locally, or supply cloud URLs. Missing local models always ask before downloading.',
            },
            {
              step: '03',
              title: 'Verify & Launch',
              body: 'Tests every connection (database, vector store, storage, and vision model), creates your SuperAdmin account, and starts Rem behind automatic HTTPS.',
            },
          ].map((item) => (
            <div key={item.step}>
              <p className="font-mono text-xs font-medium text-accent tabular-nums">
                STEP {item.step}
              </p>
              <h3 className="mt-1 text-sm font-semibold text-ink-primary">{item.title}</h3>
              <p className="mt-1.5 text-sm leading-relaxed text-ink-secondary">{item.body}</p>
            </div>
          ))}
        </section>
      </div>
    </div>
  )
}
