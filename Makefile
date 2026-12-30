.PHONY: dev-db dev-db-down dev generate web-build build size test test-web lint vuln check docker golden-ts bench-build clean

VERSION ?= $(shell git describe --tags --always --dirty)
COMMIT ?= $(shell git rev-parse --short HEAD)

# sqlc, golangci-lint and govulncheck install into GOPATH/bin (see README).
# A shell that only has /usr/bin cannot see them, so Make adds the directory.
export PATH := $(HOME)/go/bin:$(PATH)

dev-db:
	docker compose -f docker/docker-compose.dev.yml up -d --wait

dev-db-down:
	docker compose -f docker/docker-compose.dev.yml down

dev:
	trap 'kill 0' INT TERM; go run ./cmd/zappaz serve & cd web && bun run dev & wait

generate:
	sqlc generate

# precompress gzips the build in place; internal/web serves it by Accept-Encoding.
web-build:
	cd web && bun install --frozen-lockfile && bun run build
	go run ./internal/web/precompress internal/web/dist
	touch internal/web/dist/.gitkeep

build: web-build
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/benalexb/zappaz-go/internal/buildinfo.Version=$(VERSION) -X github.com/benalexb/zappaz-go/internal/buildinfo.Commit=$(COMMIT)" -o bin/zappaz ./cmd/zappaz

# §1.3 target. CI checks the binary in the Docker image against the same limit.
MAX_BINARY_BYTES := 40000000

size: build
	@bytes=$$(wc -c < bin/zappaz | tr -d ' '); echo "bin/zappaz: $$bytes bytes, limit $(MAX_BINARY_BYTES)"; test $$bytes -lt $(MAX_BINARY_BYTES)

test:
	go test -race -count=1 ./...

# web/ arrives in M3. Until then these targets succeed so make check can run.
# One recipe line: exit 0 in a separate line would not stop Make.
# One test at a time. Chrome 158's headless virtual time drops clicks when many
# browser tests run together; the same files pass when they run alone.
# CI calls this target too, so the two cannot drift.
test-web:
	@if [ ! -f web/package.json ]; then echo "web/ not present; skipping frontend tests until M3"; exit 0; fi; \
	cd web && bun test --max-concurrency 1 ./test

lint:
	golangci-lint run
	@if [ ! -f web/package.json ]; then echo "web/ not present; skipping biome until M3"; exit 0; fi; \
	cd web && bunx biome ci src shared vite.config.ts

vuln:
	govulncheck ./...

check: generate
	git diff --exit-code -- internal/db/dbq
	@if git ls-files --others --exclude-standard -- internal/db/dbq | grep -q .; then echo "untracked generated files"; exit 1; fi
	$(MAKE) lint
	$(MAKE) test
	$(MAKE) test-web

docker:
	docker build -f docker/Dockerfile --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t zappaz:$(VERSION) .

golden-ts:
	cd ../zappaz-lite && bun install --frozen-lockfile
	cd ../zappaz-lite && CLIENT_SECRET=golden DATABASE_URL=postgres://golden@127.0.0.1:1/golden NODE_ENV=test \
		bun --no-env-file --tsconfig-override ./server/tsconfig.json ../zappaz-go/tools/ts-golden/normalize.ts ../zappaz-go/internal/wa/normalize/testdata

# The images and the program that tools/bench/run.ts uses (docs/benchmarks/README.md).
bench-build:
	docker build -f docker/Dockerfile --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) \
		--label zappaz.bench.commit=$$(git describe --always --dirty --abbrev=40 --exclude '*') -t zappaz-go:bench .
	docker build -f ../zappaz-lite/docker/Dockerfile \
		--label zappaz.bench.commit=$$(git -C ../zappaz-lite describe --always --dirty --abbrev=40 --exclude '*') -t zappaz-lite:bench ../zappaz-lite
	CGO_ENABLED=0 GOOS=linux go build -tags load -trimpath -ldflags "-s -w" -o bin/bench/replay ./tools/bench/replay

clean:
	rm -rf bin
	find internal/web/dist -mindepth 1 ! -name .gitkeep -delete
