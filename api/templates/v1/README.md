# Image Template Contract (v1)

`api/templates/v1` defines the manifest and browser page runtime contract for HTML/CSS image templates rendered via headless Chromium / ChromeHeadlessShell (`sdk/render.APIVersion == 1`).

## Package Requirements

- Archive format: ZIP (`<= 64 MiB`, `<= 2048` entries, no symlinks).
- Required root manifest: `template.json` matching [template.manifest.schema.json](template.manifest.schema.json).
- Entry file: local `.html` inside the template archive. Total viewport pixels (`width * height * scale * scale`) must not exceed `32,000,000`.

## Browser Sandbox & Isolation

- Templates are served exclusively from a single-use loopback HTTP root (`127.0.0.1:0/<nonce>/`).
- Non-local network requests (`http://`, `https://`, `ws://`, etc.) are blocked by CDP `Fetch.requestPaused`; all fonts, images, scripts, and CSS must be bundled inside the template package or embedded `data:` URIs.
- CSP enforced by Core: `sandbox allow-scripts allow-same-origin; default-src 'self' data: blob:; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'`.

## Page Runtime API (`globalThis.ultra`)

Before `entry` executes, Core freezes `globalThis.ultra`:

- `ultra.context.data` — validated payload JSON from built-in data providers (`core.online`, `core.profile`, `core.inventory`, `core.performance`), plugins, or render requests.
- `ultra.context.theme` — merged theme JSON object.
- `ultra.context.locale` — BCP-47 locale tag (default `zh-CN`).
- `ultra.context.template` / `ultra.context.version` — active template ID and version.
- `ultra.ready()` — MUST be invoked by the template script once DOM rendering is complete; Core then waits for `document.fonts.ready`, image completion, two `requestAnimationFrame` ticks, and captures `png` or `jpeg`.
