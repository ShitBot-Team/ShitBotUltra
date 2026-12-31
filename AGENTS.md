# AGENTS.md

- **Repository**: `ShitBot-Team/ShitBotUltra`
- **Component**: `shitbotteam.ultra.core` (`github.com/ShitBot-Team/ShitBotUltra`), `shitbotteam.ultra.webui`
- **Stack**: Go 1.25+, pure-Go SQLite (`modernc.org/sqlite`) + MySQL (`go-sql-driver/mysql`) + PostgreSQL (`lib/pq`), embedded Vue 3 + TypeScript + Tailwind CSS v4 bundle (Vite)
- **License**: `AGPL-3.0-only` (`ShitBot-Team and contributors`)

> **Precedence**: Explicit user instructions override file rules. `AGENTS.md` is the single agent instruction file in every repository; do not recreate `agent.md`.

## 1. Multi-Repository Ecosystem

| Repo | Component / Package | Role |
| --- | --- | --- |
| `ShitBotUltra` | `shitbotteam.ultra.core`, `webui` | Core engine, protocols, WebUI, adapters, templates, ChromeHeadlessShell manager, SQLite imports |
| `ShitBotUltra-Desktop` | `shitbotteam.ultra.desktop` | Windows Avalonia UI 11.3 console + bundled `core-host` |
| `ShitBotUltra-CLI` | `shitbotteam.ultra.cli` (`sbu`) | Standalone Go CLI host with SHA-256 self-updater |
| `ShitBotUltra-MC-API` | `shitbotteam.ultra.minecraft.{api,bridge}` | Embeddable Java 8 Bridge client & API library |
| `ShitBotUltra-Minecraft` | `shitbotteam.ultra.minecraft.*` | Thin Bukkit/Paper/Folia/Velocity/Bungee/Nukkit plugins |
| `astrbot_plugin_shitbotultra` | `astrbot_plugin_shitbotultra` | AstrBot v4 integration plugin (HTTP + WS ticket API) |

## 2. Core Repository Map

- `cmd/core/` — Standalone `ShitBotUltra-Core` binary (`serve`, `--webui`/`--no-webui`, `--debug`, `--config-dir`, `config validate`)
- `runtime/` — Public embedding API (`New`, `Run`, `WaitReady`, `Shutdown`, `Status`, `ValidateConfig`); forwards `Options.Version` to Bridge hub
- `sdk/{adapter,extension,render,update}/` — Public extension interfaces (never leak `internal/` types)
- `api/{admin/v1/openapi.yaml,bridge/v1/,extensions/v1/,templates/v1/}` — Authoritative HTTP, Bridge (`types.go`, `compat.go`, `envelope.schema.json`), plugin, and template contracts
- `internal/adapter/{registry,onebotv11,qqofficial,discord}/` — Scoped bot platform adapters
- `internal/{binding,command,forwarding,inventory,passwordreset,player,qqbind,task}/` — Domain services (incl. per-group policies/blacklists, Bridge/SMTP password reset, QQ Official QR quick-bind)
- `internal/bootstrap/{config_sync,conversations,engine,extensions,groups,images,performance,routing,tasks,updates}.go` — Runtime wiring, cache-first SQL config sync & hot-reload, bridge/bot routing, command & plugin dispatch
- `internal/{config,events,fault,instance,packagefs,securefs,telemetry,updating}/` — YAML store, event bus (WebSocket + SSE), instance locking, ZIP verification, host resource telemetry, update handoff
- `internal/storage/{sqlite,mysql,postgres,driver}/` — Dialect-portable SQL layer, schema migrations (v6, incl. runtime config persistence), and pure-Go drivers
- `internal/gateway/admin/` — Admin HTTP/SSE/WS handlers (`ws.go` ticket-auth stream + 2s telemetry, `groups.go`, `network.go`, `password_reset.go`, `qqbind.go`, `rendering.go`, `rendering_browser.go`, `config_http.go`, `dashboard.go`, `settings.go`, `updates.go`, etc.)
- `internal/gateway/minecraft/` — WebSocket MC Bridge v1 hub (`hub.go`, `protocol_adapter.go` versioned codec registry, compatibility rejection retention & rate-limited `node.incompatible`/`node.outdated` events)
- `internal/importer/shitbot/{importer,jobs,easybot}.go` — ShitBot schema 7 & EasyBot SQLite importer
- `internal/rendering/{browser,browser_sources,browser_archive,catalog,service}.go` — Headless browser manager (CfT / npmmirror / custom + CDP probe) & template rendering
- `web/` — Vue 3 + TypeScript + Tailwind CSS v4 frontend source (`vite.config.ts` builds to `internal/webui/dist/`; shared helpers in `web/src/utils/{compatibility,events,format,secret}.ts`)
- `internal/webui/` — Go `embed.FS` serving the compiled WebUI bundle from `internal/webui/dist/` with strict CSP headers
- `docs/`, `examples/` — User/developer documentation (`bridge-v1.md`, `astrbot-integration.md`, etc.), sample YAML config, hello plugin
- `.github/workflows/{ci.yml,publish-release.yml}` — Go/WebUI CI & unified release publisher (Core + latest CLI & Desktop release builds)

## 3. Build, Test & Verification Commands

```bash
go vet ./...
go build ./...
go test -count=1 ./...
go run ./cmd/core --version
```

WebUI TypeScript check & Vite production bundle (`internal/webui/dist/`):

```bash
cd web && npm ci && npm run build
```

When touching `api/bridge/v1/{types.go,compat.go,envelope.schema.json}`, also run tests across `./api/bridge/v1/... ./internal/gateway/minecraft/... ./internal/bootstrap/... ./internal/gateway/admin/... ./runtime/...` and refresh the LF SHA-256 table in `../ShitBotUltra-MC-API/docs/core-compatibility.md`.

## 4. Architecture & Hard Invariants

1. **Package boundary**: Only `runtime/` and `sdk/*` are public Go APIs for hosts (`ShitBotUltra-CLI`, `core-host`, `cmd/core`). Keep business logic in `internal/*`.
2. **Protocol authority**: Changes to Admin API, Bridge payloads, extension schema, or template schema must update `api/*` first, then downstream consumers (`web/`, Desktop, MC-API). Keep `api/bridge/v1/types.go`, `compat.go`, `envelope.schema.json`, and `docs/bridge-v1.md` in lockstep.
3. **`sbu` client tag validation**: Both Admin HTTP/WS (`X-SBU-Client` / `sbu` header, or `sbu` query param on `/api/v1/ws`) and Bridge WS (handshake header + every envelope `sbu` field) enforce `config.ValidSBUClient` (`^sbu([-/][a-zA-Z0-9_.-]{1,32})?$`, length 3–40) before further handling.
4. **Bridge versioning & compatibility**:
   - `api/bridge/v1/compat.go` is the single source of truth for `MinProtocolVersion`, `MaxProtocolVersion`, `LatestMCAPIVersion`, `MinCompatibleMCAPIVersion`, `AllowLegacyWithoutMCAPIVersion`, optional adapter bounds, and `KnownFeatures`.
   - **Additive changes** (optional fields, new events/capabilities): keep `MinProtocolVersion` unchanged; update `LatestMCAPIVersion` and `KnownFeatures` as needed.
   - **Breaking changes**: bump `Version` and `MinProtocolVersion` (and/or `MinCompatibleMCAPIVersion`, setting `AllowLegacyWithoutMCAPIVersion = false` if legacy clients cannot safely run). Incompatible nodes are rejected with `control/handshake.rejected` (`INCOMPATIBLE_VERSION`, `update_required: true`, `update_available: true`) + WS `1008`, recorded in `NodeStatus` until fixed/removed, and emit rate-limited `node.incompatible` events.
   - **Dual-version transitions**: register a new `protocolAdapter` in `internal/gateway/minecraft/protocol_adapter.go`, keep `MinProtocolVersion` covering the old major version, and bump `MaxProtocolVersion`/`Version`.
   - **Auth before disclosure**: never send `core_version`, compatibility policy, or `handshake.rejected` before validating node ID and Bearer token. Validate optional `hello` metadata (`mc_api_version`, `protocol_versions`, `features`) strictly, and keep `Reconcile` pruning `lastRejected` for removed nodes.
5. **Configuration, hot-reload & token security**: Runtime config sections persist cache-first in SQL (v6) with write-through to `config.yaml` and ETag conflict checks, exclusive `run/` instance lock, and zero-restart hot-reload (only HTTP transport, DB connection, and renderer pool capacity require restart). `secrets/admin.token` defaults to `admin123` on loopback only; non-loopback listeners reject `admin123` with `INSECURE_DEFAULT_TOKEN`. Admin WebSocket uses single-use tickets (`POST /api/v1/ws/ticket`) with loopback isolation; online token rotation uses `PUT /api/v1/admin-token`.
6. **Multi-platform identity**: Treat all bot identities as scoped (`platform`, `scope`, `chat_id` / `account_id`). Preserve reply message IDs and forbid `unbind_on_leave` on platforms lacking reliable per-channel leave signals (`qq.official`, `discord`). Never leak plaintext passwords (`password.reset` / `password.change`) into logs, console commands (in `bridge` mode), or event payloads.
7. **Safe imports & updates**: `internal/importer/shitbot` validates sizes/codecs strictly and backs up SQLite before commit/restore. Host updates verify GitHub Releases solely via HTTPS + SHA-256 (`digest` or `SHA256SUMS.txt`); never introduce release `.sig` keys. Browser downloads enforce TLS and public-IP SSRF checks (loopback allowed only in test helpers).
8. **WebUI consistency**: Author pages under `web/src/` using Vue 3 `<script setup lang="ts">` and Tailwind CSS v4 without inline `style` attributes or runtime template compilation (strict CSP `style-src 'self'`). Use `.notice.error` (not `.notice.danger`) for error banners, validate external URLs with `safeLink(...)`, reuse `web/src/utils/compatibility.ts` for node version badges, and rebuild committed assets in `internal/webui/dist/` via `cd web && npm run build` whenever `web/` changes.

## 5. Git, Release & Licensing Rules

- **Commits**: Conventional Commits (`<type>(<scope>): <description>`). Use existing Git user identity and commit signing; never disable signing or add AI `Co-authored-by`.
- **PRs**: Open/link an issue before submitting feature/bugfix PRs (`CONTRIBUTING.md`). Report only verified test/build results.
- **Releases**: `publish-release.yml` builds Core archives (`ShitBotUltra-Core-<ver>-<platform>.zip/.tar.gz`), aggregates the latest released archives from `ShitBot-Team/ShitBotUltra-CLI` and `ShitBot-Team/ShitBotUltra-Desktop` (excluding Minecraft plugin repos), and publishes unified `.sha256` + `SHA256SUMS.txt`.
- **License**: Retain complete `AGPL-3.0-only` `LICENSE` and `THIRD_PARTY_NOTICES.md` attribution (e.g. Vue 3 MIT, `BaiZhouziYou` templates).
