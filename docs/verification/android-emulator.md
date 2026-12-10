# Android emulator verification

**Where:** Android Emulator 36 with the `android-35;default;x86_64` system image (Android 15),
hardware-accelerated by the Windows Hypervisor Platform (WHPX, `emulator -accel-check`), AVD
`patrik35` (2 GB RAM) — SDK, image and AVD all under the project folder on D:. Control plane and a
kernel-WireGuard node from the Linux lab run in Docker Desktop; the emulator reaches the host as
`10.0.2.2` (API `:18480`, node UDP `:51821`). This is an emulator, not a physical phone.

**How:** `scripts/android-lab.ps1` builds the debug APK with
`-Ppatrik.apiBaseUrl=http://10.0.2.2:18480`, boots the AVD headless, runs
`go test -tags "linuxlab androidlab" -run TestAndroidEmulator ./tests/linuxlab` and shuts the
emulator down. The test drives the real UI through `uiautomator` dumps and `adb input`; VPN
consent and the notification permission are pre-granted (`appops set … ACTIVATE_VPN allow`,
`pm grant … POST_NOTIFICATIONS`) because the consent dialog belongs to the system, not the app.
Every assertion is made on the network side. Evidence: `.cache/linuxlab/<run>/` (screenshots,
`dumpsys connectivity`, ping/DNS output, node transfer counters, logcat on failure).

## Result (run 2026-12-10T08:37Z): PASS, 5/5 steps

| Step | Result |
| --- | --- |
| install_and_launch | APK installed, MainActivity launched, login screen shown |
| sign_in | e-mail + password entered through the UI; home screen with Connect |
| connect_through_node | "Connected" shown; node shows the device's WireGuard handshake (08:39:01Z); Android reports an active VPN network |
| traffic_and_dns_through_tunnel | 3/3 pings to the tunnel gateway 10.64.1.1; `health.patrik.internal` (exists only on the node's in-tunnel resolver) resolved to 10.64.1.1 |
| disconnect | Disconnect tapped; VPN network gone |

![Android emulator connected through the lab node](android-emulator-connected.png)

## Defects found by these runs and fixed

1. **App crash: `NetworkOnMainThreadException`** in `ApiClient.raw` — the response body was read
   on the caller's (main) dispatcher after an asynchronous OkHttp call; whenever a body had not fully
   arrived with the headers, the app crashed ("PATRIK VPN keeps stopping"). The whole exchange now
   runs on `Dispatchers.IO`.
2. **Node agent ignored the port registered in the control plane** — it listened on
   `PATRIK_NODE_WG_PORT` (default 51820) while clients were told the admin-configured port, so any
   node with a non-default port was unreachable (`handshake_timeout`). The agent now listens on the
   registered port and warns when the environment disagrees.

Earlier runs also showed the correct fail-closed behaviour: with the node unreachable the app sent
handshake initiations, never reported Connected, brought the tunnel down and retried
(logcat in `.cache/linuxlab/20261210T081954Z/android-logcat.txt`).

## Not covered yet

Failover between nodes, airplane mode / network change, process death, permission revocation,
reboot restore, expired subscription and invalid configuration handling on the emulator; a CI
emulator job. Lockdown ("Block connections without VPN") is a system setting and was not tested.
