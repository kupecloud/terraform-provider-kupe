# terraform-provider-kupe Makefile

# Local gates run on the Go CI installs: setup-go reads go.mod's toolchain line,
# else its go line. A GOTOOLCHAIN the caller set wins (setup-go and kupey set local).
ifndef GOTOOLCHAIN
GO_MOD_TOOLCHAIN := $(shell awk '$$1=="toolchain"{t=$$2} $$1=="go"&&g==""{g="go"$$2} END{v=(t!=""?t:g); sub(/\r$$/,"",v); print v}' go.mod)
ifeq ($(shell echo '$(GO_MOD_TOOLCHAIN)' | grep -Ex 'go1\.[0-9]+(\.[0-9]+|rc[0-9]+)'),)
$(error go.mod names no Go release to run ('$(GO_MOD_TOOLCHAIN)'): set its go line to one, e.g. go mod edit -go=1.N.P)
endif
export GOTOOLCHAIN := $(GO_MOD_TOOLCHAIN)
endif

BINARY_NAME = terraform-provider-kupe
VERSION ?= dev
PROVIDER_ADDRESS ?= registry.terraform.io/kupecloud/kupe
# renovate: datasource=go depName=github.com/hashicorp/terraform-plugin-docs
TFPLUGINDOCS_VERSION ?= v0.25.0
GO := go
GOBIN ?= $(PWD)/bin
GOCACHE ?= $(PWD)/.tmp/go-build
# golangci-lint's cache stays in this checkout: from v2.12 its keys ignore the
# checkout path, so a shared cache reports another worktree's files, even a
# removed one. A caller value wins; this repo's CI does not set one, so CI
# lints with a cold cache in the checkout.
export GOLANGCI_LINT_CACHE ?= $(CURDIR)/.tmp/golangci-lint

# Acceptance tests run a real Terraform/OpenTofu CLI through
# terraform-plugin-testing. When TF_ACC_TERRAFORM_PATH is unset, the framework
# falls back to downloading Terraform via hc-install and verifying its GPG
# signature — that download breaks when HashiCorp's embedded signing key
# expires, so always point the framework at a locally installed binary.
TF_ACC_TERRAFORM_PATH ?= $(shell command -v tofu 2>/dev/null || command -v terraform 2>/dev/null)
TF_ACC_PROVIDER_HOST ?= $(if $(findstring tofu,$(TF_ACC_TERRAFORM_PATH)),registry.opentofu.org,registry.terraform.io)
TF_ACC_PROVIDER_NAMESPACE ?= kupecloud

.PHONY: all build test gosec govulncheck install local-provider tidy fmt vet tofu-validate docs-install docs-generate docs-validate docs release-check publish-dryrun clean help go-env

all: build

# The provider's embedded `providerAddress` is set to the Terraform Registry
# address. Both registries serve the same binary — the embedded value is
# documentation only and does not gate registry compatibility. See
# PUBLISHING.md "Dual-registry model" for the rationale.
build: ## Build the provider binary
	GOCACHE=$(GOCACHE) $(GO) build -ldflags "-X main.version=$(VERSION) -X main.providerAddress=$(PROVIDER_ADDRESS)" -o $(BINARY_NAME)

test: ## Run unit and acceptance tests (auto-detects tofu/terraform)
	@if [ -z "$(TF_ACC_TERRAFORM_PATH)" ]; then \
		echo "error: no tofu or terraform binary found in PATH"; \
		echo "install OpenTofu (https://opentofu.org/docs/intro/install/) or Terraform first"; \
		exit 1; \
	fi
	GOCACHE=$(GOCACHE) \
	TF_ACC_TERRAFORM_PATH=$(TF_ACC_TERRAFORM_PATH) \
	TF_ACC_PROVIDER_HOST=$(TF_ACC_PROVIDER_HOST) \
	TF_ACC_PROVIDER_NAMESPACE=$(TF_ACC_PROVIDER_NAMESPACE) \
	$(GO) test -v -timeout 20m ./...

gosec: ## Run gosec against the provider codebase
	GOCACHE=$(GOCACHE) GOWORK=off $(GO) run github.com/securego/gosec/v2/cmd/gosec@v2.31.0 -exclude-generated ./...

govulncheck: ## Run govulncheck against the provider codebase
	GOCACHE=$(GOCACHE) GOWORK=off $(GO) run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

# The pre-commit hooks that run Go read this through .github/hooks/go-env.sh,
# so they run on the Go and lint cache make uses. One NAME=value per line.
go-env: ## Print the Go environment the pre-commit Go hooks run with
	@printf 'GOTOOLCHAIN=%s\nGOLANGCI_LINT_CACHE=%s\n' "$$GOTOOLCHAIN" "$$GOLANGCI_LINT_CACHE"

install: build ## Install to local Terraform plugin directory
	mkdir -p ~/.terraform.d/plugins/registry.terraform.io/kupecloud/kupe/$(VERSION)/darwin_arm64
	cp $(BINARY_NAME) ~/.terraform.d/plugins/registry.terraform.io/kupecloud/kupe/$(VERSION)/darwin_arm64/

local-provider: ## Build a local provider binary and write a dev override config under .tmp/
	./scripts/prepare_local_provider.sh

tidy: ## Run go mod tidy
	GOCACHE=$(GOCACHE) $(GO) mod tidy

fmt: ## Format code
	GOCACHE=$(GOCACHE) $(GO) fmt ./...

vet: ## Run go vet
	GOCACHE=$(GOCACHE) $(GO) vet ./...

tofu-validate: ## Run OpenTofu validation against the local provider build
	./scripts/tofu_validate_examples.sh

docs-install: ## Install tfplugindocs locally into ./bin
	GOBIN=$(GOBIN) $(GO) install github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@$(TFPLUGINDOCS_VERSION)

docs-generate: ## Generate Terraform/OpenTofu registry docs into ./docs
	GOCACHE=$(GOCACHE) ./scripts/generate_provider_schema.sh
	GOCACHE=$(GOCACHE) PATH="$(GOBIN):$(PATH)" tfplugindocs generate --provider-name kupe --rendered-provider-name kupe --providers-schema .tmp/provider-schema.json

docs-validate: ## Validate generated registry docs
	GOCACHE=$(GOCACHE) ./scripts/generate_provider_schema.sh
	GOCACHE=$(GOCACHE) PATH="$(GOBIN):$(PATH)" tfplugindocs validate --provider-name kupe --providers-schema .tmp/provider-schema.json

docs: docs-install docs-generate docs-validate ## Install tfplugindocs, generate docs, and validate them

release-check: ## Check the release config, and that release binaries are built with the Go in go.mod
	GOCACHE="$(GOCACHE)" ./scripts/goreleaser.sh check
	GOCACHE="$(GOCACHE)" GOWORK=off ./scripts/goreleaser.sh build --snapshot --clean --single-target --skip=before
	@set -e; want=$$($(GO) env GOVERSION); found=0; \
	for f in dist/*/terraform-provider-kupe*; do \
		found=1; $(GO) version -m "$$f" | sed -n 1p; \
		got=$$($(GO) version "$$f" | awk '{print $$NF}'); \
		[ "$$got" = "$$want" ] || { echo "error: $$f was built with $$got, not $$want"; exit 1; }; \
	done; [ "$$found" = 1 ]

publish-dryrun: ## Dry-run goreleaser to inspect what publish.yaml would upload (see PUBLISHING.md)
	./scripts/goreleaser.sh release --snapshot --clean --skip=publish
	@echo
	@echo "Artifacts:"
	@ls dist/*.zip dist/*SHA256SUMS* 2>/dev/null
	@echo
	@echo "Signature requires GPG_PASSPHRASE (or an unprotected key in your GnuPG keyring)."
	@echo "Skip signing with: ./scripts/goreleaser.sh release --snapshot --clean --skip=sign,publish"

clean: ## Clean build artifacts
	rm -f $(BINARY_NAME)
	rm -rf dist/

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}'
