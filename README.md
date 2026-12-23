# Star Cluster (`remctl`) — Project Rem Deployment & Tier 0 Orchestrator

`StarGazer-SI/star-cluster` connects **`rem-web`** (Vite + React SPA) and **`rem`** (FastAPI Agentic RAG server), governs **Tier 0** build/boot infrastructure & secrets, provisions optional local services, and performs reboot-safe, zero-downtime Blue-Green redeploys behind Caddy.

## Architecture Highlights

- **Strict Tier Separation:** Governs **only Tier 0** infrastructure/secrets/endpoints using `rem`'s canonical `tier0-manifest.json` (`core.runtime_config.manifest`). All 80+ tested **Tier -1** constants are strictly excluded and tuned live via Project Rem's **Tier 1** Admin API.
- **Zero Build-Time Env Coupling for `rem-web`:** `rem-web` is compiled once with `VITE_API_BASE_URL=""` and served same-origin behind Caddy, which injects `SECRET_HEADER_NAME`/`SECRET_HEADER_VALUE` server-side for HTTP, SSE, and Yjs WebSockets.
- **Granular Per-Service Provisioning:** Every backend (`postgres`, `redis`, `qdrant`, `minio`, `ollama`) independently toggles between `managed` (auto-provisioned Docker container) and `external` (BYO cloud URL).
- **Ask-Before-Download Local Models:** `remctl` detects host GPU/VRAM/RAM and recommends curated vision-capable LLM + embedding models with sizes — **never silently downloading models without explicit user confirmation**.
- **Reboot-Safe Zero-Downtime Redeploys:** Defaults to `DUCKDB_BACKEND=s3_parquet` so Caddy Blue-Green swaps (`GET /ready` gate + atomic `active_upstream.conf` persistence + `SIGTERM` drain) run with zero dropped requests, backed by OS boot services (`systemd`, Task Scheduler, `launchd`).

## Quick Start

```bash
# Guided browser Setup Wizard (127.0.0.1:3001 with one-time token)
remctl init --web

# Or interactive terminal wizard (works cleanly over SSH)
remctl init

# Run live pre-flight probes & deploy (use --build for local sibling repos)
remctl doctor
remctl deploy
```

## Development

```bash
# 1. Build embedded Setup Web UI (React 19 + Tailwind v4 + rem-design-system)
cd web-setup && npm install && npm run build && cd ..

# 2. Build & test remctl
go test ./...
go build -o bin/remctl ./cmd/remctl
```

See [.AGENTS.DEVELOPMENT.PLAN/deployment_orchestration/README.md](.AGENTS.DEVELOPMENT.PLAN/deployment_orchestration/README.md) for the complete architecture and ADR log (**O1–O15**).
