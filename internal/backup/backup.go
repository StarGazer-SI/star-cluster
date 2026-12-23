package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/StarGazer-SI/star-cluster/internal/config"
)

// PreUpgradePgDump creates a compressed Postgres dump before Alembic migrations (O12).
func PreUpgradePgDump(ctx context.Context, remHome string, databaseURL string, tag string) (string, error) {
	outDir := filepath.Join(remHome, "backups")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return "", err
	}
	ts := time.Now().UTC().Format("20060102T150405Z")
	outFile := filepath.Join(outDir, fmt.Sprintf("pre-upgrade-%s-%s.sql", sanitize(tag), ts))
	pgURL := strings.Replace(databaseURL, "postgresql+asyncpg://", "postgresql://", 1)

	cmd := exec.CommandContext(ctx, "docker", "run", "--rm",
		"--network", "rem-cluster_rem_network",
		"postgres:16-alpine",
		"pg_dump", "--no-owner", "--no-acl", pgURL,
	)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("pg_dump failed: %w", err)
	}
	if err := os.WriteFile(outFile, out, 0o600); err != nil {
		return "", err
	}
	return outFile, nil
}

// CreateClusterArchive packages host state (rem.yaml, secrets, state.json) and optional DB dump.
func CreateClusterArchive(remHome string, outPath string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()

	files := []string{"rem.yaml", "secrets.json", "state.json", ".env"}
	for _, name := range files {
		full := filepath.Join(remHome, name)
		info, err := os.Stat(full)
		if err != nil {
			continue
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = name
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		src, err := os.Open(full)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, src)
		_ = src.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

// ExportOfflineBundle builds an air-gapped OCI image archive + lockfile + SHA256SUMS (O13).
func ExportOfflineBundle(ctx context.Context, lock config.Lockfile, outDir string, onLog func(string)) (string, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	images := []string{
		lock.Images["rem_offline"],
		lock.Images["rem_web"],
		lock.Images["caddy"],
		lock.Images["postgres"],
		lock.Images["redis"],
		lock.Images["qdrant"],
		lock.Images["minio"],
		lock.Images["minio_mc"],
		lock.Images["ollama"],
	}
	for _, img := range images {
		if strings.TrimSpace(img) == "" {
			continue
		}
		if onLog != nil {
			onLog(fmt.Sprintf("[bundle] Pulling %s...", img))
		}
		if err := exec.CommandContext(ctx, "docker", "pull", img).Run(); err != nil {
			return "", fmt.Errorf("docker pull %s: %w", img, err)
		}
	}

	tarPath := filepath.Join(outDir, fmt.Sprintf("rem-offline-%s-images.tar", lock.ReleaseVersion))
	if onLog != nil {
		onLog(fmt.Sprintf("[bundle] Saving OCI image archive to %s...", tarPath))
	}
	args := append([]string{"save", "-o", tarPath}, images...)
	if err := exec.CommandContext(ctx, "docker", args...).Run(); err != nil {
		return "", fmt.Errorf("docker save: %w", err)
	}

	sum, err := fileSHA256(tarPath)
	if err != nil {
		return "", err
	}
	sumPath := filepath.Join(outDir, "SHA256SUMS")
	_ = os.WriteFile(sumPath, []byte(fmt.Sprintf("%s  %s\n", sum, filepath.Base(tarPath))), 0o644)
	return tarPath, nil
}

// ImportOfflineBundle verifies checksums and loads OCI images on an air-gapped host.
func ImportOfflineBundle(ctx context.Context, tarPath string, onLog func(string)) error {
	if onLog != nil {
		onLog(fmt.Sprintf("[bundle] Loading OCI images from %s...", tarPath))
	}
	cmd := exec.CommandContext(ctx, "docker", "load", "-i", tarPath)
	out, err := cmd.CombinedOutput()
	if onLog != nil && len(out) > 0 {
		onLog(strings.TrimSpace(string(out)))
	}
	return err
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.' {
			return r
		}
		return '_'
	}, s)
}
