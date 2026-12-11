.PHONY: build build-web build-go build-release clean

VERSION ?= 0.4.0
LDFLAGS := -s -w -X hostlens/internal/version.Version=$(VERSION)

build: build-web build-go

build-web:
	cd web && pnpm build

build-go:
	go build -ldflags="$(LDFLAGS)" -o bin/hostlens ./cmd/hostlens

# 编译跨架构二进制到 dist-bins/，供 Hub 向不同架构（amd64/arm64）的远程服务器分发
build-release: build-web
	mkdir -p dist-bins
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="$(LDFLAGS)" -o dist-bins/hostlens-linux-amd64 ./cmd/hostlens
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="$(LDFLAGS)" -o dist-bins/hostlens-linux-arm64 ./cmd/hostlens
	cp dist-bins/hostlens-linux-amd64 bin/hostlens.new && mv -f bin/hostlens.new bin/hostlens

clean:
	rm -rf bin dist-bins internal/server/dist/*
