<p align="center"><img src="docs/logo.png" width="128" alt="Hermes"></p>

# Hermes Client

[English](README.md) · **Русский**

Прокси-клиент для Windows, Android и Android TV на ядрах [sing-box](https://github.com/SagerNet/sing-box) и [Xray](https://github.com/XTLS/Xray-core).
Вставьте ссылку на подписку, выберите сервер, подключитесь.

## Возможности

- **Подписки** — ссылки, списки в base64 и JSON sing-box; автообновление; трафик и срок действия от провайдера.
- **Протоколы** — VLESS (Reality, TLS; TCP, WebSocket, gRPC, HTTPUpgrade, HTTP/2, XHTTP через Xray), VMess, Trojan, Shadowsocks, Hysteria2, TUIC, SOCKS.
- **Серверы** — свои серверы, редактирование, цепочки из нескольких серверов, «Авто» выбирает самый быстрый, проверка пинга, флаги стран, перетаскивание.
- **Маршрутизация** — профили с правилами по доменам, IP, портам, программам, папкам и протоколам; списки geosite/geoip и свои списки; импорт и экспорт профилей.
- **Правила для целых папок** (Windows) — одно правило вида `C:\Games\` действует на все программы в этой папке и её подпапках: не нужно перечислять каждый `.exe`.
- **Windows** — весь трафик через TUN с kill switch (если связь оборвётся, ничего не уйдёт мимо), или режим «только прокси» с локальной ссылкой SOCKS5; трей, запуск вместе с Windows, часовой пояс и страна сервера, резервная копия всех настроек. Портативный: всё хранится в папке `data` рядом с `hermes.exe`.
- **Android** — VPN для всех приложений или только для выбранных, постоянный VPN.
- **Android TV** — интерфейс под пульт; подписки добавляются с телефона или ПК: отсканируйте QR-код и вставьте ссылку на открывшейся странице.
- **Обновления** — Hermes сам проверяет новую версию на GitHub. В Windows она ставится в один клик; на телефоне скачивается в браузере; на TV скачивается в папку «Download», откуда её ставит файловый менеджер.
- Русский и английский языки.

## Скачать

Последняя версия — на странице [Releases](../../releases/latest).

| Платформа | Файл | Требования |
|---|---|---|
| Windows | `Hermes-<версия>.zip` | Windows 10/11 x64 |
| Android | `Hermes-Android-<версия>.apk` | Android 8.0+ |
| Android TV | `Hermes-TV-<версия>.apk` | Android TV 8.0+ |

## Установка

### Windows

1. Распакуйте zip в любую папку.
2. Запустите `hermes.exe` и разрешите права администратора — они нужны для TUN.
3. Добавьте ссылку на подписку на вкладке «Серверы» и нажмите «Подключить».

<details>
<summary><sub>Интернет заблокирован после сбоя?</sub></summary>
<sub>Если Hermes аварийно закрылся во время подключения, kill switch намеренно держит интернет заблокированным. Запустите Hermes снова и нажмите «Отключить» (или выполните <code>hermes.exe --unblock</code>).</sub>
</details>

| Серверы | Маршрутизация | Настройки |
|:---:|:---:|:---:|
| <img src="docs/screenshots/pc-servers.png" width="260"> | <img src="docs/screenshots/pc-routing.png" width="260"> | <img src="docs/screenshots/pc-settings.png" width="260"> |

### Android

1. Откройте apk на телефоне и разрешите установку из этого источника. Google Play Защита может предложить сначала проверить приложение, раз оно не из Google Play: согласитесь, после проверки оно установится.
2. Добавьте подписку, нажмите «Подключить» и разрешите запрос VPN.

| Серверы | Маршрутизация |
|:---:|:---:|
| <img src="docs/screenshots/phone-home.png" width="260"> | <img src="docs/screenshots/phone-routing.png" width="260"> |

### Android TV

1. Перенесите apk на приставку любым удобным способом — например, приложением Send Files to TV, флешкой или Downloader — и откройте его.
2. Нажмите «Добавить»: на экране появится QR-код. Откройте его на телефоне или ПК в той же сети и вставьте ссылку на подписку.

<img src="docs/screenshots/tv-home.png" width="800">

## Сборка из исходников

**Windows** — нужен [Go](https://go.dev/dl/) 1.27+. Одна команда; sing-box и Xray при первом запуске скачаются в `bin/` сами:

```
powershell -File build.ps1
```

Результат — `build\release\` и `build\Hermes-<версия>.zip`.

**Android и TV** — нужны Go, [gomobile от SagerNet](https://github.com/SagerNet/gomobile), Android SDK (build-tools 36, platform 36, NDK 28.2) и JDK 17 (заданы `ANDROID_HOME` и `JAVA_HOME`). Из Git Bash:

```
RELEASE=1 APP=phone android/build.sh
RELEASE=1 APP=tv android/build.sh
```

apk появятся в `android/build/`. Первая сборка создаёт ключ подписи; сохраните его: обновление ставится только поверх приложения с тем же ключом.

**Тесты**

```
go test ./...
go test -tags integration ./...    # запускает настоящее ядро на loopback-портах, без TUN
```

## Лицензия

Hermes распространяется по лицензии GNU General Public License v3.0 — см. [LICENSE](LICENSE).

У встроенных компонентов свои лицензии:
- [sing-box](https://github.com/SagerNet/sing-box) — GPL-3.0
- [Xray-core](https://github.com/XTLS/Xray-core) — MPL-2.0
- [country-flag-icons](https://github.com/catamphetamine/country-flag-icons) — MIT

Tor — товарный знак [The Tor Project](https://torproject.org), все права защищены. Hermes не связан с Tor Project, не одобрен и не спонсируется им: приложение лишь помечает серверы с выходом через сеть Tor.
