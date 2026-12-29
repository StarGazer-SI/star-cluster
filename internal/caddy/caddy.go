package caddy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	starcluster "github.com/StarGazer-SI/star-cluster"
	"github.com/StarGazer-SI/star-cluster/internal/config"
)

type MainRenderParams struct {
	IsPlainHTTP    bool
	Domain         string
	HTTPPort       int
	ACMEEmail      string
	ManagedMinIO   bool
	MinIOSubdomain string
	S3Bucket       string
}

type UpstreamRenderParams struct {
	ActiveUpstream    string
	SecretHeaderName  string
	SecretHeaderValue string
}

func RenderCaddyfile(intent config.ClusterIntent) ([]byte, error) {
	tmplBytes, err := starcluster.EmbeddedAssets.ReadFile("templates/caddy/Caddyfile.tmpl")
	if err != nil {
		return nil, fmt.Errorf("read Caddyfile.tmpl: %w", err)
	}
	t, err := template.New("Caddyfile").Parse(string(tmplBytes))
	if err != nil {
		return nil, err
	}
	isPlainHTTP := config.IsPlainHTTPDomain(intent.Domain)
	sub := strings.TrimSpace(intent.MinIOSubdomain)
	if sub == "" && !isPlainHTTP {
		sub = "s3." + strings.TrimSpace(intent.Domain)
	}
	port := intent.HTTPPort
	if port == 0 {
		port = 80
	}
	bucket := strings.Trim(strings.TrimSpace(intent.Services.S3.Bucket), "/")
	if bucket == "" {
		bucket = "project-storage"
	}
	params := MainRenderParams{
		IsPlainHTTP:    isPlainHTTP,
		Domain:         strings.TrimSpace(intent.Domain),
		HTTPPort:       port,
		ACMEEmail:      strings.TrimSpace(intent.ACMEEmail),
		ManagedMinIO:   intent.Services.S3.Mode == config.ModeManaged,
		MinIOSubdomain: sub,
		S3Bucket:       bucket,
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, params); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func RenderActiveUpstream(slot string, secretHeaderName, secretHeaderValue string) ([]byte, error) {
	tmplBytes, err := starcluster.EmbeddedAssets.ReadFile("templates/caddy/active_upstream.conf.tmpl")
	if err != nil {
		return nil, fmt.Errorf("read active_upstream.conf.tmpl: %w", err)
	}
	t, err := template.New("active_upstream").Parse(string(tmplBytes))
	if err != nil {
		return nil, err
	}
	upstream := "api-blue:8000"
	if slot == "green" {
		upstream = "api-green:8000"
	}
	var buf bytes.Buffer
	err = t.Execute(&buf, UpstreamRenderParams{
		ActiveUpstream:    upstream,
		SecretHeaderName:  secretHeaderName,
		SecretHeaderValue: secretHeaderValue,
	})
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PersistSlot atomically writes Caddyfile and active_upstream.conf to disk so
// host reboots always come back pointing at the exact active Blue/Green slot (O15).
func PersistSlot(remHome string, intent config.ClusterIntent, secrets config.GeneratedSecrets, slot string) error {
	caddyDir := filepath.Join(remHome, "caddy")
	if err := os.MkdirAll(caddyDir, 0o700); err != nil {
		return err
	}
	mainBytes, err := RenderCaddyfile(intent)
	if err != nil {
		return err
	}
	upBytes, err := RenderActiveUpstream(slot, secrets.SecretHeaderName, secrets.SecretHeaderVal)
	if err != nil {
		return err
	}
	if err := atomicWrite(filepath.Join(caddyDir, "Caddyfile"), mainBytes); err != nil {
		return err
	}
	return atomicWrite(filepath.Join(caddyDir, "active_upstream.conf"), upBytes)
}

func atomicWrite(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReloadViaAdminSocket sends the persisted Caddyfile to Caddy's local Unix-socket Admin API
// for zero-downtime upstream switching (no TCP port exposed).
func ReloadViaAdminSocket(ctx context.Context, remHome string) error {
	sockPath := filepath.Join(remHome, "run", "caddy-admin.sock")
	caddyfile, err := os.ReadFile(filepath.Join(remHome, "caddy", "Caddyfile"))
	if err != nil {
		return err
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sockPath)
		},
	}
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/load", bytes.NewReader(caddyfile))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/caddyfile")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("caddy admin reload failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
