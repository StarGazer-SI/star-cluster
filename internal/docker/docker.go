package docker

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	starcluster "github.com/StarGazer-SI/star-cluster"
	"github.com/StarGazer-SI/star-cluster/internal/config"
)

type Runner struct {
	RemHome    string
	BuildLocal bool
	OnLog      func(line string)
}

// MaterializeComposeFiles writes embedded compose templates into ${REM_HOME}/compose/.
func MaterializeComposeFiles(remHome string) error {
	composeDir := filepath.Join(remHome, "compose")
	if err := os.MkdirAll(composeDir, 0o700); err != nil {
		return err
	}
	files := []string{"compose.base.yml", "compose.infra.yml", "compose.build.yml"}
	for _, f := range files {
		data, err := starcluster.EmbeddedAssets.ReadFile("templates/compose/" + f)
		if err != nil {
			return fmt.Errorf("read embedded %s: %w", f, err)
		}
		if err := os.WriteFile(filepath.Join(composeDir, f), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ComputeInfraServices returns the explicit managed infrastructure service names
// so Step 1 starts ONLY infra containers (never prematurely starting caddy/web).
func ComputeInfraServices(intent config.ClusterIntent) []string {
	var svcs []string
	if intent.Services.Postgres.Mode == config.ModeManaged {
		svcs = append(svcs, "postgres")
	}
	if intent.Services.Redis.Mode == config.ModeManaged {
		svcs = append(svcs, "redis")
	}
	if intent.Services.Qdrant.Mode == config.ModeManaged {
		svcs = append(svcs, "qdrant")
	}
	if intent.Services.S3.Mode == config.ModeManaged {
		svcs = append(svcs, "minio")
	}
	if intent.Services.LLM.Mode == config.ModeManaged || intent.Services.Embeddings.Mode == config.ModeManaged {
		svcs = append(svcs, "ollama")
	}
	return svcs
}

// ComputeInfraProfiles returns the exact per-service managed profiles enabled by ClusterIntent (O5).
func ComputeInfraProfiles(intent config.ClusterIntent) []string {
	var profiles []string
	if intent.Services.Postgres.Mode == config.ModeManaged {
		profiles = append(profiles, "managed-postgres")
	}
	if intent.Services.Redis.Mode == config.ModeManaged {
		profiles = append(profiles, "managed-redis")
	}
	if intent.Services.Qdrant.Mode == config.ModeManaged {
		profiles = append(profiles, "managed-qdrant")
	}
	if intent.Services.S3.Mode == config.ModeManaged {
		profiles = append(profiles, "managed-minio")
	}
	if intent.Services.LLM.Mode == config.ModeManaged || intent.Services.Embeddings.Mode == config.ModeManaged {
		profiles = append(profiles, "managed-ollama")
	}
	return profiles
}

func (r *Runner) baseArgs(profiles []string) []string {
	args := []string{
		"compose",
		"--env-file", filepath.Join(r.RemHome, ".env"),
		"-f", filepath.Join(r.RemHome, "compose", "compose.base.yml"),
		"-f", filepath.Join(r.RemHome, "compose", "compose.infra.yml"),
	}
	if r.BuildLocal {
		args = append(args, "-f", filepath.Join(r.RemHome, "compose", "compose.build.yml"))
	}
	for _, p := range profiles {
		args = append(args, "--profile", p)
	}
	return args
}

func (r *Runner) RunCompose(ctx context.Context, profiles []string, extraEnv []string, subArgs ...string) error {
	args := append(r.baseArgs(profiles), subArgs...)
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = r.RemHome
	cmd.Env = append(append(os.Environ(), "COMPOSE_ANSI=never", "NO_COLOR=1"), extraEnv...)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var logMu sync.Mutex
	done := make(chan struct{}, 2)
	stream := func(rd io.Reader) {
		s := bufio.NewScanner(rd)
		s.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for s.Scan() {
			line := strings.TrimSpace(strings.ReplaceAll(s.Text(), "\r", ""))
			if line == "" {
				continue
			}
			if r.OnLog != nil {
				logMu.Lock()
				r.OnLog(line)
				logMu.Unlock()
			}
		}
		done <- struct{}{}
	}
	go stream(stdout)
	go stream(stderr)
	<-done
	<-done
	return cmd.Wait()
}

func (r *Runner) RunMigrate(ctx context.Context, profiles []string) error {
	all := append(append([]string{}, profiles...), "jobs")
	return r.RunCompose(ctx, all, nil, "run", "--rm", "migrate")
}

// RunSystemSeed executes the one-shot SuperAdmin seeder passing credentials strictly as
// ephemeral process env vars so SEED_SUPERADMIN_PASSWORD never sits in long-lived API containers.
// Pre-imports all ORM models so SQLAlchemy resolves User->Document relationships cleanly even on
// rem images where system_seeder.py did not import every module model.
func (r *Runner) RunSystemSeed(ctx context.Context, profiles []string, sa config.SuperAdminConfig) error {
	all := append(append([]string{}, profiles...), "jobs")
	extra := []string{
		"SEED_SUPERADMIN_USERNAME=" + strings.TrimSpace(sa.Username),
		"SEED_SUPERADMIN_EMAIL=" + strings.TrimSpace(sa.Email),
		"SEED_SUPERADMIN_PASSWORD=" + sa.Password,
	}
	pySeed := `
import asyncio, os, sys
sys.path.insert(0, "/app/alembic")
sys.path.insert(0, "/app/src")
import modules.rag.ingestion_pipeline.model
import modules.system.authentication.auth_model
import modules.system.rbac.rbac_model
import modules.system.profile.user_profile_model
import modules.system.session.session_model
import modules.system.audit_trail.audit_trail_model
import modules.system.config.model
import modules.personal_chat.chat.model
import modules.coworkspace.model
import modules.personal_chat.agent.model
import modules.mcp_server.model
import modules.model_memory.personal_chat.model
for _mod in (
    "modules.personal_chat.folders.model",
    "modules.workspace.model",
    "modules.model_memory.workspace_chat.model",
):
    try:
        __import__(_mod)
    except ImportError:
        pass
from seeds.system_seeder import SystemSeeder
asyncio.run(SystemSeeder().run())
`
	return r.RunCompose(ctx, all, extra, "run", "--rm",
		"-e", "SEED_SUPERADMIN_USERNAME",
		"-e", "SEED_SUPERADMIN_EMAIL",
		"-e", "SEED_SUPERADMIN_PASSWORD",
		"--entrypoint", "python",
		"seed", "-c", pySeed,
	)
}

// RunExtraAccountsSeed idempotently seeds additional initial user accounts with their
// selected RBAC role (SUPER_ADMIN, ADMIN, STAFF_USER, PUBLIC_USER) via ephemeral JSON env.
func (r *Runner) RunExtraAccountsSeed(ctx context.Context, profiles []string, accountsJSON string) error {
	all := append(append([]string{}, profiles...), "jobs")
	pyScript := `
import asyncio, json, os, sys
sys.path.insert(0, "/app/src")
from pwdlib import PasswordHash
from sqlalchemy import select
from database.database import AsyncSessionLocal
import modules.rag.ingestion_pipeline.model
from modules.system.authentication.auth_model import User, UserStatus
from modules.system.rbac.rbac_model import Role, UserRole
from modules.system.profile.user_profile_model import UserProfile
import modules.system.session.session_model
import modules.system.audit_trail.audit_trail_model
import modules.system.config.model
import modules.personal_chat.chat.model
import modules.coworkspace.model
import modules.personal_chat.agent.model
import modules.mcp_server.model
import modules.model_memory.personal_chat.model
for _mod in (
    "modules.personal_chat.folders.model",
    "modules.workspace.model",
    "modules.model_memory.workspace_chat.model",
):
    try:
        __import__(_mod)
    except ImportError:
        pass

async def run():
    accounts = json.loads(os.environ.get("REM_EXTRA_ACCOUNTS_JSON", "[]"))
    if not accounts:
        return
    pwd = PasswordHash.recommended()
    async with AsyncSessionLocal() as session:
        for acc in accounts:
            uname = (acc.get("username") or "").strip()
            email = (acc.get("email") or "").strip()
            pw = acc.get("password") or ""
            role_name = (acc.get("role") or "ADMIN").strip().upper()
            if not uname or not email or not pw:
                continue
            existing = (await session.execute(select(User).where((User.username == uname) | (User.email == email)))).scalar_one_or_none()
            if existing:
                print(f"Account already exists, skipping: {uname}")
                continue
            role = (await session.execute(select(Role).where(Role.name == role_name))).scalar_one_or_none()
            if not role:
                print(f"Role {role_name} not found, skipping {uname}")
                continue
            user = User(username=uname, email=email, password_hash=pwd.hash(pw), status=UserStatus.ACTIVE, is_verified=True)
            session.add(user)
            await session.flush()
            session.add(UserRole(user_id=user.id, role_id=role.id))
            session.add(UserProfile(user_id=user.id, first_name=uname, last_name=""))
            print(f"Created initial account: {uname} ({role_name})")
        await session.commit()

asyncio.run(run())
`
	extra := []string{"REM_EXTRA_ACCOUNTS_JSON=" + accountsJSON}
	return r.RunCompose(ctx, all, extra, "run", "--rm",
		"-e", "REM_EXTRA_ACCOUNTS_JSON",
		"--entrypoint", "python",
		"seed", "-c", pyScript,
	)
}

// InspectImageID returns the local Docker image ID (sha256:...) for imageRef, or "" if not present.
func InspectImageID(ctx context.Context, imageRef string) string {
	ref := strings.TrimSpace(imageRef)
	if ref == "" {
		return ""
	}
	out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", ref).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// RemoveImage deletes an unused local Docker image by ID or ref (best-effort cleanup).
func RemoveImage(ctx context.Context, imageID string) error {
	id := strings.TrimSpace(imageID)
	if id == "" {
		return nil
	}
	return exec.CommandContext(ctx, "docker", "image", "rm", id).Run()
}

// IsContainerRunning reports whether any running Docker container name contains substr.
func IsContainerRunning(ctx context.Context, nameSubstr string) bool {
	out, err := exec.CommandContext(ctx, "docker", "ps", "--filter", "name="+nameSubstr, "--format", "{{.Names}}").Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

// ListPreservedVolumes returns friendly labels for existing rem-cluster persistent Docker volumes.
func ListPreservedVolumes(ctx context.Context) []string {
	out, err := exec.CommandContext(ctx, "docker", "volume", "ls", "--format", "{{.Name}}").Output()
	if err != nil {
		return nil
	}
	known := []struct {
		suffix string
		label  string
	}{
		{"rem_postgres_data", "PostgreSQL"},
		{"rem_qdrant_data", "Qdrant"},
		{"rem_minio_data", "MinIO (S3)"},
		{"rem_redis_data", "Redis"},
		{"rem_duckdb_data", "DuckDB"},
		{"rem_model_cache", "Model Cache"},
		{"rem_ollama_data", "Ollama Models"},
	}
	rawLines := strings.Split(string(out), "\n")
	var found []string
	for _, item := range known {
		for _, line := range rawLines {
			name := strings.TrimSpace(line)
			if name == item.suffix || strings.HasSuffix(name, "_"+item.suffix) {
				found = append(found, item.label)
				break
			}
		}
	}
	return found
}

// ParseHFModelDirs converts Hugging Face hub cache directory names (`models--org--repo`) into `org/repo` IDs.
func ParseHFModelDirs(rawOutput string) []string {
	seen := make(map[string]struct{})
	var models []string
	for _, line := range strings.Split(rawOutput, "\n") {
		base := strings.TrimSpace(filepath.Base(strings.TrimSpace(line)))
		if !strings.HasPrefix(base, "models--") {
			continue
		}
		trimmed := strings.TrimPrefix(base, "models--")
		modelID := strings.Replace(trimmed, "--", "/", 1)
		if modelID == "" {
			continue
		}
		if _, dup := seen[modelID]; dup {
			continue
		}
		seen[modelID] = struct{}{}
		models = append(models, modelID)
	}
	return models
}

// ListCachedHFModels inspects the active API container's /app/.cache/huggingface/hub directory (fast, read-only).
func ListCachedHFModels(ctx context.Context, activeSlot string) []string {
	slot := strings.TrimSpace(activeSlot)
	if slot != "blue" && slot != "green" {
		return nil
	}
	container := fmt.Sprintf("rem-cluster-api-%s-1", slot)
	out, err := exec.CommandContext(ctx, "docker", "exec", container, "sh", "-c", "ls -1 /app/.cache/huggingface/hub 2>/dev/null || true").Output()
	if err != nil {
		return nil
	}
	return ParseHFModelDirs(string(out))
}
