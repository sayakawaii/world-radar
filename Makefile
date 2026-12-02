# World Radar build targets.
#
# The frontend is built by Vite into web/dist and copied into
# internal/api/webdist, where it is embedded into the Go binary.

BINARY  := worldradar
PKG     := ./cmd/worldradar
WEBDIST := internal/api/webdist
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || date +%Y%m%d%H%M)
LDFLAGS := -s -w -X main.version=$(VERSION)

DEPLOY_HOST ?= 64.176.54.200
DEPLOY_USER ?= root

export GOTOOLCHAIN := local
export CGO_ENABLED := 0

.PHONY: help
help:
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}'

.PHONY: web
web: ## Build the frontend and stage it for embedding
	cd web && npm install --no-fund --no-audit && npm run build
	rm -rf $(WEBDIST)
	mkdir -p $(WEBDIST)
	cp -r web/dist/. $(WEBDIST)/
	printf '# Populated by "make web" with the built frontend bundle.\n' > $(WEBDIST)/.gitkeep

.PHONY: build
build: ## Build the server for the host platform
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) $(PKG)

.PHONY: all
all: web build ## Frontend and server

.PHONY: release
release: web ## Static linux/amd64 binary with the frontend embedded
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY)-linux-amd64 $(PKG)

.PHONY: run
run: build ## Run locally with .env
	set -a; [ -f .env ] && . ./.env; set +a; ./bin/$(BINARY)

.PHONY: dev
dev: ## Vite dev server on 5174, proxying the API to :8090
	cd web && npm run dev

.PHONY: check
check: ## go vet, gofmt check and tests
	go vet ./...
	@test -z "$$(gofmt -l cmd internal config)" || (gofmt -l cmd internal config; echo "gofmt needed"; exit 1)
	go test ./...

.PHONY: deploy
deploy: release ## Build and ship to the host
	./deploy/deploy.sh $(DEPLOY_USER)@$(DEPLOY_HOST)

.PHONY: clean
clean:
	rm -rf bin web/dist
