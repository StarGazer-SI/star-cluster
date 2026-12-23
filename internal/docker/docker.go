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
	cmd.Env = append(os.Environ(), extraEnv...)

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
	done := make(chan struct{}, 2)
	stream := func(rd io.Reader) {
		s := bufio.NewScanner(rd)
		for s.Scan() {
			if r.OnLog != nil {
				r.OnLog(s.Text())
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
func (r *Runner) RunSystemSeed(ctx context.Context, profiles []string, sa config.SuperAdminConfig) error {
	all := append(append([]string{}, profiles...), "jobs")
	extra := []string{
		"SEED_SUPERADMIN_USERNAME=" + strings.TrimSpace(sa.Username),
		"SEED_SUPERADMIN_EMAIL=" + strings.TrimSpace(sa.Email),
		"SEED_SUPERADMIN_PASSWORD=" + sa.Password,
	}
	return r.RunCompose(ctx, all, extra, "run", "--rm",
		"-e", "SEED_SUPERADMIN_USERNAME",
		"-e", "SEED_SUPERADMIN_EMAIL",
		"-e", "SEED_SUPERADMIN_PASSWORD",
		"seed",
	)
}
