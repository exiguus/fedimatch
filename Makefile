.PHONY: all lint test build docker secrets-scan run

# Default: run lint, tests, secret scan and build
all: lint test secrets-scan build

lint:
	golangci-lint run ./...

test:
	go test ./... -v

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

# Run docker-compose for local testing (builds images as needed).
# Compose reads the gitignored .env automatically (env_file + ${PORT}).
docker-run:
	docker compose up --build

# Run the image directly with .env injected at runtime (alternative to compose).
# Adjust the port mapping to the PORT value in .env.
docker-run-direct: docker-build
	docker run --rm --env-file .env -p 8082:8082 fedimatch:local

# Run the locally-built binary (builds it first if needed)
run: build
	./bin/fedimatch
