# Rem — Star Cluster Orchestrator (`devops/`)

`StarGazer-SI/star-cluster` connects `rem-web` (private client repo) and `rem` (public server repo), manages Tier 0 boot configuration & secrets, and runs reboot-safe, zero-downtime Blue-Green redeploys via `remctl` + Caddy.

---

## 1. Non-Negotiable Guardrails

- **Product Name:** Strictly use **Rem** everywhere (UI, CLI, installers, docs, registry keys). Never write "Project Rem", "Project-Rem", or `ProjectRem`.
- **Web UI Design System (`rem-design-system`):** All web surfaces under `web-setup/` (Setup Wizard and public Download Page) MUST strictly follow `.agent/skills/rem-design-system/SKILL.md` (light-only coastal palette `#F4F8FA` / `#0B6BCB`). Never copy third-party visual UI aesthetics (e.g., Microsoft UI); external software references apply only to installer/download *workflows*.
- **No Silent Model Downloads:** Never auto-download missing local Ollama models in CLI, Setup Web UI, or automation. Always detect hardware, display model names & approximate GB sizes, and require explicit user confirmation (or `--confirm-model-pull` in non-interactive mode).
- **Tier 0 / Tier -1 Boundary (ADR D17–D20):** Govern only Tier 0 infrastructure/secrets/endpoints declared in `releases/tier0-manifest.json`. Reject all Tier -1 tuning variables (directing operators to Rem Admin Settings) and hard-lock vector-schema `index_bound` keys after initial deploy unless `--force-reindex-ack` is explicitly passed.
- **Reboot-Safe Blue-Green Swaps (O11, O15):** Default Compose deployments to `DUCKDB_BACKEND=s3_parquet` (avoiding local file locks). On every Blue-Green swap, atomically persist `caddy/active_upstream.conf` and `state.json` to disk and stop/remove the drained inactive slot so host reboots always come up cleanly.
- **Repo Visibility Policy:** `StarGazer-SI/rem-web` stays a **Private** source repository; only its published GHCR package (`ghcr.io/stargazer-si/rem-web`) is made Public under `https://github.com/orgs/StarGazer-SI/packages`.

---

## 2. Task-to-Document Routing Matrix

| Task / Domain | Entrypoint Path | Core Scope |
| --- | --- | --- |
| **Rem UI Layout & Tokens** | `.agent/skills/rem-design-system/SKILL.md` | Light-only coastal `@theme` tokens, mobile-first layout, status badges, anti-slop checklist |
| **Release Ops, CI, GHCR & Vercel** | `.agent/skills/star-cluster-release-ops/SKILL.md` | 3-repo GHCR workflows, Windows `.gitignore` checks, Compose CI validation, `rem-web` Docker build, dual `go:embed` + Vercel builds |
| **Deployment Architecture & ADRs** | `.AGENTS.DEVELOPMENT.PLAN/deployment_orchestration/README.md` | Grounded env audit, ADRs O1–O15, Caddy/Blue-Green state machine, execution milestones |
| **Frontend Architecture & Polish** | `.agent/skills/{feature-sliced-design,react-best-practices,tailwind-design-system,better-ui}/SKILL.md` | FSD structure, React 19 patterns, Tailwind v4 tokens, surface/a11y polish |
