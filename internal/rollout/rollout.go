package rollout

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/StarGazer-SI/star-cluster/internal/caddy"
	"github.com/StarGazer-SI/star-cluster/internal/config"
	"github.com/StarGazer-SI/star-cluster/internal/docker"
	"github.com/StarGazer-SI/star-cluster/internal/manifest"
	"github.com/StarGazer-SI/star-cluster/internal/probes"
)

type Strategy string

const (
	StrategyBlueGreen     Strategy = "blue_green"
	StrategyDrainAndSwap  Strategy = "drain_and_swap"
)

// SelectStrategy chooses zero-downtime Blue-Green whenever DuckDB has no local file lock
// (s3_parquet, motherduck, or disabled), and automatically falls back to fast drain-and-swap
// when DUCKDB_BACKEND=local (O11).
func SelectStrategy(intent config.ClusterIntent) Strategy {
	if intent.Services.DuckDB.Backend == config.DuckDBLocal {
		return StrategyDrainAndSwap
	}
	return StrategyBlueGreen
}

func NextSlot(current string) string {
	if current == "blue" {
		return "green"
	}
	return "blue"
}

// ShouldPullImages returns true when deploy should pull remote registry images
// before running migrations and booting the candidate slot.
func ShouldPullImages(buildLocal bool, offlineMode bool) bool {
	return !buildLocal && !offlineMode
}

// SupersededImageIDs returns deduplicated image IDs from prevIDs that are no longer
// referenced by currentIDs, safe to delete after a successful rollout swap.
func SupersededImageIDs(prevIDs, currentIDs []string) []string {
	active := make(map[string]struct{}, len(currentIDs))
	for _, id := range currentIDs {
		if id != "" {
			active[id] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(prevIDs))
	var stale []string
	for _, id := range prevIDs {
		if id == "" {
			continue
		}
		if _, stillUsed := active[id]; stillUsed {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		stale = append(stale, id)
	}
	return stale
}

type Options struct {
	RemHome         string
	Intent          config.ClusterIntent
	Lockfile        config.Lockfile
	Manifest        *manifest.Manifest
	BuildLocal      bool
	ForceReindexAck bool
	OnLog           func(line string)
}

func Execute(ctx context.Context, opts Options) error {
	logf := func(format string, args ...any) {
		if opts.OnLog != nil {
			opts.OnLog(fmt.Sprintf(format, args...))
		}
	}

	if err := config.EnsureHomeLayout(opts.RemHome); err != nil {
		return err
	}
	if err := docker.MaterializeComposeFiles(opts.RemHome); err != nil {
		return err
	}

	state := config.LoadState(opts.RemHome)
	secrets, err := config.LoadOrCreateSecrets(opts.RemHome)
	if err != nil {
		return fmt.Errorf("load/create secrets: %w", err)
	}

	envMap := config.RenderEnvMap(opts.Intent, secrets, opts.Lockfile, opts.RemHome)
	if errs := opts.Manifest.ValidateEnvMap(envMap, true); len(errs) > 0 {
		return fmt.Errorf("Tier 0 validation failed: %v", errs)
	}
	opts.Intent.Memory = config.NormalizeMemoryConfig(opts.Intent.Memory)
	if err := config.ValidateMemoryConfig(opts.Intent.Memory); err != nil {
		return fmt.Errorf("Memory configuration validation failed: %w", err)
	}

	// Enforce index_bound lock after initial deploy (D6 / O12)
	newFP := manifest.IndexBoundFingerprint(envMap)
	if state.Initialized && state.IndexBoundFingerprint != "" && state.IndexBoundFingerprint != newFP && !opts.ForceReindexAck {
		return fmt.Errorf("%w: re-run with --force-reindex-ack if you intend to re-index Qdrant collections", manifest.ErrIndexBoundLocked)
	}

	// Save rolling Tier 0 snapshot before touching running containers
	if state.Initialized {
		snapID, err := config.CreateSnapshot(opts.RemHome, state)
		if err == nil {
			logf("[snapshot] Saved pre-deploy Tier 0 snapshot %s", snapID)
		}
	}

	if err := config.WriteSecretFile(filepath.Join(opts.RemHome, ".env"), config.FormatDotEnv(envMap)); err != nil {
		return fmt.Errorf("write .env: %w", err)
	}
	if err := config.WriteSystemConfigSeed(opts.RemHome, opts.Intent); err != nil {
		return fmt.Errorf("write system-config.seed.json: %w", err)
	}

	infraProfiles := docker.ComputeInfraProfiles(opts.Intent)
	infraServices := docker.ComputeInfraServices(opts.Intent)
	runner := &docker.Runner{
		RemHome:    opts.RemHome,
		BuildLocal: opts.BuildLocal,
		OnLog:      opts.OnLog,
	}

	// Ensure Caddyfile + active_upstream.conf exist on disk before any container starts
	initialSlot := state.ActiveSlot
	if initialSlot == "" {
		initialSlot = "blue"
	}
	if !state.Initialized {
		if err := caddy.PersistSlot(opts.RemHome, opts.Intent, secrets, initialSlot); err != nil {
			return fmt.Errorf("render initial Caddyfile: %w", err)
		}
	}

	// 1. Start ONLY managed infrastructure services first (never prematurely starting caddy/web)
	if len(infraServices) > 0 {
		logf("[infra] Starting managed infrastructure services: %v", infraServices)
		upArgs := append([]string{"up", "-d", "--wait"}, infraServices...)
		if err := runner.RunCompose(ctx, infraProfiles, nil, upArgs...); err != nil {
			return fmt.Errorf("start managed infra: %w", err)
		}
	}

	// Record currently cached app image IDs before build/pull so we can drop superseded versions after /ready passes
	serverImageRef := envMap["REM_SERVER_IMAGE"]
	webImageRef := envMap["REM_WEB_IMAGE"]
	if opts.BuildLocal {
		serverImageRef = "rem-server:local"
		webImageRef = "rem-web:local"
	}
	prevImageIDs := []string{
		docker.InspectImageID(ctx, serverImageRef),
		docker.InspectImageID(ctx, webImageRef),
	}
	if state.ReleaseVersion != "" && state.ReleaseVersion != opts.Lockfile.ReleaseVersion && !opts.BuildLocal {
		prevImageIDs = append(prevImageIDs,
			docker.InspectImageID(ctx, "ghcr.io/stargazer-si/rem:"+state.ReleaseVersion),
			docker.InspectImageID(ctx, "ghcr.io/stargazer-si/rem:"+state.ReleaseVersion+"-offline"),
			docker.InspectImageID(ctx, "ghcr.io/stargazer-si/rem-web:"+state.ReleaseVersion),
		)
	}

	// 2. Build local images when --build is enabled, or pull fresh registry images in online mode
	if opts.BuildLocal {
		logf("[build] Building local rem and rem-web images...")
		if err := runner.RunCompose(ctx, append(append([]string{}, infraProfiles...), "slot-blue"), nil, "build", "web", "api-blue"); err != nil {
			return fmt.Errorf("local build failed: %w", err)
		}
	} else if ShouldPullImages(opts.BuildLocal, opts.Intent.OfflineMode) {
		logf("[pull] Pulling latest configured images (web, caddy, api)...")
		if err := runner.RunCompose(ctx, append(append([]string{}, infraProfiles...), "slot-blue"), nil, "pull", "web", "caddy", "api-blue"); err != nil {
			return fmt.Errorf("pull remote images failed: %w", err)
		}
	}

	// 3. Run one-shot Alembic migrations BEFORE launching candidate API slot
	logf("[migrate] Running Alembic database migrations (alembic upgrade head)...")
	if err := runner.RunMigrate(ctx, infraProfiles); err != nil {
		return fmt.Errorf("database migration failed (live traffic untouched): %w", err)
	}

	// 4. First-boot Admin & Team Account seeding (ephemeral env injection, passwords scrubbed after success)
	if !state.Initialized && opts.Intent.SuperAdmin.Password != "" {
		logf("[seed] Seeding initial SuperAdmin account (%s)...", opts.Intent.SuperAdmin.Username)
		if err := runner.RunSystemSeed(ctx, infraProfiles, opts.Intent.SuperAdmin); err != nil {
			return fmt.Errorf("superadmin seed failed: %w", err)
		}
		if len(opts.Intent.AdditionalAccounts) > 0 {
			logf("[seed] Seeding %d additional initial account(s)...", len(opts.Intent.AdditionalAccounts))
			if rawAcc, err := json.Marshal(opts.Intent.AdditionalAccounts); err == nil {
				if err := runner.RunExtraAccountsSeed(ctx, infraProfiles, string(rawAcc)); err != nil {
					return fmt.Errorf("additional accounts seed failed: %w", err)
				}
			}
		}
		// Scrub plaintext bootstrap passwords from rem.yaml once seeded
		opts.Intent.SuperAdmin.Password = ""
		for i := range opts.Intent.AdditionalAccounts {
			opts.Intent.AdditionalAccounts[i].Password = ""
		}
		_ = config.SaveIntent(opts.RemHome, opts.Intent)
	}

	// 5. Execute Adaptive Rollout (Blue-Green vs local DuckDB drain-and-swap)
	strategy := SelectStrategy(opts.Intent)
	currentSlot := state.ActiveSlot
	targetSlot := NextSlot(currentSlot)
	if !state.Initialized || currentSlot == "" {
		targetSlot = "blue"
	}

	logf("[rollout] Strategy=%s | current_slot=%q -> target_slot=%q", strategy, currentSlot, targetSlot)

	if strategy == StrategyDrainAndSwap && currentSlot != "" {
		logf("[rollout] Local DuckDB lock active: gracefully stopping api-%s before starting api-%s...", currentSlot, targetSlot)
		_ = runner.RunCompose(ctx, append(infraProfiles, "slot-"+currentSlot), nil, "stop", "api-"+currentSlot)
		_ = runner.RunCompose(ctx, append(infraProfiles, "slot-"+currentSlot), nil, "rm", "-f", "api-"+currentSlot)
	}

	// Ensure Caddyfile exists before starting caddy/web
	if !state.Initialized {
		if err := caddy.PersistSlot(opts.RemHome, opts.Intent, secrets, targetSlot); err != nil {
			return fmt.Errorf("render initial Caddyfile: %w", err)
		}
	}

	// Start web + caddy + candidate api slot
	targetProfiles := append(append([]string{}, infraProfiles...), "slot-"+targetSlot)
	logf("[rollout] Booting web, caddy, and candidate api-%s...", targetSlot)
	if err := runner.RunCompose(ctx, targetProfiles, nil, "up", "-d", "web", "caddy", "api-"+targetSlot); err != nil {
		return fmt.Errorf("boot candidate slot api-%s: %w", targetSlot, err)
	}

	// Gate on GET /ready via docker exec inside candidate container
	readyCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	logf("[ready] Waiting for candidate api-%s GET /ready == 200...", targetSlot)
	if err := waitContainerReady(readyCtx, runner, targetProfiles, "api-"+targetSlot); err != nil {
		logf("[rollback] Candidate api-%s failed readiness check; collecting last logs before cleanup...", targetSlot)
		_ = runner.RunCompose(ctx, targetProfiles, nil, "logs", "--tail", "40", "api-"+targetSlot)
		_ = runner.RunCompose(ctx, targetProfiles, nil, "stop", "api-"+targetSlot)
		_ = runner.RunCompose(ctx, targetProfiles, nil, "rm", "-f", "api-"+targetSlot)
		return fmt.Errorf("candidate api-%s failed /ready gate (live traffic preserved on %q): %w", targetSlot, currentSlot, err)
	}

	// Atomically persist new Caddy upstream to disk + reload Caddy inside container
	if err := caddy.PersistSlot(opts.RemHome, opts.Intent, secrets, targetSlot); err != nil {
		return fmt.Errorf("persist Caddy slot: %w", err)
	}
	if err := runner.RunCompose(ctx, targetProfiles, nil, "exec", "-T", "caddy", "caddy", "reload", "--config", "/etc/caddy/Caddyfile"); err != nil {
		logf("[caddy] Reload notice: %v", err)
	}

	// Drain & remove previous active slot (in Blue-Green mode)
	if strategy == StrategyBlueGreen && currentSlot != "" && currentSlot != targetSlot {
		logf("[drain] Sending SIGTERM to previous api-%s and cleaning up...", currentSlot)
		oldProfiles := append(append([]string{}, infraProfiles...), "slot-"+currentSlot)
		_ = runner.RunCompose(ctx, oldProfiles, nil, "stop", "-t", "30", "api-"+currentSlot)
		_ = runner.RunCompose(ctx, oldProfiles, nil, "rm", "-f", "api-"+currentSlot)
	}

	// Drop superseded old app images after the new slot is live and old containers are removed
	currentImageIDs := []string{
		docker.InspectImageID(ctx, serverImageRef),
		docker.InspectImageID(ctx, webImageRef),
	}
	for _, staleID := range SupersededImageIDs(prevImageIDs, currentImageIDs) {
		shortID := staleID
		if len(shortID) > 19 {
			shortID = shortID[:19]
		}
		if err := docker.RemoveImage(ctx, staleID); err != nil {
			logf("[cleanup] Skipping old image %s (still referenced or in use)", shortID)
		} else {
			logf("[cleanup] Dropped superseded image %s", shortID)
		}
	}

	// Persist updated HostState (reboot-safe active slot marker!)
	state.ReleaseVersion = opts.Lockfile.ReleaseVersion
	state.ActiveSlot = targetSlot
	state.Initialized = true
	state.IntentionalStop = false
	state.IndexBoundFingerprint = newFP
	if err := config.SaveState(opts.RemHome, state); err != nil {
		return fmt.Errorf("save host state: %w", err)
	}

	liveURL := config.PublicURL(opts.Intent.Domain, opts.Intent.HTTPPort)
	if config.IsPlainHTTPDomain(opts.Intent.Domain) {
		port := opts.Intent.HTTPPort
		if port == 0 {
			port = 80
		}
		edgeCtx, edgeCancel := context.WithTimeout(ctx, 20*time.Second)
		defer edgeCancel()
		_ = probes.WaitForReady(edgeCtx, fmt.Sprintf("http://127.0.0.1:%d/ready", port), "", "")
	}

	logf("[done] Rem is live on slot api-%s! Access it at %s", targetSlot, liveURL)
	return nil
}

func waitContainerReady(ctx context.Context, runner *docker.Runner, profiles []string, service string) error {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	probeCmd := `import urllib.request, sys
try:
    r = urllib.request.urlopen('http://127.0.0.1:8000/ready', timeout=4)
    sys.exit(0 if r.status == 200 else 1)
except Exception:
    sys.exit(1)`
	for {
		err := runner.RunCompose(ctx, profiles, nil, "exec", "-T", service, "python", "-c", probeCmd)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// CleanupStaleSlots ensures no inactive slot remains running after a crash recovery.
func CleanupStaleSlots(ctx context.Context, remHome string, activeSlot string, intent config.ClusterIntent) {
	other := NextSlot(activeSlot)
	if _, err := os.Stat(filepath.Join(remHome, "compose", "compose.base.yml")); err != nil {
		return
	}
	runner := &docker.Runner{RemHome: remHome}
	profiles := append(docker.ComputeInfraProfiles(intent), "slot-"+other)
	_ = runner.RunCompose(ctx, profiles, nil, "rm", "-sf", "api-"+other)
}
