# GopherDesk

Go in your browser — the [Yaegi](https://github.com/traefik/yaegi) Go interpreter
compiled to WebAssembly, wrapped in a small PWA. Works offline in Safari on iPad
once it has loaded once.

## How it works

- `main.go` — Go program compiled to `GOOS=js GOARCH=wasm`. It embeds the Yaegi
  interpreter and exposes three functions to JavaScript:
  - `gdEval({code})` → `{success, output}` — run code
  - `gdReset({})` — wipe all interpreter state
  - `gdVersion` — build marker
- `index.html` — the editor UI (dark, single textarea, Run/Reset buttons).
- `sw.js` — service worker that caches everything for offline use.
- `gopherdesk.wasm` — the built interpreter (~40 MB; caches once, then no network).

### Execution model

- **Snippets** (anything that isn't a full program) run in a persistent REPL
  interpreter — variables and imports survive between runs, like a playground.
  `fmt` is pre-imported; other stdlib packages can be imported in a snippet
  (`import "math"` then use `math` in later runs, or both in one snippet).
- **Full programs** (code starting with `package`) run in a fresh interpreter
  each time, like the Go playground — re-running is idempotent.
- Runs time out after 10 seconds (infinite loops won't hang the tab).

### Known limitations (inherent to Yaegi)

- It's an interpreter, not the compiler: some newer language features and
  third-party (non-stdlib) packages won't work.
- Stdlib packages are the ones bundled with Yaegi's `stdlib` — the common ones
  (fmt, math, strings, time, os, ...) are there; obscure ones may be missing.

## Rebuilding the wasm

```sh
GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o gopherdesk.wasm .
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" .
```

## Serving it

Any static file server works, but note: **service workers require a secure
context** (HTTPS, or localhost). To get offline caching on an iPad, host it on
anything with HTTPS (GitHub Pages, Cloudflare Pages, or your own server with a
real cert). Over plain HTTP on a LAN address, the page still runs fine — it just
won't cache for offline use.

## License

GopherDesk's own code is MIT licensed (see `LICENSE`). It bundles
[Yaegi](https://github.com/traefik/yaegi) (Apache 2.0) and the Go standard
library / `wasm_exec.js` (BSD 3-Clause) in the distributed wasm binary — see
`THIRD-PARTY-LICENSES.md` for the full notices.