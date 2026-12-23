## What's new

- **Pinned certificates** (PC, Android, TV): links with `pinSHA256` (Hysteria2) and `pcs` / `vcn` (VLESS) work, so a server with a self-signed certificate can be verified instead of skipping the check with `insecure`.
- **Device ID for subscriptions** (PC, Android, TV): the `x-hwid` header lets panels with a device limit tell your devices apart. It is a random ID made by Hermes; nothing is read from the hardware.
- Fixes and improvements.

## Что нового

- **Закрепление сертификатов** (ПК, Android, TV): работают ссылки с `pinSHA256` (Hysteria2) и `pcs` / `vcn` (VLESS). Сервер с самоподписанным сертификатом теперь можно проверять, а не отключать проверку через `insecure`.
- **ID устройства для подписок** (ПК, Android, TV): по заголовку `x-hwid` панели с лимитом устройств различают ваши устройства. ID случайный, его создаёт Hermes, данные о железе не читаются.
- Исправления и улучшения.

## Verify / Проверка подлинности

```
gh attestation verify <file> --repo Zeswr/Hermes-client
```
