---
status: accepted
---

# Embed Pure-Go `moejs` Extension Scripts After AppSettings with Post-Script Invariants

Livery needs Clash Verge Rev / FlClash-compatible JavaScript config transformation (`main(config, profileName)`) scoped either globally (**Global Script**) or per profile (**Profile Script**) for Mihomo profiles, while allowing scripts to override Livery settings (such as `tun.stack`, `dns`, `log-level`, or `mixed-port`) and cleanly revert when disabled. We decided to embed the pure-Go `github.com/MoeForge/moejs` runtime as a synchronous, IO-free sandbox with configurable execution timeout, manage scripts as Livery-owned copies under the data directory, and execute them **after** `AppSettings` are applied to the in-memory Mihomo config while re-enforcing a narrow set of post-script Livery invariants (`external-controller`/`secret`, `tun.enable` privilege gate, `CustomRules`/Tailscale bypass, and `LIVERY-PROBE`).

## Considered Options

- **Run extension scripts before `AppSettings`**: Simpler invariant protection, but prevents scripts from overriding Livery-managed options like `tun.stack`, `tun.mtu`, `log-level`, or `geox-url` without special-case diffing.
- **Unconstrained post-`AppSettings` execution**: Lets scripts rewrite every field freely, but allows community scripts to break Clash API connectivity (`external-controller`/`secret`), enable TUN Mode without Elevated Privileges or the Core Service, wipe out in-app `CustomRules`, or drop the Exit Map's `LIVERY-PROBE`.
- **Live-linked external file paths with file watching**: Supports editing external dotfiles directly, but adds broken-path handling, cross-platform file watching, and save-back conflict complexity. Copy-managed storage with in-app file import keeps ownership simple and self-contained.
- **CGO JavaScript engines (QuickJS / V8 bindings)**: Higher JS ecosystem familiarity, but breaks Livery's `CGO_ENABLED=0` build and cross-compilation pipeline.

## Consequences

- **Split TUN ownership**: When scripts are enabled, Livery still owns `tun.enable` (enforcing Elevated Privileges / Core Service checks), while scripts can freely override `tun.stack`, `tun.mtu`, `dns-hijack`, `route-exclude-address`, and other TUN subfields without mutating `settings.json`. Disabling a script immediately restores user settings.
- **Deterministic precedence**: Mihomo compilation runs in the fixed order `raw profile → per-profile PatchJSON → AppSettings → Global Script → Profile Script → post-script invariants`. `sing-box` compilation skips extension scripts.
- **Effective `mixed-port` sync**: Because a script may override `mixed-port`, System Proxy and Proxy Guard must target the effective compiled mixed port rather than assuming `settings.MixedPort` verbatim.
- **No silent core interruption**: While Mihomo is running, script edits, toggle changes, and profile switches compile and validate before reloading so failures leave the running core intact. When a remote subscription refresh triggers a script failure, Livery keeps the refreshed subscription (preserving updated node addresses), automatically disables the failing script toggle while retaining its source, and reloads the base subscription with an error notification. Cold starts fail fast and keep the core stopped on script errors.
