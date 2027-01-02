---
name: deslopify
description: Run a read-only simplification survey of Livery's Go packages, MyGo UI layer, Windows Core Service, tests, and benchmarks, or implement findings a maintainer selected from a previous round.
---

# Deslopify

## Survey

Default to a read-only survey for simplification requests (including "look for another round") without modifying the working tree or creating report files. When invoked as a pre-commit check per `AGENTS.md`, apply the same read-only lenses to the pending diff (`git diff` / `git diff --cached`), its direct callers, tests, and surrounding invariants before creating a commit. Otherwise inspect the latest upstream `main` commit (fetching when remote access is available) or the caller-specified target, reading the target tree via `git` without switching branches when it differs from the current checkout, and record the exact inspected short SHA. Check recent merges, relevant open PRs, and any review decisions the user supplied before reviving a proposal. Look beyond the last round's packages when the evidence points elsewhere.

Step back from the local history that produced the code and read the codebase as a whole against `AGENTS.md`, `GLOSSARY.md`, and `docs/adr/`. Incremental changes often leave behind patchwork states, redundant glue, or shortsighted abstractions that only look awkward from a global view. Aim for a cleaner mental model and less accidental complexity, matching what "simpler" means to each area's role:

- **Controller, core lifecycle, and OS integration** (`main.go`, `internal/app/`, `internal/core/`, `internal/profile/`, `internal/clashapi/`, `internal/sysproxy/`, `internal/applog/`, `internal/geo/`, `internal/asn/`, `internal/locate/`, `internal/diagnostics/`): tight state ownership, clear UI-thread vs background-I/O boundaries, deterministic cancellation and restart/port-conflict guards, and low resident memory with explicit lazy load/release paths.
- **MyGo 1.0 UI and theming** (`internal/ui/`, `internal/theme/`, `internal/icons/`): views run once and bind changes to signals; shared components (`internal/ui/components/`) unify real intent instead of copy-pasted chrome; minimal reactive rebuilds (`ui.Show`, `ui.For`, `ui.DynamicOn` with small comparable keys) and lean draw/paint paths without per-frame allocations or `LightDark` palette exhaustion.
- **Windows Core Service** (`service/windows/`): minimal privileged surface, explicit IPC protocol framing, clean Win32 handle/pipe ownership, and reliable teardown of the managed `mihomo` subprocess.
- **Tests and benchmarks** (`main_test.go`, `*_test.go`, `internal/ui/bench_test.go`, `internal/geo/bench_test.go`): self-evident assertions, deterministic coordination, strict host port/data isolation, clean signal-hygiene checks in UI tests, and faithful timed workloads in benchmarks.

Both targeted cleanups and deeper redesigns are in scope when they remove real friction or reveal a stronger underlying invariant. Unify code around shared intent rather than superficial likeness, trace each candidate through real callers and observable tests, and skip purely cosmetic churn.

Useful starting lenses (not an exhaustive checklist):

- Look for cleaner state representations, ownership models, or cross-package abstractions that dissolve whole classes of glue code or edge cases, including contract slop at boundaries between `app.App`, `core.Manager`, `profile.Manager`, `clashapi`, and `internal/ui/components`.
- Trace goroutine lifecycles, lock scopes, `UpdateUI` marshaling, context cancellation, restart/port-conflict guards, and lazy-release transitions (`WindowHidden`, switching away from `Logs`/`Rules`/editor modals) so background I/O never races with UI-thread state or leaks streams, timers, or handles.
- Audit MyGo signal wiring (`a.Track()`/`a.Touch()`, `components.Field`/`Mirror`/`Synced`), `ui.For` row models and keys, `ui.DynamicOn` scopes, `Draw` color resolution (`pt.Theme().Resolve(c)` before `Mix`/`Over`), and shared card/input/button containers against `AGENTS.md` and `go tool mygo skills get maintenance`.
- For platform-specific code (`*_windows.go`, `*_darwin.go`, `*_linux.go`, `e2e_desktop_windows.go`) and the privileged Rust Windows Core Service (`service/windows/`), inspect the commit history and `docs/adr/` before simplifying, tracing elevation, Win32 desktop/handle cleanup, UAC, and IPC protocol compatibility so safety guardrails are not removed as boilerplate.
- In unit, UI, and E2E tests and benchmarks, check what fixtures keep alive, verify port/directory isolation (`isolateTestPorts`/`isolateAppTestPorts`/`isolateShellTestPorts`, `LIVERY_DATA_DIR`), check UI signal hygiene (`Untracked()`, `OwnedWrites()`, `StaticEffects()`), and confirm each benchmark or test still exercises the path it claims to cover.

Open the report in the conversation with the inspected short SHA, scope, and any round-specific focus or constraints. Rank the worthwhile findings, separating straightforward internal simplifications from broader architectural or UI-component proposals. For each finding, give the current code and call sites, why the change helps given that code's role (invariants, concurrency, or memory in controller/core; signal, paint, or component simplicity in UI; privileged-surface safety in `service/windows`; or clarity and isolation in tests and benchmarks), the proposed simplification or redesign, any user-visible, config/IPC compatibility, or behavior impact, and the behavior, static check, or test that distinguishes a correct change. Cite exact file paths, line ranges, symbols, and relevant PRs or commits. Surface suspected correctness bugs separately and label what has been verified. An empty or short list is a valid result. End the survey after reporting it.

## Implement selected findings

When the maintainer selects items to implement, carry those items and their review constraints forward. Use one reviewable commit per item by default in `<type>(<scope>): <subject>` format, following `AGENTS.md` (English-only commits, comments, logs, and docs; Chinese only in `a.Tr(zh, en)` UI copy and Chinese UI tests) and terminology in `GLOSSARY.md`. Confirm a suspected bug with a focused regression test before presenting it as a fix, and follow the maintainer's direction on branch or PR layout.

Choose verification matched to the claim at hand:

- Run `go tool mygo vet .` and `CGO_ENABLED=0 go test ./...` (using `-short` only in headless environments without off-screen display support, or `xvfb-run` on Linux per `AGENTS.md`), and run `CGO_ENABLED=0 go test -count=1 .` when changes can affect desktop E2E behavior.
- Run `mygoperf -c=0 ./...` (install with `go install github.com/bihua-university/mygoperf/cmd/mygoperf@latest`) and ensure UI tests remain free of `Untracked()`, `OwnedWrites()`, and `StaticEffects()` regressions.
- Run `go test -race` on touched Go packages when changing concurrency, locking, or goroutine lifecycles (when CGO is available).
- Run `cargo test` and `cargo clippy` in `service/windows/` when changing the Windows Core Service.
- For benchmark or allocation claims (`BenchmarkTick`, `BenchmarkPageSwitch`, `BenchmarkInfer`, `BenchmarkLandDots`, `BenchmarkGazetteerBuild`), compare immediately before and after the relevant commit with the same machine, toolchain, `-benchmem`, and workload.
- For visible UI changes, capture and inspect before/after screenshots (e.g., via `mygo-automation` or hidden-desktop capture).

Record measurements, their limits, and any skipped checks in the summary or PR. Return the commit list, validation results, and any trade-offs for review.
