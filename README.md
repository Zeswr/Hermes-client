<p align="center"><img src="docs/logo.png" width="128" alt="Hermes"></p>

# Hermes Client

**English** · [Русский](README.ru.md)

Proxy client for Windows, Android and Android TV built on [sing-box](https://github.com/SagerNet/sing-box) and [Xray](https://github.com/XTLS/Xray-core).
Paste a subscription link, pick a server, connect.

## Features

- **Subscriptions** — share links, base64 lists and sing-box JSON; auto-update; traffic used and expiry from the provider.
- **Protocols** — VLESS (Reality, TLS; TCP, WebSocket, gRPC, HTTPUpgrade, HTTP/2, XHTTP through Xray), VMess, Trojan, Shadowsocks, Hysteria2, TUIC, SOCKS.
- **Servers** — add your own, edit, chain several servers, "Auto" picks the fastest, ping test, country flags, drag to reorder.
- **Routing** — profiles with rules by domain, IP, port, program, folder and protocol; geosite/geoip lists and your own lists; import and export of profiles.
- **Rules for whole folders** (Windows) — one rule like `C:\Games\` covers every program in that folder and its subfolders: no need to list each `.exe`.
- **Windows** — all traffic through TUN with a kill switch (nothing leaks if the connection drops), or a proxy-only mode with a local SOCKS5 link; tray, start with Windows, the server's time zone and country, a backup of all settings. Portable: everything lives in the `data` folder next to `hermes.exe`.
- **Android** — VPN for all apps or only the chosen ones, always-on VPN.
- **Android TV** — remote-friendly interface; subscriptions are added from a phone or PC: scan the QR code and paste the link on the page that opens.
- **Updates** — Hermes checks GitHub for a new version. Windows installs it in one click; the phone downloads it in the browser; the TV downloads it into the Download folder for a file manager to install.
- English and Russian.

## Download

The latest version is on the [Releases](../../releases/latest) page.

| Platform | File | Requirements |
|---|---|---|
| Windows | `Hermes-<version>.zip` | Windows 10/11 x64 |
| Android | `Hermes-Android-<version>.apk` | Android 8.0+ |
| Android TV | `Hermes-TV-<version>.apk` | Android TV 8.0+ |

## Install

### Windows

1. Unpack the zip into any folder.
2. Run `hermes.exe` and allow administrator rights — TUN mode needs them.
3. Add a subscription link on the Servers tab and press Connect.

<details>
<summary><sub>Internet blocked after a crash?</sub></summary>
<sub>If Hermes closed abnormally while connected, the kill switch keeps the internet blocked on purpose. Start Hermes again and press Disconnect (or run <code>hermes.exe --unblock</code>).</sub>
</details>

| Servers | Routing | Settings |
|:---:|:---:|:---:|
| <img src="docs/screenshots/pc-servers.png" width="260"> | <img src="docs/screenshots/pc-routing.png" width="260"> | <img src="docs/screenshots/pc-settings.png" width="260"> |

### Android

1. Open the apk on the phone and allow installing from this source. Google Play Protect may offer to scan the app first, since it isn't from Google Play: agree, and it installs after the check.
2. Add a subscription, press Connect and allow the VPN request.

|                         Servers                         |                          Routing                           |
| :-----------------------------------------------------: | :--------------------------------------------------------: |
| <img src="docs/screenshots/phone-home.png" width="260"> | <img src="docs/screenshots/phone-routing.png" width="260"> |

### Android TV

1. Copy the apk to the TV any way you like — for example with the Send Files to TV app, a USB stick or Downloader — and open it.
2. Press Add: the TV shows a QR code. Open it on a phone or PC on the same network and paste the subscription link.

<img src="docs/screenshots/tv-home.png" width="800">

## Build from source

**Windows** — needs [Go](https://go.dev/dl/) 1.27+. One command; sing-box and Xray are downloaded into `bin/` on the first run:

```
powershell -File build.ps1
```

The result is `build\release\` and `build\Hermes-<version>.zip`.

**Android and TV** — needs Go, [gomobile from SagerNet](https://github.com/SagerNet/gomobile), the Android SDK (build-tools 36, platform 36, NDK 28.2) and JDK 17 (`ANDROID_HOME` and `JAVA_HOME` set). From Git Bash:

```
RELEASE=1 APP=phone android/build.sh
RELEASE=1 APP=tv android/build.sh
```

The apk files appear in `android/build/`. The first build creates a signing key; keep it, updates install only over an app signed with the same key.

**Tests**

```
go test ./...
go test -tags integration ./...    # starts the real core on loopback ports, never TUN
```

## License

Hermes is licensed under the GNU General Public License v3.0 — see [LICENSE](LICENSE).

Bundled and linked components keep their own licenses:
- [sing-box](https://github.com/SagerNet/sing-box) — GPL-3.0
- [Xray-core](https://github.com/XTLS/Xray-core) — MPL-2.0
- [country-flag-icons](https://github.com/catamphetamine/country-flag-icons) — MIT

Tor is a trademark of [The Tor Project](https://torproject.org); all rights reserved. Hermes is not endorsed or sponsored by, or affiliated with, the Tor Project: it only marks the servers whose traffic exits through the Tor network.
