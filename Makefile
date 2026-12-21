# PhotoMap build targets.
BIN      := photomap
DIST     := dist
LDFLAGS  := -s -w
GOBUILD  := CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)"

# Package version for the .spk; the build number (commit count) keeps DSM upgrades ordered.
VERSION  ?= 0.1.0
BUILD    ?= $(shell git rev-list --count HEAD)
SPK_VERSION := $(VERSION)-$(shell printf '%04d' $(BUILD))

.PHONY: all build run test vet e2e linux-arm64 linux-amd64 bundle spk clean

## build for the host (development)
build:
	go build -o $(BIN) .

run: build
	./$(BIN) -library ./sample -cache ./data -addr :4321

test:
	go test ./...

vet:
	go vet ./...

## headless browser tests of the viewer (needs Node; boots its own server)
e2e:
	cd e2e && npm ci && npx playwright install chromium && npx playwright test

## cross-compile for the Synology DS220j (ARM64) — fully static, no glibc
linux-arm64:
	mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/$(BIN)-linux-arm64 .

## cross-compile for x86-64 Synology models
linux-amd64:
	mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/$(BIN)-linux-amd64 .

## build a ready-to-copy bundle for the DS220j (binary + launcher + guide)
bundle:
	mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/$(BIN)-linux-arm64 .
	rm -rf $(DIST)/photomap-ds220j && mkdir -p $(DIST)/photomap-ds220j
	cp $(DIST)/$(BIN)-linux-arm64 $(DIST)/photomap-ds220j/$(BIN)
	cp deploy/run.sh $(DIST)/photomap-ds220j/run.sh
	cp deploy/config.env.example $(DIST)/photomap-ds220j/config.env.example
	cp deploy/DEPLOY.md $(DIST)/photomap-ds220j/DEPLOY.md
	chmod +x $(DIST)/photomap-ds220j/$(BIN) $(DIST)/photomap-ds220j/run.sh
	# COPYFILE_DISABLE keeps macOS ._* metadata files out of the tarball.
	cd $(DIST) && COPYFILE_DISABLE=1 tar czf photomap-ds220j.tar.gz photomap-ds220j
	@echo "bundle: $(DIST)/photomap-ds220j.tar.gz"

## build the DSM 7 package for ARM64 models (install via Package Center → Manual Install)
spk: linux-arm64
	sh deploy/spk/build.sh $(DIST)/$(BIN)-linux-arm64 $(SPK_VERSION) $(DIST)

clean:
	rm -rf $(DIST) $(BIN)
