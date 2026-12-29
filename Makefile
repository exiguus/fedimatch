.PHONY: all lint test fuzz build docker secrets-scan run data-dir docker-run docker-run-direct pipeline notify profile dict-update vendor-mermaid

# Default: run lint, tests, secret scan and build
all: lint test secrets-scan build

lint:
	golangci-lint run ./...

test:
	go test ./... -v

# Fuzz each parser target briefly. The seed corpora always run with
# make test; this target additionally mutates inputs for the given time.
# go test accepts only one -fuzz pattern per run, hence one line per target.
# Longer session: go test ./internal/crawler/ -fuzz=FuzzExtractTags -fuzztime=10m
fuzz:
	go test ./internal/crawler/ -run=FuzzParseRobots -fuzz=FuzzParseRobots -fuzztime=30s
	go test ./internal/crawler/ -run=FuzzExtractTags -fuzz=FuzzExtractTags -fuzztime=30s
	go test ./internal/crawler/ -run=FuzzProfileNote -fuzz=FuzzProfileNote -fuzztime=30s
	go test ./internal/crawler/ -run=FuzzStatusContent -fuzz=FuzzStatusContent -fuzztime=30s
	go test ./internal/storage/ -run=FuzzSplitMarkdown -fuzz=FuzzSplitMarkdown -fuzztime=30s

# Scan git history for accidentally committed secrets.
# Install: go install github.com/zricethezav/gitleaks/v8@latest
secrets-scan:
	@command -v gitleaks >/dev/null 2>&1 || { echo "gitleaks not installed: go install github.com/zricethezav/gitleaks/v8@latest"; exit 1; }
	gitleaks detect --source . --redact --verbose

# Build the local binary for quick local runs
build:
	[ -d bin ] || mkdir bin
	CGO_ENABLED=0 GOOS=$(shell go env GOOS) GOARCH=$(shell go env GOARCH) \
		go build -trimpath -ldflags="-s -w" -o bin/fedimatch ./cmd/fedimatch

# Build the Docker image (uses Dockerfile at project root)
docker-build:
	# Build a local image for the host platform.
	docker build -t fedimatch:local .

# Create the host data directory mounted into the container at /data.
# Run once before the first docker compose up; the directory is owned by
# your user, which must match the container UID (1000, see Dockerfile).
data-dir:
	mkdir -p data

# Run docker-compose for local testing (builds images as needed).
# Compose reads the gitignored .env automatically (env_file + ${PORT}).
docker-run: data-dir
	docker compose up --build

# Run the image directly with .env injected at runtime (alternative to compose).
# Adjust the port mapping to the PORT value in .env.
docker-run-direct: docker-build data-dir
	docker run --rm --env-file .env -e FEDIMATCH_DATA_DIR=/data \
		-v "$(CURDIR)/data:/data" -p 8082:8082 fedimatch:local

# One-shot jobs against the compose service (same commands the host cron
# scripts in scripts/ run). Require the image to be built (make docker-build
# or docker compose build).
pipeline:
	docker compose run --rm --no-deps fedimatch run

notify:
	docker compose run --rm --no-deps fedimatch notify

profile:
	docker compose run --rm --no-deps fedimatch profile

# Run the locally-built binary (builds it first if needed)
run: build
	./bin/fedimatch

# Regenerate the embedded dictionary files (stopwords + synonyms) from
# pinned external sources (checksum-verified, protect-list applied for
# stopwords; review the diff before committing).
# Subcommands: go run ./cmd/dict-gen stopwords | synonyms | all
dict-update:
	go run ./cmd/dict-gen all

# Vendored browser assets: mermaid UMD build (a single self-contained file;
# the ESM build lazy-loads chunks and cannot be vendored alone). Pinned
# version + SHA256; run deliberately, review the diff, and commit.
MERMAID_VERSION := 11.17.2
MERMAID_SHA256 := 581ed7d74bd9048d0e3a91363927d72ef22942d7722546b27f7cc29e35390eb8

vendor-mermaid:
	curl -fsSL "https://cdn.jsdelivr.net/npm/mermaid@$(MERMAID_VERSION)/dist/mermaid.min.js" \
		-o internal/sitegen/vendor/mermaid.min.js
	echo "$(MERMAID_SHA256)  internal/sitegen/vendor/mermaid.min.js" | sha256sum -c -
	curl -fsSL "https://cdn.jsdelivr.net/npm/mermaid@$(MERMAID_VERSION)/LICENSE" \
		-o internal/sitegen/vendor/LICENSE-mermaid.txt
