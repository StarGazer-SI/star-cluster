# Star Cluster (`remctl`) — Rem Deployment & Tier 0 Orchestrator

`StarGazer-SI/star-cluster` connects **`rem-web`** (Vite + React SPA) and **`rem`** (FastAPI Agentic RAG server), governs **Tier 0** build/boot infrastructure & secrets, provisions optional local services, and performs reboot-safe, zero-downtime Blue-Green redeploys behind Caddy.

## Architecture Highlights

- **Strict Tier Separation:** Governs **only Tier 0** infrastructure/secrets/endpoints using `rem`'s canonical `tier0-manifest.json` (`core.runtime_config.manifest`). All 80+ tested **Tier -1** constants are strictly excluded and tuned live via Rem's **Tier 1** Admin API.
- **Zero Build-Time Env Coupling for `rem-web`:** `rem-web` is compiled once with `VITE_API_BASE_URL=""` and served same-origin behind Caddy, which injects `SECRET_HEADER_NAME`/`SECRET_HEADER_VALUE` server-side for HTTP, SSE, and Yjs WebSockets.
- **Localhost, Shared LAN & Public HTTPS Modes:** Automatically adapts Caddy, cookies, CORS, and split-horizon S3 presigned URLs for `localhost`, private LAN IPs/hostnames (e.g. `192.168.1.50`, `10.x.x.x`, `100.64.x.x` Tailscale, `*.local`), or public domains with automatic Let's Encrypt HTTPS.
- **Single-Port Same-Origin Storage Proxy (Local & LAN):** Managed MinIO stays private on `127.0.0.1:9000` while Caddy proxies `/<bucket>/*` on the primary HTTP port (preserving the `Host` header for AWS SigV4), so uploads and attachment previews work across your LAN over port 80 with no CORS setup or extra firewall ports.
- **Granular Per-Service Provisioning:** Every backend (`postgres`, `redis`, `qdrant`, `minio`, `ollama`) independently toggles between `managed` (auto-provisioned Docker container) and `external` (BYO cloud URL).
- **Ask-Before-Download Local Models:** `remctl` detects host GPU/VRAM/RAM and recommends curated vision-capable LLM + embedding models with sizes — **never silently downloading models without explicit user confirmation**.
- **Reboot-Safe Zero-Downtime Redeploys & Fresh Image Pulls:** Online `remctl deploy` pulls updated registry images automatically before running migrations and swapping Blue-Green slots (`GET /ready` gate + atomic `active_upstream.conf` persistence + `SIGTERM` drain), backed by OS boot services (`systemd`, Task Scheduler, `launchd`).

## Quick Start

Download the guided native installer (`.msi`, `.pkg`, `.deb`, `.rpm`) or one-line install script from the [**Rem Download Page**](https://stargazer-rem.vercel.app) *(also mirrored on [GitHub Releases](https://github.com/StarGazer-SI/star-cluster/releases/latest))*, then configure and deploy:

```bash
# Guided browser Setup Wizard (127.0.0.1:3001 with one-time token)
remctl init --web

# Or interactive terminal wizard (works cleanly over SSH)
remctl init

# Run live pre-flight probes & deploy (use --build for local sibling repos)
remctl doctor
remctl deploy
```

## Network & Access Modes

Set **Primary Domain** in the Setup Wizard (`remctl init --web` / `remctl ui`) or `rem.yaml`:

| Mode | Example `domain` | Protocol & Cookies | Managed MinIO Uploads / Previews |
| :--- | :--- | :--- | :--- |
| **Local Only** | `localhost` | HTTP (`:80`), `COOKIE_SECURE=false` | Same-origin via Caddy (`http://localhost/<bucket>/...`) |
| **Shared LAN / VPN** | `192.168.1.50`, `10.0.0.12`, `100.64.x.x`, `rem.local` | HTTP (`:80`), `COOKIE_SECURE=false`, CORS allows both `localhost` and LAN address | Same-origin via Caddy (`http://192.168.1.50/<bucket>/...`) — no port `9000` exposure needed |
| **Public HTTPS** | `rem.example.com` | Automatic Let's Encrypt HTTPS (`:443`), `COOKIE_SECURE=true`, HSTS | Split-horizon TLS subdomain (`https://s3.rem.example.com`) |

### Sharing Rem Across Your Local Network (LAN)
1. Assign your host computer a **static LAN IP** (or router DHCP reservation) — or use a `.local` mDNS hostname — e.g. `192.168.1.50`.
2. In the Setup Wizard (`remctl init --web` or `remctl ui`), set **Primary Domain** to `192.168.1.50` (and keep **HTTP Port** as `80`, or your preferred port), then run **Deploy** (`remctl deploy`).
3. Allow inbound TCP traffic on your configured **HTTP Port** (default `80`) in the server's OS firewall for your **Private/LAN** network profile:
   - **Windows PowerShell (Admin):**
     ```powershell
     # Ensure your LAN Wi-Fi/Ethernet adapter uses the Private network profile
     Set-NetConnectionProfile -InterfaceAlias "Wi-Fi" -NetworkCategory Private
     New-NetFirewallRule -DisplayName "Rem HTTP (LAN)" -Direction Inbound -Protocol TCP -LocalPort 80 -Profile Private -Action Allow
     ```
   - **Linux (`ufw`):**
     ```bash
     sudo ufw allow from 192.168.0.0/16 to any port 80 proto tcp
     ```
4. Any other computer on the same network can now open `http://192.168.1.50` to log in, chat, upload documents, and preview attachments.

## Upgrading Without Data Loss

Running `remctl deploy` (in online mode without `--build`) automatically pulls updated `rem`, `rem-web`, and `caddy` images, runs non-destructive Alembic migrations, swaps slots with zero data loss, and automatically drops superseded old `rem` / `rem-web` images after `/ready` passes:
- All database, vector, file, and cache data live in persistent Docker volumes (`rem_postgres_data`, `rem_qdrant_data`, `rem_minio_data`, `rem_redis_data`, `rem_duckdb_data`).
- Downloaded local models survive every redeploy: Ollama VLM/Embedder weights persist in `rem_ollama_data`, and runtime ML caches (Docling PDF/OCR, `local_cross_encoder` reranker, Hugging Face semantic models, FastEmbed BM25, and Tiktoken) persist in `rem_model_cache` (`/app/.cache`).
- All client connections, API keys, and Tier 0 settings live on the host (`%LOCALAPPDATA%\rem\` on Windows, `/opt/rem` or `~/.rem` on Linux/macOS) and are reused automatically.
- Data volumes are only deleted if you explicitly run `remctl down --volumes`.

## Development

```bash
# 1. Build embedded Setup Web UI (React 19 + Tailwind v4 + rem-design-system)
cd web-setup && npm install && npm run build && cd ..

# 2. Build & test remctl
go test ./...
go build -o bin/remctl ./cmd/remctl
```
