# AGENTS.md

- **Repository**: `ShitBot-Team/ShitBotUltra`
- **Component**: `shitbotteam.ultra.core` (`github.com/ShitBot-Team/ShitBotUltra`), `shitbotteam.ultra.webui`
- **Stack**: Go 1.24+, pure-Go SQLite (`modernc.org/sqlite`), embedded Vue 3 ES modules + Vite/TypeScript
- **Status**: Implemented; this repository holds shared org rules, specs, and contracts for all sibling repos.
- **License**: `AGPL-3.0-only` (`ShitBot-Team and contributors`)

> **Precedence**: Explicit user instructions override file rules. `AGENTS.md` is the single agent instruction file in every repository; do not recreate `agent.md`.

## 1. Multi-Repository Ecosystem

| Repo | Component / Package | Status | Ownership |
| --- | --- | --- | --- |
| `ShitBotUltra` | `shitbotteam.ultra.core`, `webui` | Implemented | Core engine, protocols, WebUI, adapters, templates, imports |
| `ShitBotUltra-Desktop` | `shitbotteam.ultra.desktop` | Implemented | Windows WinUI 3 console + bundled `core-host` |
| `ShitBotUltra-MC-API` | `shitbotteam.ultra.minecraft.{api,bridge}` | Implemented | Embeddable Java 8 Bridge client & API library |
| `ShitBotUltra-CLI` | `shitbotteam.ultra.cli` (`sbu`) | Unimplemented | Standalone Go CLI host (`flag`-based) |
| `ShitBotUltra-Minecraft` | `shitbotteam.ultra.minecraft.*` | Unimplemented | Thin Paper/Folia/Velocity/Bungee/Nukkit plugins |

## 2. Core Repository Map

- `cmd/core/` — Standalone `ShitBotUltra-Core` binary entrypoint (`serve`, `--webui`/`--no-webui`, `--config-dir`, `config validate`)
- `runtime/` — Public embedding API (`New`, `Run`, `WaitReady`, `Shutdown`, `Status`, `ValidateConfig`)
- `sdk/{adapter,extension,render,update}/` — Public extension interfaces (never leak `internal/` types)
- `api/{admin/v1/openapi.yaml,bridge/v1/}` — Authoritative Admin HTTP and Minecraft Bridge schemas
- `internal/adapter/{registry,onebotv11,qqofficial,discord}/` — Scoped bot platform adapters
- `internal/{binding,command,forwarding,inventory,player,task}/` — Core domain services
- `internal/{bootstrap,config,events,fault,instance,packagefs,securefs,storage/sqlite,updating}/` — Lifecycle, YAML store, SSE, SQLite migrations, updates
- `internal/gateway/{admin,minecraft}/` — Admin HTTP/SSE router and WebSocket MC bridge
- `internal/importer/shitbot/` — Schema 7 SQLite migration (bindings, stats, inventory snapshots)
- `internal/rendering/{builtin,chromium}/` — Headless Chromium template rendering & built-in templates
- `internal/webui/assets/` — Authored build-free Vue 3 ESM frontend (`favicon.png`, `logo.png`, `features/`, `styles/`)
- `web/` — Optional TypeScript/Vite build (`vite.config.mjs` outputs into `internal/webui/optimized/dist/`)
- `docs/`, `examples/` — Architecture/API specs, sample config, hello plugin
- `.github/workflows/{ci.yml,publish-release.yml}` — Cross-platform Go/WebUI CI & tagged release builder

## 3. Build, Test & Verification Commands

Run locally when modifying code (respect sibling constraints or explicit user overrides):

```bash
go vet ./...
go build ./...
go test -count=1 ./...
go run ./cmd/core --version
```

Optional WebUI TypeScript/Vite check:

```bash
cd web && npm ci && npm run build
```

## 4. Architecture & Hard Invariants

1. **Package boundary**: Only `runtime/` and `sdk/*` are public Go APIs for hosts (`ShitBotUltra-CLI`, `core-host`, `cmd/core`). Keep business logic in `internal/*`.
2. **Protocol authority**: Changes to Admin API or Bridge payloads must update `api/admin/v1/openapi.yaml` or `api/bridge/v1/` first, then downstream clients (`web/`, Desktop, MC-API).
3. **Configuration & token security**: Config lives in a single `config.yaml` with ETag conflict checks, exclusive `run/` instance lock, and `secrets/admin.token` (`admin123` default on first init; non-loopback listeners must reject `admin123` with `INSECURE_DEFAULT_TOKEN`; online rotation via `PUT /api/v1/admin-token`).
4. **Multi-platform identity**: Treat all bot identities as scoped (`platform`, `scope`, `chat_id` / `account_id`). Never assume every user/group ID is a numeric QQ ID; preserve reply message IDs and disable auto-unbind on platforms that omit member-leave signals when required.
5. **Safe imports & updates**: `internal/importer/shitbot` validates sizes/codecs strictly and never silently overwrites newer Core data. Updates verify GitHub Releases solely via HTTPS + SHA-256 (`digest` or `SHA256SUMS.txt`); never introduce release `.sig` keys or rotation schemes.
6. **WebUI consistency**: Edits under `internal/webui/assets/` must run natively without a Node build step (ESM + CSP compliant) and stay compatible with `web/` Vite bundling.

## 5. Git, Release & Licensing Rules

- **Commits**: Conventional Commits (`<type>(<scope>): <description>`; English type prefix, concise CN or EN description). Use existing Git user identity and commit signing; never disable signing or add AI `Co-authored-by`.
- **PRs**: Open/link an issue in the target repository before submitting feature/bugfix PRs (`CONTRIBUTING.md`). State only verified test/build results.
- **Releases**: `publish-release.yml` builds `ShitBotUltra-Core-<ver>-<platform>.zip/.tar.gz` (matching `ShitBotUltra-Desktop/scripts/core-release.ps1`) + `.sha256` + `SHA256SUMS.txt`.
- **License**: Retain complete `AGPL-3.0-only` `LICENSE` and `THIRD_PARTY_NOTICES.md` attribution (e.g. Vue 3 MIT, `BaiZhouziYou` templates).
