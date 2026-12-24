.PHONY: version test build build-web build-go build-release release update-hub clean

GIT_TAG := $(shell git describe --tags --exact-match 2>/dev/null)
GIT_LAST_TAG := $(shell git describe --tags --abbrev=0 2>/dev/null)
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME := $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

ifeq ($(VERSION),)
  ifneq ($(GIT_TAG),)
    VERSION := $(patsubst v%,%,$(GIT_TAG))
  else ifneq ($(GIT_LAST_TAG),)
    VERSION := $(patsubst v%,%,$(GIT_LAST_TAG))-dev.$(GIT_COMMIT)
  else
    VERSION := 0.4.0-dev.$(GIT_COMMIT)
  endif
endif

LDFLAGS := -s -w \
	-X hostlens/internal/version.Version=$(VERSION) \
	-X hostlens/internal/version.Commit=$(GIT_COMMIT) \
	-X hostlens/internal/version.BuildTime=$(BUILD_TIME)

BUMP ?= patch

version:
	@echo "VERSION=$(VERSION) COMMIT=$(GIT_COMMIT) BUILD_TIME=$(BUILD_TIME)"

test:
	go test ./...

build: build-web build-go

build-web:
	cd web && pnpm build

build-go:
	mkdir -p bin
	go build -ldflags="$(LDFLAGS)" -o bin/hostlens ./cmd/hostlens

# 编译跨架构二进制到 dist-bins/，供 Hub 向不同架构（amd64/arm64）的远程服务器分发
build-release: build-web
	@test -n "$(SIGNING_KEY)" -a -n "$(KEY_ID)" || { echo "Set SIGNING_KEY and KEY_ID for signed releases"; exit 1; }
	mkdir -p bin dist-bins
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="$(LDFLAGS)" -o dist-bins/hostlens-linux-amd64 ./cmd/hostlens
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="$(LDFLAGS)" -o dist-bins/hostlens-linux-arm64 ./cmd/hostlens
	cd dist-bins && sha256sum hostlens-linux-amd64 hostlens-linux-arm64 > checksums.txt
	go run ./cmd/sign-release dist-bins "$(KEY_ID)" "$(VERSION)" "$(GIT_COMMIT)" < "$(SIGNING_KEY)"

# 打 SemVer Git Tag 并推送到 origin 触发 GitHub Actions 发布
# 用法: make release [BUMP=patch|minor|major] [RELEASE_VERSION=0.5.0] [DRY_RUN=1] [NO_PUSH=1]
release:
	@./scripts/release.sh $(if $(RELEASE_VERSION),$(RELEASE_VERSION),$(BUMP)) \
		$(if $(filter 1 true,$(DRY_RUN)),--dry-run,) \
		$(if $(filter 1 true,$(NO_PUSH)),--no-push,)

# 从 GitHub Releases 拉取最新（或指定）版本更新本机 Hub 与 dist-bins/
# 用法: make update-hub [RELEASE_VERSION=v0.5.0]
update-hub:
	@./scripts/update-hub.sh $(if $(RELEASE_VERSION),--version $(RELEASE_VERSION),)

clean:
	rm -rf bin dist-bins internal/server/dist/*
