---
status: accepted
---

# Use a Standalone Rust Windows Core Service to Manage the Proxy Core for TUN Mode

Enabling TUN Mode on Windows requires Administrator privileges to create a Wintun virtual interface and configure system routes; relaunching the entire GUI via UAC conflicted with single-instance locking, required a UAC prompt on every unprivileged launch, and prevented silent login startup. We decided to ship a standalone Rust Windows service (`livery-service.exe`) distributed per architecture through MyGo's `resources/windows-<arch>/` packaging, installed via a one-time UAC prompt into an admin-protected directory (`%ProgramData%\Livery\service\`) and controlled by Livery over an ACL-restricted Windows Named Pipe.

## Considered Options

- **Elevated GUI relaunch via UAC**: Minimal footprint, but requires UAC on every cold launch with TUN Mode enabled, breaks silent start at login, and subjects the elevated GUI to Windows UIPI drag-and-drop restrictions. Removed in favor of the Core Service while still honoring manually elevated launches.
- **Single-binary `--service` mode in `livery.exe`**: Avoids a second build artifact, but keeps the larger desktop executable with UI dependencies as the background service binary.
- **Standalone Go service binary**: Keeps a single toolchain and shared IPC types, but carries a larger binary size and idle resident memory footprint than a minimal Rust service.
- **Admin-only directory isolation for proxy core binaries**: Eliminates local privilege escalation via same-user tampering of `mihomo.exe`/`sing-box.exe`, but requires elevation or service-mediated staging for core downloads and custom binary paths. We chose Named Pipe DACLs, strict fixed argument templates, and executable allowlist validation as a pragmatic balance.

## Consequences

- **Session-bound core lifecycle**: The Core Service idles lightly in the background and runs the proxy core only while Livery holds an active session pipe; if Livery exits or crashes, the service terminates the core's Job Object immediately so no orphan core or stale TUN interface remains.
- **Single clear state model**: When the Core Service is running, Livery routes all managed core launches through it and falls back to Direct Subprocess Mode when uninstalled. Enabling TUN Mode without privileges prompts UAC to install or start the service immediately (canceling leaves TUN Mode off); cold startup resets persisted `TUNEnabled` to `false` with a notification if neither elevation nor a running Core Service is available.
- **OTA update isolation**: `Livery.exe` continues updating in place without UAC under `%LOCALAPPDATA%\Programs\Livery` without colliding with the running service in `%ProgramData%`. Protocol version negotiation keeps compatible services working across app updates and surfaces an on-demand upgrade action in Settings.
- **Build pipeline**: Windows release builds compile `livery-service.exe` for `x86_64-pc-windows-msvc` and `aarch64-pc-windows-msvc` into `resources/windows-{amd64,arm64}/` before invoking `mygo build`.
