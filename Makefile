VERSION := 0.2.0
GO ?= go
PLATFORM := $(shell $(GO) env GOOS)_$(shell $(GO) env GOARCH)
MIRROR ?= $(HOME)/.terraform.d/plugins
INSTALL_DIR := $(MIRROR)/registry.opentofu.org/local/sylve/$(VERSION)/$(PLATFORM)
PLUGIN := terraform-provider-sylve_v$(VERSION)

.PHONY: build test install
build:
	$(GO) build -buildvcs=false -o $(PLUGIN) .

test:
	$(GO) test ./...

install: build
	install -d "$(INSTALL_DIR)"
	install -m 0755 "$(PLUGIN)" "$(INSTALL_DIR)/$(PLUGIN)"
