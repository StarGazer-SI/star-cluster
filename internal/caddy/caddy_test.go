package caddy_test

import (
	"strings"
	"testing"

	"github.com/StarGazer-SI/star-cluster/internal/caddy"
	"github.com/StarGazer-SI/star-cluster/internal/config"
)

func TestRenderCaddyfileCustomDomainSplitHorizon(t *testing.T) {
	intent := config.DefaultIntent()
	intent.Domain = "rem.company.com"
	intent.ACMEEmail = "ops@company.com"

	out, err := caddy.RenderCaddyfile(intent)
	if err != nil {
		t.Fatalf("RenderCaddyfile: %v", err)
	}
	text := string(out)
	if !strings.Contains(text, "rem.company.com {") {
		t.Fatalf("missing primary domain block in:\n%s", text)
	}
	if !strings.Contains(text, "s3.rem.company.com {") {
		t.Fatalf("missing MinIO split-horizon subdomain block in:\n%s", text)
	}
	if !strings.Contains(text, "admin localhost:2019") {
		t.Fatalf("missing localhost admin directive")
	}
}

func TestRenderActiveUpstreamInjectsSecretHeaderAndSSEFlush(t *testing.T) {
	out, err := caddy.RenderActiveUpstream("green", "X-Internal-Secret", "top-secret-token")
	if err != nil {
		t.Fatalf("RenderActiveUpstream: %v", err)
	}
	text := string(out)
	if !strings.Contains(text, "reverse_proxy api-green:8000") {
		t.Fatalf("expected api-green:8000 upstream in:\n%s", text)
	}
	if !strings.Contains(text, "header_up X-Internal-Secret top-secret-token") {
		t.Fatalf("missing server-side SECRET_HEADER injection")
	}
	if !strings.Contains(text, "flush_interval -1") {
		t.Fatalf("missing SSE flush_interval -1")
	}
}

func TestRenderCaddyfileLANDomainProxiesMinIOOnPrimaryHTTPPort(t *testing.T) {
	intent := config.DefaultIntent()
	intent.Domain = "192.168.1.50"
	intent.HTTPPort = 80
	intent.Services.S3.Bucket = "team-files"

	out, err := caddy.RenderCaddyfile(intent)
	if err != nil {
		t.Fatalf("RenderCaddyfile: %v", err)
	}
	text := string(out)
	if !strings.Contains(text, "auto_https off") {
		t.Fatalf("expected auto_https off for LAN IP:\n%s", text)
	}
	if !strings.Contains(text, ":80 {") {
		t.Fatalf("expected wildcard :80 listener for LAN IP:\n%s", text)
	}
	if strings.Contains(text, "Strict-Transport-Security") {
		t.Fatalf("did not expect HSTS header in LAN HTTP mode:\n%s", text)
	}
	if !strings.Contains(text, "@s3 path /team-files /team-files/*") {
		t.Fatalf("expected Managed MinIO bucket proxy path in:\n%s", text)
	}
	if !strings.Contains(text, "header_up Host {http.request.host}") {
		t.Fatalf("expected Host header passthrough for SigV4 in:\n%s", text)
	}
}
