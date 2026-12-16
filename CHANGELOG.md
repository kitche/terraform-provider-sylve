# Changelog

## 0.3.0 - 2026-12-16

### Added

- Provider attributes for token and username/password authentication, with the
  existing `SYLVE_*` environment variables retained as fallbacks.
- Explicit `insecure`/`SYLVE_INSECURE` support for trusted-network HTTP and
  untrusted HTTPS endpoints.
- Typed `sylve_node` data source.
- GET-only `sylve_api` data source for parameterized API discovery.
- Read-only collection data sources for VM, jail, container, cluster, storage,
  network, firewall, file-service, certificate, notification, system and
  utility APIs.
- Managed `sylve_container` resource for asynchronous container create,
  spec/options update, read, import, and deletion, plus a typed
  `sylve_container` data source.
- Container resource tests and a complete container example.
- Mock HTTP client tests, a read-only data-source example, provider inventory,
  and gap analysis pinned to live Sylve commit
  `336525616b4cfbb9f5b4f5139a2addcabdfa03a5`.

### Changed

- Successful HTTP 204 responses no longer fail response-envelope decoding.
- Provider version is 0.3.0.

### Compatibility

- No existing resource or provider attribute was removed or renamed.
- Existing VM and jail CRUD schemas remain unchanged; the container resource is
  additive.
- Full CRUD support for other newly discovered Sylve objects is deferred until it can
  be verified on a disposable mutation-capable node; see
  `docs/gap-analysis.md`.
