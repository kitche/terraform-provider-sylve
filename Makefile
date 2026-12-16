VERSION := 0.3.0
GO ?= go
MIRROR ?= $(HOME)/.terraform.d/plugins
PLUGIN := terraform-provider-sylve_v$(VERSION)

.PHONY: build test install
build:
	$(GO) build -buildvcs=false -o $(PLUGIN) .

test:
	$(GO) test ./...

install: build
	@platform="$$("$(GO)" env GOOS)_$$("$(GO)" env GOARCH)"; \
	install_dir="$(MIRROR)/registry.opentofu.org/local/sylve/$(VERSION)/$$platform"; \
	install -d "$$install_dir" && \
	install -m 0755 "$(PLUGIN)" "$$install_dir/$(PLUGIN)"
