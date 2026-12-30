## What's new

- **Subscriptions follow the panel to a new address** (PC, Android, TV): when a panel sends the `New-Url` header, Hermes replaces the saved link by itself. The name, the order and the selected server stay.
- **Messages and support from your service** (PC, Android, TV): if the panel sends the `Announce` or `Support-Url` header, its message appears under the subscription (with links), and "Support" leads to the help page (on TV, a QR code). Hermes shows where a link leads and asks before opening it.
- **Device name and ID** (PC, Android, TV): choose the name a panel shows for your device, or use a made-up one like "Amber Fox" or "river-54" (another in one click); nothing is read from the hardware. Sending the ID and the name can be turned off, or each new subscription can get its own.
- **Backup keeps the device ID** (PC, Android): after moving your settings to a new folder or reinstalling, the panel still sees the same device.
- **Server's country** (PC): Windows can take the server's country as its region while connected, for the programs that go by it. Date formats and the language stay. Off by default, next to the time zone.
- Fixes and improvements.

## Что нового

- **Подписка сама переезжает на новый адрес** (ПК, Android, TV): если панель присылает заголовок `New-Url`, Hermes сам заменит сохранённую ссылку. Имя, порядок и выбранный сервер останутся.
- **Сообщения и поддержка от сервиса** (ПК, Android, TV): если панель присылает заголовок `Announce` или `Support-Url`, под подпиской видно сообщение (можно со ссылками), а «Поддержка» ведёт на страницу помощи (на TV — QR-код). Перед открытием ссылки Hermes показывает, куда она ведёт, и спрашивает.
- **Имя и ID устройства** (ПК, Android, TV): можно задать имя, под которым устройство видно в панели, или взять придуманное вроде «Amber Fox» или «river-54» (другое — одним нажатием); данные о железе не читаются. Отправку ID и имени можно выключить или давать каждой новой подписке свои.
- **ID устройства в переносе настроек** (ПК, Android): после переезда в новую папку или переустановки панель видит то же устройство.
- **Страна сервера** (ПК): на время подключения Windows может брать страну сервера как свой регион, для программ, которые её смотрят. Форматы дат и язык не меняются. По умолчанию выключено, настройка рядом с часовым поясом.
- Исправления и улучшения.

## Verify / Проверка подлинности

```
gh attestation verify <file> --repo Zeswr/Hermes-client
```
