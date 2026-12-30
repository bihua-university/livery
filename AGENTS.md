# AGENTS.md

Guidance for coding agents working in **Livery** (`github.com/bihua-university/livery`), a cross-platform desktop proxy client (powered by the `mihomo` core) built with Go and [`github.com/egoist/mygo`](https://github.com/egoist/mygo).

## Build, Test & Verification Commands

- **Vet (includes MyGo UI static checks):**
  ```sh
  go tool mygo vet .
  ```
- **Run all tests (unit + real E2E via `mygo/plugins/automation`):**
  ```sh
  CGO_ENABLED=0 go test ./...
  ```
- **Run unit tests only (skip E2E):**
  ```sh
  CGO_ENABLED=0 go test -short ./...
  ```
- **Run locally:**
  ```sh
  go run .
  ```
- **Build desktop binary / installer (`mygo.json` outputs to `build/`):**
  ```sh
  go tool mygo build -platform windows/amd64 -skip-installer
  ```
  Omit `-skip-installer` to also generate platform installers/archives.

Note: `automation_e2e.go` (`//go:build e2e`) enables `github.com/egoist/mygo/plugins/automation` exclusively for `-tags e2e` test builds and is excluded from normal/release builds. E2E launches accept `LIVERY_DATA_DIR` and `MYGO_AUTOMATION` for isolated UI testing. The network diagnosis scenario (`diagnose_test.go`) also passes `LIVERY_E2E_DIAG_PROBES`, `LIVERY_E2E_DIAG_DNS_HOSTS`, `LIVERY_E2E_SYSPROXY_FILE` and `LIVERY_E2E_DIAG_REPORT_DIR` (read only by `internal/app/automation_e2e.go`) so its checks stay on loopback, never read the host's system proxy, and save reports without a native dialog; set `LIVERY_E2E_SCREENSHOT_DIR` to keep its window captures.

On Windows, E2E launches automatically run inside an isolated hidden Win32 desktop (`e2e_desktop_windows.go`) so test windows never appear on or steal focus from the primary screen.

On a Linux desktop, run E2E off-screen so test windows neither disturb the user nor lose focus to them (MyGo treats a blurred, occluded window as hidden, and Livery then releases its live data). GTK must be kept off the session's Wayland socket explicitly:
```sh
rt=$(mktemp -d); chmod 700 "$rt"
env -u WAYLAND_DISPLAY -u DBUS_SESSION_BUS_ADDRESS GDK_BACKEND=x11 XDG_SESSION_TYPE=x11 XDG_RUNTIME_DIR="$rt" \
  dbus-run-session -- xvfb-run -a -s "-screen 0 1920x1080x24" env CGO_ENABLED=0 go test ./...
```

## Architecture & Directory Layout

- `main.go`: App entry point. Sets `debug.SetGCPercent(25)`, acquires single-instance lock, initializes `profile.Manager`, `core.Manager`, `app.App`, and the MyGo OTA updater with its native window (`plugins/updater`), configures main window / system tray / global shortcut (`CmdOrCtrl+Shift+M`), and manages minimize-to-tray behavior.
- `mygo.json`: MyGo app manifest (`name: "Livery"`, `slug: "livery"`, `identifier: "io.github.bihua-university.livery"`, `out: "build"`, signed GitHub OTA `updates`). Signed release uploads (`go tool mygo build -upload`) require `MYGO_UPDATER_PRIVATE_KEY`.
- `internal/app/`: Central controller (`app.go`). Coordinates core lifecycle, Clash API polling, live traffic history, lazy/released state when hidden or switching away from `Logs`/`Rules`/editor modals, and marshals state updates back to the UI thread via `UpdateUI` (`Window.Update`). `uistate.go` bridges its plain fields to MyGo 1.0's signals (see below).
- `internal/core/`: Core subprocess supervisor (`manager.go`, `process_windows.go`, `process_other.go`), core binary downloader (`installer.go`), and GeoIP/GeoSite/ruleset downloader (`geodata.go`).
- `internal/profile/`: Persistent settings & profile storage (`manager.go`), runtime config compiler (`compiler.go`), and subscription/share-link converter (`converter.go`).
- `internal/clashapi/`: REST and streaming client for the local Clash/Mihomo controller API.
- `internal/netdiag/`: One-click network diagnosis (local network, core, controller, mixed port, system proxy vs. expectation, DNS, TUN, subscription reachability). Read-only checks with timeouts, each Pass/Fail/Skip/Unknown with advice; every text passes `Redactor` (subscription URL, tokens, secrets, account name), and exported reports also mask IP addresses unless asked. Driven by `internal/app/netdiag.go`. Distinct from `internal/diagnostics/`, the egress quality check of the selected node.
- `internal/sysproxy/`: Cross-platform OS proxy and bypass configuration (`sysproxy.go`, `sysproxy_windows.go`, `sysproxy_darwin.go`, `sysproxy_linux.go`, `sysproxy_other.go`).
- `internal/applog/`: Disk-backed log ring/store (`store.go`) to keep memory footprint low.
- `internal/model/`: Shared domain structs, enums, and default settings (`types.go`).
- `internal/theme/`, `internal/icons/`: Light/dark color palettes, typography scaling, and vector/tray icons.
- `internal/ui/`: MyGo 1.0 UI layer (retained, signal-based):
  - `shell.go`: Main window frame, sidebar navigation, titlebar, page routing, and the watches that load/release App data for what the window shows.
  - `components/`: Reusable UI primitives (`card.go`, `buttons.go`, `badges.go`, `inputs.go`, `sliding.go`, `settings.go`, `format.go`) and the App-state helpers in `bind.go`.
  - `pages/`: Feature views (`overview.go`, `proxies.go`, `exitmap.go`, `profiles.go`, `connections.go`, `rules.go`, `logs.go`, `diagnose.go`, `settings.go`, `modals.go`).
- `.github/workflows/release.yml`: Tag-triggered (`v*`) release workflow building Windows and Linux artifacts for `amd64` and `arm64`, plus a universal macOS DMG for Apple silicon and Intel Macs. The tag must match `mygo.json`'s `version`.

## MyGo UI & Concurrency Conventions

Livery uses MyGo 1.0 (`github.com/egoist/mygo` v1.0.0-beta). Generic rules are served by the pinned CLI via `go tool mygo skills get maintenance` (read it before major UI edits or `mygo` upgrades); interactive E2E driving instructions are served via `go tool mygo skills get automation` (see `.agents/skills/mygo-skills/SKILL.md`). Views run **once**; what changes is bound to signals.

- **App state bridge:** `app.App` keeps its state in plain fields, written on the main thread. One signal counts their changes (`internal/app/uistate.go`): bindings, memos, `ui.Show`/`ui.For`/`ui.DynamicOn` keys and watches call `a.Track()` (or `pages.live` / `components.Live`) before reading App fields; whatever writes them calls `a.Touch()` afterwards. `UpdateUI` touches after its callback, and view handlers use `a.Act(fn)`. A field read in a view body without a binding never updates.
- **Editing App fields:** widgets take signals. Use `components.Field(a, &a.X)` (signal plus the commit to give `OnChange` first, so later `OnChange` handlers read the new field) or `components.Mirror(a, get)` for a value the App sets itself (a switch whose action may fail). Prefer the helpers (`TextField`, `Checkbox`, `LabeledInput`, `SettingToggleItem`, `SegmentedValue`, `ModalShell`) that wire this.
- **Structure:** use `ui.Show`, `ui.For` (comparable or DeepEqual-able row models keyed by IDs) and `ui.DynamicOn` with a small comparable key; never `ui.Dynamic` over `a.Track()`, which would remake its subtree on every change. The shell remakes the UI when the language changes, so `a.Tr(...)` in a body is fine.
- **Colors and type:** `theme.Colors()` is a `style.LightDark` palette that follows the window's appearance; `theme.TypeScale` sizes are functions bound to the UI font size. In `Draw` callbacks resolve themed colors with `pt.Theme().Resolve(c)` before `Mix`/`Over` (each mix of LightDark colors makes a new pair, and a program has 224); never mix them per frame.
- **Threading & I/O:** keep network calls, subprocess start/stop/restart, and disk I/O off the UI thread; guard against concurrent restarts/port conflicts in `core.Manager` and `app.App`, and publish results via `a.UpdateUI`. Never call `ui.Current()` or set a signal from a goroutine.
- **Verification before finishing:** always run `go tool mygo vet .` and `CGO_ENABLED=0 go test ./...` (or `-short` in headless environments) after code changes. UI tests should end with no `Untracked()`, `OwnedWrites()` or `StaticEffects()` (see `pages/helpers_test.go`), and any unit/UI test simulating `CoreRunning` must isolate `ClashAPIPort`/`MixedPort` from host defaults (`9090`/`7890`) via `isolateAppTestPorts` / `isolateTestPorts` / `isolateShellTestPorts` so `go test` never mutates a live proxy core on the host.

## Language & Commit Conventions

- **English-only repository text:** All Git commit messages (subject, body, and footer in `<type>(<scope>): <subject>` format), code comments, log messages, and tracked documentation (`AGENTS.md`, `GLOSSARY.md`, `docs/adr/`, etc.) MUST be written in **English**.
- **Precedence:** This repository convention overrides any global user/agent preference that defaults commit messages or comments to another language.
- **Chinese allowed only for localized UI:** Only bilingual UI copy (`a.Tr(zh, en)`) and tests asserting Chinese UI strings or node names may contain Chinese text.
