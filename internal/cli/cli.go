package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	starcluster "github.com/StarGazer-SI/star-cluster"
	"github.com/StarGazer-SI/star-cluster/internal/backup"
	"github.com/StarGazer-SI/star-cluster/internal/caddy"
	"github.com/StarGazer-SI/star-cluster/internal/config"
	"github.com/StarGazer-SI/star-cluster/internal/docker"
	"github.com/StarGazer-SI/star-cluster/internal/manifest"
	"github.com/StarGazer-SI/star-cluster/internal/ollama"
	"github.com/StarGazer-SI/star-cluster/internal/probes"
	"github.com/StarGazer-SI/star-cluster/internal/rollout"
	"github.com/StarGazer-SI/star-cluster/internal/service"
	"github.com/StarGazer-SI/star-cluster/internal/version"
	"github.com/StarGazer-SI/star-cluster/internal/webui"
)

func Run(args []string) int {
	remHome := config.DefaultRemHome()
	filtered := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--dir" && i+1 < len(args) {
			remHome = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(args[i], "--dir=") {
			remHome = strings.TrimPrefix(args[i], "--dir=")
			continue
		}
		filtered = append(filtered, args[i])
	}

	if len(filtered) == 0 {
		printUsage()
		return 0
	}

	m, lock, err := loadEmbeddedMetadata()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error loading embedded metadata: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd := filtered[0]
	rest := filtered[1:]

	switch cmd {
	case "version", "-v", "--version":
		fmt.Printf("remctl %s (commit %s, built %s, manifest schema %s)\n", version.Version, version.Commit, version.BuildDate, m.SchemaVersion)
		return 0
	case "help", "-h", "--help":
		printUsage()
		return 0
	case "init":
		return cmdInit(ctx, remHome, m, lock, rest)
	case "ui":
		return cmdUI(ctx, remHome, m, lock, rest)
	case "config":
		return cmdConfig(remHome, m, lock, rest)
	case "deploy":
		return cmdDeploy(ctx, remHome, m, lock, rest)
	case "up":
		return cmdUp(ctx, remHome, lock, rest)
	case "down":
		return cmdDown(ctx, remHome, rest)
	case "rollback":
		return cmdRollback(ctx, remHome, m, lock, rest)
	case "status":
		return cmdStatus(remHome)
	case "logs":
		return cmdLogs(ctx, remHome, rest)
	case "doctor":
		return cmdDoctor(ctx, remHome)
	case "backup":
		return cmdBackup(remHome, rest)
	case "bundle":
		return cmdBundle(ctx, lock, rest)
	case "service":
		return cmdService(remHome, rest)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		printUsage()
		return 1
	}
}

func loadEmbeddedMetadata() (*manifest.Manifest, config.Lockfile, error) {
	mBytes, err := starcluster.EmbeddedAssets.ReadFile("releases/tier0-manifest.json")
	if err != nil {
		return nil, config.Lockfile{}, err
	}
	m, err := manifest.Parse(mBytes)
	if err != nil {
		return nil, config.Lockfile{}, err
	}
	lBytes, err := starcluster.EmbeddedAssets.ReadFile("releases/lockfile.json")
	if err != nil {
		return nil, config.Lockfile{}, err
	}
	var lock config.Lockfile
	if err := json.Unmarshal(lBytes, &lock); err != nil {
		return nil, config.Lockfile{}, err
	}
	return m, lock, nil
}

func cmdInit(ctx context.Context, remHome string, m *manifest.Manifest, lock config.Lockfile, args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	web := fs.Bool("web", false, "Launch browser Setup Wizard on 127.0.0.1:3001")
	port := fs.Int("port", 3001, "Local port for Setup Web UI")
	offline := fs.Bool("offline", false, "Configure for air-gapped offline deployment")
	noAutostart := fs.Bool("no-autostart", false, "Do not register OS boot recovery service")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if err := config.EnsureHomeLayout(remHome); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if _, err := config.LoadOrCreateSecrets(remHome); err != nil {
		fmt.Fprintf(os.Stderr, "error generating internal secrets: %v\n", err)
		return 1
	}

	if *web {
		srv, err := webui.NewServer(remHome, *port, m, lock, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if err := srv.ListenAndServe(ctx, true); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}

	reader := bufio.NewReader(os.Stdin)
	intent := config.DefaultIntent()
	intent.OfflineMode = *offline
	intent.Autostart = !*noAutostart

	fmt.Println("Rem Agentic Workspace — Interactive Setup Wizard (StarGazer-SI)")
	fmt.Printf("State directory: %s\n\n", remHome)

	intent.Domain = promptDefault(reader, "Primary domain ('localhost', LAN IP e.g. 192.168.1.50, or public domain e.g. rem.example.com)", "localhost")
	if !config.IsPlainHTTPDomain(intent.Domain) {
		intent.ACMEEmail = promptDefault(reader, "TLS certificate contact email (Let's Encrypt)", "")
		intent.MinIOSubdomain = promptDefault(reader, "MinIO public subdomain (for HTTPS presigned URLs)", "s3."+intent.Domain)
	}

	fmt.Println("\n--- Initial SuperAdmin Account ---")
	intent.SuperAdmin.Username = promptDefault(reader, "SuperAdmin username", "admin")
	intent.SuperAdmin.Email = promptDefault(reader, "SuperAdmin email", "admin@system.local")
	for {
		pw := promptDefault(reader, "SuperAdmin password (min 12 chars)", "")
		if len(pw) >= 12 {
			intent.SuperAdmin.Password = pw
			break
		}
		fmt.Println("Password must be at least 12 characters.")
	}

	fmt.Println("\n--- Infrastructure Mode (managed = auto-provision local container, external = BYO URL) ---")
	if promptChoice(reader, "PostgreSQL mode [managed/external]", "managed") == "external" {
		intent.Services.Postgres.Mode = config.ModeExternal
		intent.Services.Postgres.ExternalURL = promptDefault(reader, "DATABASE_URL", "")
	}
	if promptChoice(reader, "Redis mode [managed/external]", "managed") == "external" {
		intent.Services.Redis.Mode = config.ModeExternal
		intent.Services.Redis.ExternalURL = promptDefault(reader, "REDIS_URL", "")
		intent.Services.Redis.Key = promptDefault(reader, "REDIS_KEY (optional)", "")
	}
	if promptChoice(reader, "Qdrant mode [managed/external]", "managed") == "external" {
		intent.Services.Qdrant.Mode = config.ModeExternal
		intent.Services.Qdrant.ExternalURL = promptDefault(reader, "QDRANT_CLUSTER_ENDPOINT", "")
		intent.Services.Qdrant.APIKey = promptDefault(reader, "QDRANT_API_KEY (optional)", "")
	}
	if promptChoice(reader, "Object Storage (S3/MinIO) mode [managed/external]", "managed") == "external" {
		intent.Services.S3.Mode = config.ModeExternal
		intent.Services.S3.EndpointURL = promptDefault(reader, "S3_ENDPOINT_URL (blank for native AWS)", "")
		intent.Services.S3.Bucket = promptDefault(reader, "S3_BUCKET_NAME", "project-storage")
		intent.Services.S3.Region = promptDefault(reader, "S3_REGION", "us-east-1")
	}

	fmt.Println("\n--- Unified Multimodal LLM & Embeddings ---")
	hw := ollama.DetectHardware()
	fmt.Printf("Detected hardware: %s (%d GB RAM) -> Suggested local models: %s (~%.1f GB) + %s (~%.2f GB)\n",
		hw.GPUName, hw.RAMGB, hw.RecommendedLLM, hw.RecommendedLLMSizeGB, hw.RecommendedEmbed, hw.RecommendedEmbedSize)
	if promptChoice(reader, "Model provider [managed (Local Ollama) / external (Cloud API)]", "managed") == "external" {
		intent.Services.LLM.Mode = config.ModeExternal
		intent.Services.Embeddings.Mode = config.ModeExternal
		intent.Services.LLM.ProviderURL = promptDefault(reader, "LLM_PROVIDER_URL", "https://api.openai.com/v1")
		intent.Services.LLM.APIKey = promptDefault(reader, "LLM_API_KEY", "")
		intent.Services.LLM.MainModel = promptDefault(reader, "MAIN_LLM_MODEL_NAME (must support vision)", "gpt-4o-mini")
		intent.Services.Embeddings.ProviderURL = promptDefault(reader, "EMBEDDING_MODEL_PROVIDER_URL", intent.Services.LLM.ProviderURL)
		intent.Services.Embeddings.APIKey = promptDefault(reader, "EMBEDDING_MODEL_API_KEY", intent.Services.LLM.APIKey)
		intent.Services.Embeddings.Model = promptDefault(reader, "EMBEDDING_MODEL_NAME", "text-embedding-3-small")
		intent.Services.Embeddings.Dimensions = promptDefault(reader, "EMBEDDING_DIMENSIONS (optional)", "")
	} else {
		intent.Services.LLM.MainModel = promptDefault(reader, "Local Ollama vision model", hw.RecommendedLLM)
		intent.Services.Embeddings.Model = promptDefault(reader, "Local Ollama embedding model", hw.RecommendedEmbed)
	}

	if err := config.SaveIntent(remHome, intent); err != nil {
		fmt.Fprintf(os.Stderr, "error saving rem.yaml: %v\n", err)
		return 1
	}

	if intent.Autostart {
		if msg, err := service.Install(remHome); err == nil {
			fmt.Println("Reboot recovery:", msg)
		} else {
			fmt.Printf("Note: skipped OS boot service registration (%v). Run 'remctl service install' later if needed.\n", err)
		}
	}

	fmt.Printf("\nSaved configuration to %s\n", filepath.Join(remHome, "rem.yaml"))
	fmt.Println("Next steps: run 'remctl doctor' to test connections, then 'remctl deploy' (or 'remctl deploy --build').")
	return 0
}

func cmdUI(ctx context.Context, remHome string, m *manifest.Manifest, lock config.Lockfile, args []string) int {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	port := fs.Int("port", 3001, "Localhost port")
	buildLocal := fs.Bool("build", false, "Use local source build override")
	noBrowser := fs.Bool("no-browser", false, "Do not auto-open browser")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	srv, err := webui.NewServer(remHome, *port, m, lock, *buildLocal)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if err := srv.ListenAndServe(ctx, !*noBrowser); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func cmdConfig(remHome string, m *manifest.Manifest, lock config.Lockfile, args []string) int {
	if len(args) == 0 {
		fmt.Println("Usage: remctl config <list|get|set|export>")
		return 2
	}
	intent, err := config.LoadIntent(remHome)
	if err != nil {
		intent = config.DefaultIntent()
	}
	secrets, _ := config.LoadOrCreateSecrets(remHome)
	st := config.LoadState(remHome)

	switch args[0] {
	case "list":
		env := config.RenderEnvMap(intent, secrets, lock, remHome)
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			val := env[k]
			if f, ok := m.Lookup(k); ok && f.IsSecret && val != "" {
				val = "********"
			}
			fmt.Printf("%s=%s\n", k, val)
		}
		return 0

	case "get":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: remctl config get <KEY>")
			return 2
		}
		k := args[1]
		if m.IsTierMinus1Excluded(k) {
			fmt.Fprintf(os.Stderr, "%s is a Tier -1 variable managed inside Rem Admin Settings, not Tier 0.\n", k)
			return 2
		}
		env := config.RenderEnvMap(intent, secrets, lock, remHome)
		val := env[k]
		if f, ok := m.Lookup(k); ok && f.IsSecret && val != "" {
			val = "********"
		}
		fmt.Printf("%s=%s\n", k, val)
		return 0

	case "set":
		fs := flag.NewFlagSet("config set", flag.ContinueOnError)
		forceAck := fs.Bool("force-reindex-ack", false, "Acknowledge vector re-index impact for index-bound changes")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() < 1 || !strings.Contains(fs.Arg(0), "=") {
			fmt.Fprintln(os.Stderr, "Usage: remctl config set [--force-reindex-ack] KEY=VALUE")
			return 2
		}
		parts := strings.SplitN(fs.Arg(0), "=", 2)
		key, val := strings.TrimSpace(parts[0]), parts[1]
		if err := m.ValidateMutation(key, st.Initialized, *forceAck); err != nil {
			fmt.Fprintf(os.Stderr, "blocked: %v\n", err)
			return 2
		}
		if intent.Tier0Overrides == nil {
			intent.Tier0Overrides = map[string]string{}
		}
		intent.Tier0Overrides[key] = val
		if err := config.EnsureHomeLayout(remHome); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if err := config.SaveIntent(remHome, intent); err != nil {
			fmt.Fprintf(os.Stderr, "error saving config: %v\n", err)
			return 1
		}
		fmt.Printf("Updated %s in %s. Run 'remctl deploy' to apply.\n", key, filepath.Join(remHome, "rem.yaml"))
		return 0

	case "export":
		intent.SuperAdmin.Password = ""
		intent.Services.LLM.APIKey = ""
		intent.Services.Embeddings.APIKey = ""
		intent.Services.Qdrant.APIKey = ""
		intent.Services.Redis.Key = ""
		intent.Services.S3.SecretKey = ""
		raw, _ := json.MarshalIndent(intent, "", "  ")
		fmt.Println(string(raw))
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown config subcommand %q\n", args[0])
		return 2
	}
}

func cmdDeploy(ctx context.Context, remHome string, m *manifest.Manifest, lock config.Lockfile, args []string) int {
	fs := flag.NewFlagSet("deploy", flag.ContinueOnError)
	buildLocal := fs.Bool("build", false, "Build server and web_client from sibling source folders")
	forceAck := fs.Bool("force-reindex-ack", false, "Acknowledge index-bound vector change")
	confirmPull := fs.Bool("confirm-model-pull", false, "Explicitly confirm downloading missing local Ollama models")
	nonInteractive := fs.Bool("non-interactive", false, "Disable interactive prompts")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	intent, err := config.LoadIntent(remHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "No configuration found at %s. Run 'remctl init' first.\n", remHome)
		return 1
	}

	// Hard Rule (O6): Check missing local Ollama models & ALWAYS ask before downloading!
	llmManaged := intent.Services.LLM.Mode == config.ModeManaged
	embManaged := intent.Services.Embeddings.Mode == config.ModeManaged
	if llmManaged || embManaged {
		checkURL := "http://127.0.0.1:11434"
		mainModel := ""
		if llmManaged {
			mainModel = intent.Services.LLM.MainModel
		}
		embedModel := ""
		if embManaged {
			embedModel = intent.Services.Embeddings.Model
		}
		st := ollama.CheckLocalStatus(ctx, checkURL, mainModel, embedModel)
		if st.OllamaReachable && len(st.MissingModels) > 0 {
			names := make([]string, 0, len(st.MissingModels))
			fmt.Println("Missing local Ollama models detected:")
			for _, mm := range st.MissingModels {
				names = append(names, mm.Name)
				fmt.Printf("  - %s (%s, ~%.2f GB)\n", mm.Name, mm.Role, mm.EstimatedSizeGB)
			}
			approved := *confirmPull
			if !approved && !*nonInteractive {
				reader := bufio.NewReader(os.Stdin)
				ans := strings.ToLower(strings.TrimSpace(promptDefault(reader, "Download these missing models now? [y/N]", "n")))
				approved = ans == "y" || ans == "yes"
			}
			if !approved {
				fmt.Fprintln(os.Stderr, "Model download declined (remctl never downloads models without explicit confirmation). Choose an installed model or re-run with --confirm-model-pull.")
				return 3
			}
			if err := ollama.PullModelsWithConsent(ctx, checkURL, names, true, func(line string) { fmt.Println(line) }); err != nil {
				fmt.Fprintf(os.Stderr, "model pull failed: %v\n", err)
				return 1
			}
		}
	}

	err = rollout.Execute(ctx, rollout.Options{
		RemHome:         remHome,
		Intent:          intent,
		Lockfile:        lock,
		Manifest:        m,
		BuildLocal:      *buildLocal,
		ForceReindexAck: *forceAck,
		OnLog:           func(line string) { fmt.Println(line) },
	})
	if err != nil {
		if errors.Is(err, manifest.ErrIndexBoundLocked) {
			fmt.Fprintf(os.Stderr, "blocked: %v\n", err)
			return 2
		}
		fmt.Fprintf(os.Stderr, "deploy failed: %v\n", err)
		return 1
	}
	return 0
}

func cmdUp(ctx context.Context, remHome string, lock config.Lockfile, args []string) int {
	fs := flag.NewFlagSet("up", flag.ContinueOnError)
	wait := fs.Bool("wait", true, "Wait until /ready returns 200")
	_ = fs.Parse(args)

	intent, err := config.LoadIntent(remHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "No configuration at %s. Run 'remctl init' first.\n", remHome)
		return 1
	}
	st := config.LoadState(remHome)
	if st.IntentionalStop {
		st.IntentionalStop = false
		_ = config.SaveState(remHome, st)
	}
	slot := st.ActiveSlot
	if slot == "" {
		slot = "blue"
	}
	secrets, err := config.LoadOrCreateSecrets(remHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	_ = docker.MaterializeComposeFiles(remHome)
	_ = caddy.PersistSlot(remHome, intent, secrets, slot)
	rollout.CleanupStaleSlots(ctx, remHome, slot, intent)

	profiles := append(docker.ComputeInfraProfiles(intent), "slot-"+slot)
	runner := &docker.Runner{RemHome: remHome, OnLog: func(line string) { fmt.Println(line) }}
	if err := runner.RunCompose(ctx, profiles, nil, "up", "-d"); err != nil {
		fmt.Fprintf(os.Stderr, "up failed: %v\n", err)
		return 1
	}
	if *wait && config.IsPlainHTTPDomain(intent.Domain) {
		port := intent.HTTPPort
		if port == 0 {
			port = 80
		}
		wCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		if err := probes.WaitForReady(wCtx, fmt.Sprintf("http://127.0.0.1:%d/ready", port), "", ""); err != nil {
			fmt.Fprintf(os.Stderr, "warning: stack started but /ready did not return 200 yet: %v\n", err)
			return 1
		}
	}
	fmt.Printf("Rem is up (release %s, active slot: api-%s).\n", lock.ReleaseVersion, slot)
	return 0
}

func cmdDown(ctx context.Context, remHome string, args []string) int {
	fs := flag.NewFlagSet("down", flag.ContinueOnError)
	volumes := fs.Bool("volumes", false, "Also delete persistent data volumes (DESTRUCTIVE)")
	_ = fs.Parse(args)

	intent, _ := config.LoadIntent(remHome)
	st := config.LoadState(remHome)
	profiles := append(docker.ComputeInfraProfiles(intent), "slot-blue", "slot-green")
	runner := &docker.Runner{RemHome: remHome, OnLog: func(line string) { fmt.Println(line) }}
	downArgs := []string{"down"}
	if *volumes {
		downArgs = append(downArgs, "-v")
	}
	if err := runner.RunCompose(ctx, profiles, nil, downArgs...); err != nil {
		fmt.Fprintf(os.Stderr, "down failed: %v\n", err)
		return 1
	}
	st.IntentionalStop = true
	_ = config.SaveState(remHome, st)
	return 0
}

func cmdRollback(ctx context.Context, remHome string, m *manifest.Manifest, lock config.Lockfile, args []string) int {
	snaps, err := config.ListSnapshots(remHome)
	if err != nil || len(snaps) == 0 {
		fmt.Fprintln(os.Stderr, "No Tier 0 snapshots available for rollback.")
		return 1
	}
	target := snaps[0].ID
	if len(args) > 0 {
		target = args[0]
	}
	fmt.Printf("Rolling back Tier 0 state to snapshot %s...\n", target)
	if err := config.RestoreSnapshot(remHome, target); err != nil {
		fmt.Fprintf(os.Stderr, "rollback failed: %v\n", err)
		return 1
	}
	intent, err := config.LoadIntent(remHome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load restored intent: %v\n", err)
		return 1
	}
	if err := rollout.Execute(ctx, rollout.Options{
		RemHome:         remHome,
		Intent:          intent,
		Lockfile:        lock,
		Manifest:        m,
		ForceReindexAck: true,
		OnLog:           func(line string) { fmt.Println(line) },
	}); err != nil {
		fmt.Fprintf(os.Stderr, "rollback deploy failed: %v\n", err)
		return 1
	}
	return 0
}

func cmdStatus(remHome string) int {
	st := config.LoadState(remHome)
	intent, err := config.LoadIntent(remHome)
	if err != nil {
		fmt.Printf("Rem is not initialized at %s. Run 'remctl init'.\n", remHome)
		return 0
	}
	fmt.Printf("Rem Status (%s)\n", remHome)
	fmt.Printf("  Initialized:  %v\n", st.Initialized)
	fmt.Printf("  Release:      %s\n", st.ReleaseVersion)
	fmt.Printf("  Active Slot:  %s\n", st.ActiveSlot)
	fmt.Printf("  Domain:       %s\n", intent.Domain)
	fmt.Printf("  DuckDB Mode:  %s (rollout=%s)\n", intent.Services.DuckDB.Backend, rollout.SelectStrategy(intent))
	fmt.Printf("  Reboot Hook:  autostart=%v\n", intent.Autostart)
	return 0
}

func cmdLogs(ctx context.Context, remHome string, args []string) int {
	intent, _ := config.LoadIntent(remHome)
	st := config.LoadState(remHome)
	slot := st.ActiveSlot
	if slot == "" {
		slot = "blue"
	}
	profiles := append(docker.ComputeInfraProfiles(intent), "slot-"+slot)
	runner := &docker.Runner{RemHome: remHome, OnLog: func(line string) { fmt.Println(line) }}
	logArgs := append([]string{"logs", "--tail", "150"}, args...)
	if err := runner.RunCompose(ctx, profiles, nil, logArgs...); err != nil {
		fmt.Fprintf(os.Stderr, "logs failed: %v\n", err)
		return 1
	}
	return 0
}

func cmdDoctor(ctx context.Context, remHome string) int {
	intent, err := config.LoadIntent(remHome)
	if err != nil {
		intent = config.DefaultIntent()
	}
	results := probes.RunAll(ctx, intent)
	failed := false
	for _, r := range results {
		fmt.Printf("[%-7s] %-28s — %s\n", strings.ToUpper(r.Status), r.Label, r.Detail)
		if r.Remediation != "" {
			fmt.Printf("          Fix: %s\n", r.Remediation)
		}
		if r.Status == "error" {
			failed = true
		}
	}
	if failed {
		return 1
	}
	return 0
}

func cmdBackup(remHome string, args []string) int {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	out := fs.String("out", filepath.Join(remHome, "backups", fmt.Sprintf("rem-backup-%s.tar.gz", time.Now().UTC().Format("20060102T150405Z"))), "Output archive path")
	_ = fs.Parse(args)
	if err := backup.CreateClusterArchive(remHome, *out); err != nil {
		fmt.Fprintf(os.Stderr, "backup failed: %v\n", err)
		return 1
	}
	fmt.Printf("Backup written to %s\n", *out)
	return 0
}

func cmdBundle(ctx context.Context, lock config.Lockfile, args []string) int {
	if len(args) == 0 {
		fmt.Println("Usage: remctl bundle <export|import>")
		return 2
	}
	switch args[0] {
	case "export":
		fs := flag.NewFlagSet("bundle export", flag.ContinueOnError)
		outDir := fs.String("out", "./rem-offline-bundle", "Output directory for offline bundle")
		_ = fs.Parse(args[1:])
		tarPath, err := backup.ExportOfflineBundle(ctx, lock, *outDir, func(l string) { fmt.Println(l) })
		if err != nil {
			fmt.Fprintf(os.Stderr, "bundle export failed: %v\n", err)
			return 1
		}
		fmt.Printf("Air-gapped bundle ready: %s\n", tarPath)
		return 0
	case "import":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: remctl bundle import <images.tar>")
			return 2
		}
		if err := backup.ImportOfflineBundle(ctx, args[1], func(l string) { fmt.Println(l) }); err != nil {
			fmt.Fprintf(os.Stderr, "bundle import failed: %v\n", err)
			return 1
		}
		fmt.Println("Offline OCI images loaded successfully.")
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown bundle command %q\n", args[0])
		return 2
	}
}

func cmdService(remHome string, args []string) int {
	if len(args) == 0 {
		fmt.Println("Usage: remctl service <install|uninstall>")
		return 2
	}
	switch args[0] {
	case "install":
		msg, err := service.Install(remHome)
		if err != nil {
			fmt.Fprintf(os.Stderr, "service install failed: %v\n", err)
			return 1
		}
		fmt.Println(msg)
		return 0
	case "uninstall":
		msg, err := service.Uninstall()
		if err != nil {
			fmt.Fprintf(os.Stderr, "service uninstall failed: %v\n", err)
			return 1
		}
		fmt.Println(msg)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown service subcommand %q\n", args[0])
		return 2
	}
}

func promptDefault(r *bufio.Reader, label, def string) string {
	if def != "" {
		fmt.Printf("%s [%s]: ", label, def)
	} else {
		fmt.Printf("%s: ", label)
	}
	line, _ := r.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	return line
}

func promptChoice(r *bufio.Reader, label, def string) string {
	v := strings.ToLower(promptDefault(r, label, def))
	if strings.HasPrefix(v, "e") {
		return "external"
	}
	return "managed"
}

func printUsage() {
	fmt.Print(`remctl — Rem Agentic Workspace Orchestrator (StarGazer-SI)

Usage:
  remctl [--dir <path>] <command> [flags]

Commands:
  init       Guided setup (--web for browser UI, default interactive TUI)
  ui         Open local Setup & Tier 0 Control Web UI (127.0.0.1:3001)
  config     Manage Tier 0 config (list | get | set | export)
  deploy     Validate, migrate, seed, and run adaptive Blue-Green rollout
  up         Bring saved cluster online (used by OS boot recovery hooks)
  down       Gracefully stop cluster containers (preserves volumes)
  rollback   Restore previous Tier 0 snapshot and roll back cleanly
  status     Show cluster state, active slot, and rollout strategy
  logs       Stream Docker Compose logs
  doctor     Run live connectivity, embedding, and 1x1 PNG vision probes
  backup     Archive cluster state and configuration
  bundle     Export/import air-gapped OCI image archives (export | import)
  service    Register/remove host reboot recovery service (install | uninstall)
  version    Print remctl and manifest schema version
`)
}
