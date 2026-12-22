# tidysafe — local quality gate (SPEC §23.6). No CI service.
VERSION := $(shell TZ=UTC git log -1 --abbrev=7 --date=format-local:%Y%m%dT%H%MZ --format=%cd.%h 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: hooks check test test-integration eval build install

hooks:
	@mkdir -p .git/hooks
	@printf '#!/bin/sh\nexec scripts/check-private.sh\n' > .git/hooks/pre-commit
	@chmod +x .git/hooks/pre-commit
	@echo "pre-commit hook installed"

check:
	scripts/check-private.sh
	go vet ./...
	staticcheck ./...
	govulncheck ./...
	go test -race ./...

test:
	go test ./...

test-integration:
	go test -race -tags integration,faultinject ./...

eval:
	@test -n "$(TESTSET)" || (echo "usage: make eval TESTSET=DIR" && exit 2)
	bin/tidysafe eval --testset $(TESTSET) --json eval-report.json

build:
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/tidysafe ./cmd/tidysafe

install:
	@echo "Follow SPEC Appendix J.1 (install checklist). This target does not change the system."
