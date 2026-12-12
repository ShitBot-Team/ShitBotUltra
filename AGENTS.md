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
| `ShitBotUltra-Desktop` | `shitbotteam.ultra.desktop` | Windows WinUI 3 console + bundled `core-host` |
| `ShitBotUltra-CLI` | `shitbotteam.ultra.cli` (`sbu`) | Standalone Go CLI host |
| `ShitBotUltra-MC-API` | `shitbotteam.ultra.minecraft.{api,bridge}` | Embeddable Java 8 Bridge client & API library |
| `ShitBotUltra-Minecraft` | `shitbotteam.ultra.minecraft.*` | Thin Paper/Folia/Velocity/Bungee/Nukkit plugins |

## 2. Core Repository Map

- `cmd/core/` — Standalone `ShitBotUltra-Core` binary (`serve`, `--webui`/`--no-webui`, `--debug`, `--config-dir`, `config validate`)
- `runtime/` — Public embedding API (`New`, `Run`, `WaitReady`, `Shutdown`, `Status`, `ValidateConfig`)
- `sdk/{adapter,extension,render,update}/` — Public extension interfaces (never leak `internal/` types)
- `api/{admin/v1/openapi.yaml,bridge/v1/,extensions/v1/,templates/v1/}` — Authoritative HTTP, Bridge, plugin, and template contracts
- `internal/adapter/{registry,onebotv11,qqofficial,discord}/` — Scoped bot platform adapters
- `internal/{binding,command,forwarding,inventory,player,task}/` — Domain services
- `internal/bootstrap/{engine,routing,images,plugins,tasks}.go` — Runtime wiring, bridge/bot routing, command & plugin dispatch
- `internal/{config,events,fault,instance,packagefs,securefs,telemetry,updating}/` — YAML store, SSE bus, instance locking, ZIP verification, host resource telemetry, update handoff
- `internal/storage/{sqlite,mysql,postgres,driver}/` — Dialect-portable SQL layer, schema migrations (v4), and pure-Go drivers
- `internal/gateway/admin/` — Admin HTTP/SSE handlers (`rendering.go` + `rendering_browser.go`, etc.)
- `internal/gateway/minecraft/` — WebSocket MC Bridge v1 hub
- `internal/importer/shitbot/{importer,jobs,easybot}.go` — ShitBot schema 7 & EasyBot SQLite importer
- `internal/rendering/{browser,browser_sources,browser_archive,catalog,service}.go` — Headless browser manager (CfT / npmmirror / custom + CDP probe) & template rendering
- `web/` — Vue 3 + TypeScript + Tailwind CSS v4 frontend source (`vite.config.ts` builds to `internal/webui/dist/`)
- `internal/webui/` — Go `embed.FS` serving the compiled WebUI bundle from `internal/webui/dist/` with strict CSP headers
- `docs/`, `examples/` — User/developer documentation, sample YAML config, hello plugin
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

## 4. Architecture & Hard Invariants

1. **Package boundary**: Only `runtime/` and `sdk/*` are public Go APIs for hosts (`ShitBotUltra-CLI`, `core-host`, `cmd/core`). Keep business logic in `internal/*`.
2. **Protocol authority**: Changes to Admin API, Bridge payloads, extension schema, or template schema must update `api/*` first, then downstream consumers (`web/`, Desktop, MC-API).
3. **Configuration & token security**: Config lives in a single `config.yaml` with ETag conflict checks, exclusive `run/` instance lock, and `secrets/admin.token` (`admin123` default on first init; non-loopback listeners reject `admin123` with `INSECURE_DEFAULT_TOKEN`; online rotation via `PUT /api/v1/admin-token`).
4. **Multi-platform identity**: Treat all bot identities as scoped (`platform`, `scope`, `chat_id` / `account_id`). Preserve reply message IDs and forbid `unbind_on_leave` on platforms lacking reliable per-channel leave signals (`qq.official`, `discord`).
5. **Safe imports & updates**: `internal/importer/shitbot` validates sizes/codecs strictly and backs up SQLite before commit/restore. Host updates verify GitHub Releases solely via HTTPS + SHA-256 (`digest` or `SHA256SUMS.txt`); never introduce release `.sig` keys. Browser downloads enforce TLS and public-IP SSRF checks (loopback allowed only in test helpers).
6. **WebUI consistency**: Author pages under `web/src/` using Vue 3 `<script setup lang="ts">` and Tailwind CSS v4 without inline `style` attributes or runtime template compilation (strict CSP `style-src 'self'`). Rebuild committed assets in `internal/webui/dist/` via `cd web && npm run build` whenever `web/` changes.

## 5. Git, Release & Licensing Rules

- **Commits**: Conventional Commits (`<type>(<scope>): <description>`). Use existing Git user identity and commit signing; never disable signing or add AI `Co-authored-by`.
- **PRs**: Open/link an issue before submitting feature/bugfix PRs (`CONTRIBUTING.md`). Report only verified test/build results.
- **Releases**: `publish-release.yml` builds Core archives (`ShitBotUltra-Core-<ver>-<platform>.zip/.tar.gz`), aggregates the latest released archives from `ShitBot-Team/ShitBotUltra-CLI` and `ShitBot-Team/ShitBotUltra-Desktop` (excluding Minecraft plugin repos), and publishes unified `.sha256` + `SHA256SUMS.txt`.
- **License**: Retain complete `AGPL-3.0-only` `LICENSE` and `THIRD_PARTY_NOTICES.md` attribution (e.g. Vue 3 MIT, `BaiZhouziYou` templates).
