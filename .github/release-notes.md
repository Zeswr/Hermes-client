## Что нового

- **Правило «через сервер или цепочку»** (ПК, Android): сайты из правила идут через выбранный сервер, а остальной трафик через основной. Если этот сервер удалён, правило блокирует трафик, а не пускает его мимо.
- **Свой DNS** (ПК, Android): отдельно для сайтов (через сервер) и для адресов серверов. Поддерживаются обычный DNS, DNS-over-TLS, DNS-over-HTTPS, QUIC, HTTP/3. Настройка попадает в резервную копию.
- **Цепочки на Android TV**: создание, изменение и удаление с пульта.
- **Редактор роутинга** (ПК, Android): изменения применяются только по кнопке «Сохранить», соединение не перезапускается на каждом шаге. Порядок правил меняется перетаскиванием.
- ПК: журнал Hermes на вкладке «Журнал» (без адресов и ключей серверов). Запись в файл `data\hermes.log` включается там же, по умолчанию выключена.
- Исправления и улучшения.

## What's new

- **"Through a server or chain" rule** (PC, Android): the rule's sites go through the chosen server, everything else through the main one. If that server is removed, the rule blocks the traffic instead of letting it bypass.
- **Custom DNS** (PC, Android): one for sites (through the server) and one for server addresses. Supports plain DNS, DNS-over-TLS, DNS-over-HTTPS, QUIC and HTTP/3. Included in backups.
- **Chains on Android TV**: create, edit and delete them with the remote.
- **Routing editor** (PC, Android): changes apply only on "Save", so the connection no longer restarts at every step. Rules are reordered by dragging.
- PC: Hermes' journal in the Logs tab (no server addresses or keys). Writing it to `data\hermes.log` is turned on there, off by default.
- Fixes and improvements.

## Проверка подлинности / Verify

```
gh attestation verify <file> --repo Zeswr/Hermes-client
```
