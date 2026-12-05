# Extension Contract (v1)

`api/extensions/v1` defines the manifest and runtime contract for local JavaScript plugins loaded by Core (`sdk/extension.APIVersion == 1`).

## Package Requirements

- Archive format: ZIP (`<= 64 MiB`, `<= 2048` entries, no symlinks or Windows reserved names).
- Required root manifest: `plugin.json` matching [plugin.manifest.schema.json](plugin.manifest.schema.json).
- Entry script: single self-contained `.js` file bundled in the ZIP (no Node.js `require`, filesystem, network, or timer globals).

## Exported Lifecycle & Handlers

- `exports.init(config)` — validates/initializes with administrator-supplied configuration matching `config_schema`.
- `exports.enable()` / `exports.disable()` / `exports.dispose()` — lifecycle hooks (5s call budget).
- `exports.onEvent(event)` — receives subscribed events (`message`, `node.connected`, `node.disconnected`, `player.joined`, `player.left`, `players.snapshot`) when granted `events`.
- `exports.onCommand(request)` — handles declared bot commands (returning string, unified message object, or `null`) when granted `commands`.
- `exports.tick()` — periodic timer callback when granted `timers` with `tick_seconds > 0`.
- `exports.providers` — named synchronous JSON data providers when granted `render.provider`.

## Host Call API (`ultra.call(method, request)`)

Every call requires both the declared manifest capability and explicit administrator grant (`sdk/extension.Grant`) matching target network/route/node scopes:

| Method | Capability | Description |
| --- | --- | --- |
| `bindings.list` | `bindings.read` | Query player bindings in authorized networks |
| `bindings.add` / `bindings.remove` | `bindings.write` | Modify bindings under unified binding rules |
| `players.list` | `players.read` | Query player snapshots in authorized networks |
| `inventory.get` | `inventory.read` | Read latest inventory snapshot in authorized networks |
| `messages.send` | `messages.send` | Send message to authorized route (`render.request` needed for image segments) |
| `game.request` | `game.<action>` | Dispatch Bridge action (`chat.send`, `player.kick`, `command.execute`, `inventory.read`, `tps.read`, `permission.check`, `placeholder.resolve`) to authorized nodes |
| `render.request` | `render.request` | Render image template to temporary `resource_id` |
| `storage.get` / `storage.set` | `storage` | Per-plugin isolated KV storage (`<= 64 KiB` per key, `<= 256 KiB` total) |
