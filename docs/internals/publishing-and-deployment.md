# Publishing and deployment

How builds reach the `dev` and `edge` R2 channels and the releases, what ships, and the
desktop app. Fuller sources: the `publish-release` skill, specs `2026-11-15-edge-channel-design.md`,
`2026-07-22-r2-binary-cdn-design.md`, `2026-12-01-desktop-app-design.md`; guides `docs/desktop.md`
and `docs/run-without-docker.md`.

## Publishing

- `make publish-dev`: the `dev` channel on the private R2 bucket. `dev` and `edge` are R2
  channels only; neither has a docker image.
- **Edge**: every push to `main` that changes the binary runs
  `.github/workflows/publish-edge.yml` (pushes touching only `docs/`, `.claude/` or Markdown
  outside the embedded `prompts/` publish nothing) and moves the `edge` R2 channel;
  production follows `edge`. No tag, no GitHub release. An edge build reports the
  highest published GitHub release as its `VERSION` (`.github/scripts/latest-release.sh`), so
  What's new, the update notice and new-account seeding behave as on that release; only
  `VERSION_REF` (the commit) tells edge builds apart. A release of the newest version
  re-dispatches Publish Edge, so `edge` is always main's head.
- **Releases** (`latest` + `vX.Y.Z`) are cut only by `.github/workflows/publish-release.yml`;
  see the `publish-release` skill. A release from `main` auto-creates `release/vX.Y.Z`;
  hotfixes dispatch from a `release/*` branch copied by hand. `latest` moves only for the
  highest version.
- **R2 (ship)**: the same workflows publish the linux binaries, `deploy/ship/econumo.service`
  and `deploy/ship/econumo.env.example` with [ship](https://github.com/dmtrkzntsv/ship):
  `make ship-dist` stages `dist/ship/` (`SHIP_SKIP_BUILD=1` reuses `release-out/`),
  `make ship-publish VERSION=… CHANNELS=…` publishes. The unit is a TEMPLATE: only ship's
  placeholders (`{{SERVICE}} {{USER}} {{BIN}} {{BIN_DIR}} {{ENV_FILE}} {{DATA_DIR}} {{RUN_DIR}}
  {{UNIT}}`), and no `DynamicUser=`/`StateDirectory=`/`RuntimeDirectory=`. Credentials:
  `SHIP_R2_ENDPOINT`, `SHIP_R2_ACCESS_KEY_ID`, `SHIP_R2_SECRET_ACCESS_KEY`.

## Deployment

- Image `ghcr.io/econumo/econumo`: `:latest` + `:vX.Y.Z`, releases only. `dev` and `edge`
  (main's head, production) exist only as R2 channels. Dockerfile:
  `deployment/docker/Dockerfile`.
- Self-hosting: root `docker-compose.yml` + `.env.example`; Docker-free:
  `docs/run-without-docker.md` (`make release-binaries` builds the same artifacts).
- **Desktop app** (spec `2026-12-01-desktop-app-design.md`, guide `docs/desktop.md`): on first
  launch the window asks local or Econumo Cloud (`app.econumo.com`, no self-hosted servers;
  spec `2026-12-12-desktop-cloud-mode-design.md`; browser sign-in through a loopback listener;
  `pnpm build:desktop` builds the embedded chooser). Local:
  `cmd/desktop` runs the server on `127.0.0.1` in desktop mode inside a native shell: Cocoa/WebKit
  on macOS (`shell_darwin.{go,m}`, the only cgo in the repo), Win32 + WebView2 on Windows
  (`shell_windows.go`, pure Go via `wailsapp/go-webview2`; spec
  `2026-12-05-desktop-windows-design.md`); other platforms build a stub. Mac: `make desktop-mac`
  / `desktop-mac-dmg` on a Mac or the manual `desktop-mac.yml`; Windows: `make desktop-windows`
  (NSIS per-user installer, any OS) or the manual `desktop-windows.yml` (build + smoke on a
  Windows runner). Signing only from env vars and secrets; not attached to releases yet (a manual
  `release_tag` run from `main` can attach them; never R2). Store builds: stamp
  `DESKTOP_CHANNEL` (`direct`|`mas`|`msstore`, never from env; store = no update checks,
  analytics on), `make desktop-mac-store` (pkg), `desktop-windows-exe DESKTOP_CHANNEL=msstore`
  (MSIX). Desktop mode (`config.ApplyDesktopMode`) forces, among others,
  `AllowRegistration=false` and `AutoConnect=true`; users are profiles on one computer (spec
  `2026-12-02-desktop-profiles-design.md`).
