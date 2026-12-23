.PHONY: web-setup build test vet clean sync-manifest

web-setup:
	cd web-setup && npm ci && npm run build

build: web-setup
	go build -o bin/remctl ./cmd/remctl

test:
	go test -race -v ./...

vet:
	go vet ./...

sync-manifest:
	uv --directory ../server run python -m core.runtime_config.manifest --format json --output $(CURDIR)/releases/tier0-manifest.json

clean:
	rm -rf bin/ dist/ internal/webui/dist/
