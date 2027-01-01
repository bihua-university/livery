# Livery

A cross-platform desktop proxy client that manages proxy profiles, proxy core lifecycles, and OS traffic interception.

## Language

**TUN Mode**:
An operating mode in which the proxy core intercepts Layer 3 operating system traffic.
_Avoid_: Virtual NIC (when referring to the mode toggle)

**TUN Interface**:
The OS virtual network interface created dynamically by the proxy core while TUN Mode is active.
_Avoid_: Installing a TUN driver / adapter

**Elevated Privileges**:
Administrator (Windows) or root / `CAP_NET_ADMIN` (Unix) permissions required to create a TUN Interface and modify system routing tables.
_Avoid_: High-privilege mode

**Core Service**:
A standalone, background privileged Windows service responsible for starting, stopping, and cleaning up the proxy core during an active Livery session.
_Avoid_: Helper, daemon

**Service Mode**:
The execution mode in which Livery delegates proxy core management to the installed Core Service, avoiding repeated UAC prompts for TUN Mode and launches.
_Avoid_: Admin relaunch mode

**Direct Subprocess Mode**:
The default execution mode in which Livery spawns and supervises the proxy core as a direct child process, used automatically whenever the Core Service is not installed.
_Avoid_: Direct launch mode

**Global Script**:
A single Livery-managed JavaScript script that applies to every Mihomo profile when enabled.
_Avoid_: Global Mixin, Extend JS, Global Override

**Profile Script**:
An optional, per-profile Livery-managed JavaScript script scoped to a single Mihomo profile when enabled.
_Avoid_: Local Script, Chain Script

**Download Source**:
The single client-wide delivery channel (China mirror or GitHub direct) used when fetching the Mihomo core binary and GeoIP/GeoSite databases.
_Avoid_: Geo source, Core mirror

**Host-Local State**:
Persisted preferences tied to a specific machine, OS registration, or local filesystem path—such as launch at login, Core Service readiness, and custom local paths—that are reconciled against the current host on startup.
_Avoid_: Machine cache, Portable config

**Network Diagnosis**:
The one-click, read-only troubleshooting run on the Diagnose page that checks this device's network and the client itself (core, controller, mixed port, system proxy, DNS, TUN, subscription) and exports a redacted report.
_Avoid_: Egress check, quality check (those measure the selected node's exit)

**Egress Quality Check**:
The Overview's check of the selected node's exit IP, its risk score and the reachability of well-known services through the proxy.
_Avoid_: Diagnosis, network check
