package app.hermes.phone;

import android.content.Intent;
import android.net.Uri;
import android.os.PowerManager;
import android.provider.Settings;
import android.text.TextUtils;
import android.view.View;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.OutputStream;
import java.nio.charset.StandardCharsets;

import app.hermes.common.L;
import app.hermes.common.Updater;
import app.hermes.mobile.Mobile;

import static app.hermes.phone.Ui.*;

/**
 * Three tabs: System (language, the TUN stack, background work, backup, logs and
 * connections), DNS (the servers for sites and for the servers' addresses) and
 * Subscriptions (auto-update, how they are downloaded).
 */
final class SettingsView {
    private final PhoneActivity a;
    private final Ui ui;
    private LinearLayout langRow, stackRow, coreRow, viewRow, conns;
    private LinearLayout tabRow, sysCol, dnsCol, subsCol, subHoursRow;
    private android.widget.EditText dnsRemote, dnsDirect;
    private android.widget.EditText subUA;
    private boolean subAuto = true, subDirect;
    private TextView logs, battery;
    private android.widget.Button batteryButton;
    private String shows = "logs"; // or "conns"
    private int tick;

    SettingsView(PhoneActivity a) {
        this.a = a;
        this.ui = a.ui;
    }

    View view() {
        ScrollView scroll = new ScrollView(a);
        LinearLayout outer = ui.vertical();
        outer.setPadding(ui.dp(14), ui.dp(14), ui.dp(14), ui.dp(20));
        scroll.addView(outer);
        sysCol = ui.vertical();
        dnsCol = ui.vertical();
        subsCol = ui.vertical();
        outer.addView(sysCol);
        outer.addView(dnsCol);
        outer.addView(subsCol);
        tabBar();
        buildDNS();
        buildSubs();
        tab("system");
        LinearLayout col = sysCol;

        langRow = ui.choices(new String[]{"ru", "en"}, new String[]{"Русский", "English"}, v -> {
            String lang = (String) v.getTag();
            a.bg.execute(() -> {
                try {
                    Mobile.setLanguage(lang);
                    L.en = "en".equals(lang);
                    a.main.post(a::recreate);
                } catch (Exception e) {
                    a.toast(e.getMessage());
                }
            });
        });
        col.addView(setting(L.t("Язык", "Language"), null, langRow));

        stackRow = ui.choices(new String[]{"mixed", "system", "gvisor"},
                new String[]{L.t("Смешанный", "Mixed"), L.t("Системный", "System"), "gVisor"},
                v -> a.run(() -> Mobile.setStack((String) v.getTag()), L.t("Сетевой стек изменён", "Network stack changed")));
        col.addView(setting(L.t("Сетевой стек", "Network stack"),
                L.t("Как VPN обрабатывает трафик. Менять, только если что-то не работает.",
                        "How the VPN handles traffic. Change only if something doesn't work."), stackRow), ui.below(ui.dp(10)));

        coreRow = ui.choices(new String[]{"sing-box", "xray"}, new String[]{"sing-box", "Xray"},
                v -> a.run(() -> Mobile.setVLESSCore((String) v.getTag()), L.t("Ядро для VLESS изменено", "Core for VLESS changed")));
        col.addView(setting(L.t("Ядро для VLESS", "Core for VLESS"),
                L.t("XHTTP и VLESS Encryption всегда идут через Xray.",
                        "XHTTP and VLESS Encryption always go through Xray."), coreRow), ui.below(ui.dp(10)));

        // background: battery optimisation and Android's always-on VPN
        LinearLayout bgCard = ui.card();
        bgCard.addView(ui.label(L.t("Работа в фоне", "Background")));
        battery = ui.text("", 13, MUTED);
        bgCard.addView(battery, ui.below(ui.dp(4)));
        batteryButton = ui.secondary(L.t("Не ограничивать", "Don't restrict"), v -> askBattery());
        bgCard.addView(batteryButton, ui.below(ui.dp(8)));
        bgCard.addView(ui.text(L.t("Постоянный VPN: Android сам включает Hermes и может блокировать интернет без VPN. "
                        + "Включается в настройках VPN системы (шестерёнка у Hermes).",
                "Always-on VPN: Android starts Hermes itself and can block the internet without the VPN. "
                        + "Turned on in the system's VPN settings (the gear next to Hermes)."), 13, MUTED), ui.below(ui.dp(14)));
        bgCard.addView(ui.secondary(L.t("Настройки VPN", "VPN settings"),
                v -> a.startActivity(new Intent(Settings.ACTION_VPN_SETTINGS))), ui.below(ui.dp(8)));
        col.addView(bgCard, ui.below(ui.dp(10)));

        // updates from GitHub: the version, a check; found ones are offered
        LinearLayout upd = ui.card();
        upd.addView(ui.label(L.t("Обновления", "Updates")));
        String ver = L.t("Версия ", "Version ") + Updater.version(a);
        TextView updState = ui.text(ver, 13, MUTED);
        upd.addView(updState, ui.below(ui.dp(4)));
        upd.addView(ui.secondary(L.t("Проверить", "Check"),
                v -> a.updater.check(line -> updState.setText(ver + " · " + line))), ui.below(ui.dp(10)));
        col.addView(upd, ui.below(ui.dp(10)));

        // everything in one file, for another phone
        LinearLayout backup = ui.card();
        backup.addView(ui.label(L.t("Перенос настроек", "Backup")));
        backup.addView(ui.text(L.t("Подписки, цепочки, профили, приложения и настройки одним файлом. "
                        + "В нём ссылки на подписки — не отправляйте его другим.",
                "Subscriptions, chains, profiles, apps and settings in one file. "
                        + "It holds the subscription links: don't share it."), 13, MUTED), ui.below(ui.dp(4)));
        LinearLayout brow = ui.horizontal();
        brow.addView(ui.secondary(L.t("Сохранить", "Export"), v -> {
            Intent i = new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                    .setType("application/json").putExtra(Intent.EXTRA_TITLE, "hermes-backup.json");
            a.startActivityForResult(i, PhoneActivity.REQ_EXPORT);
        }));
        brow.addView(ui.secondary(L.t("Загрузить", "Import"), v -> {
            Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
            a.startActivityForResult(i, PhoneActivity.REQ_IMPORT);
        }), ui.beside(ui.dp(8)));
        backup.addView(brow, ui.below(ui.dp(10)));
        col.addView(backup, ui.below(ui.dp(10)));

        // logs | connections
        LinearLayout lh = ui.horizontal();
        viewRow = ui.choices(new String[]{"logs", "conns"},
                new String[]{L.t("Логи", "Logs"), L.t("Подключения", "Connections")}, v -> {
                    shows = (String) v.getTag();
                    show();
                });
        lh.addView(viewRow, ui.fill());
        lh.addView(ui.link(L.t("Обновить", "Refresh"), v -> show()));
        col.addView(lh, ui.below(ui.dp(16)));
        logs = ui.mono("", 11, MUTED);
        logs.setBackground(ui.box(SURFACE, BORDER, 1, 10));
        logs.setPadding(ui.dp(12), ui.dp(10), ui.dp(12), ui.dp(10));
        logs.setTextIsSelectable(true);
        col.addView(logs, ui.below(ui.dp(8)));
        conns = ui.vertical();
        col.addView(conns, ui.below(ui.dp(8)));
        show();
        return scroll;
    }

    /**
     * System | DNS | Subscriptions: a bar like the bottom one, right above it, shown
     * with this page (PhoneActivity puts it there).
     */
    View tabBar() {
        if (tabRow != null) return tabRow;
        tabRow = ui.horizontal();
        tabRow.setBackground(ui.box(BG, BORDER, 1, 0));
        String[][] tabs = {{"system", L.t("Система", "System")}, {"dns", "DNS"}, {"subs", L.t("Подписки", "Subscriptions")}};
        for (String[] tb : tabs) {
            TextView t = ui.mono(tb[1].toUpperCase(java.util.Locale.ROOT), 11, MUTED);
            t.setLetterSpacing(0.1f);
            t.setGravity(android.view.Gravity.CENTER);
            t.setPadding(0, ui.dp(10), 0, ui.dp(10));
            t.setBackground(ui.pressable(ui.box(0, 0, 0, 0)));
            t.setTag(tb[0]);
            t.setOnClickListener(v -> tab((String) v.getTag()));
            tabRow.addView(t, new LinearLayout.LayoutParams(0, -2, 1));
        }
        return tabRow;
    }

    private void tab(String which) {
        for (int i = 0; i < tabRow.getChildCount(); i++) {
            TextView t = (TextView) tabRow.getChildAt(i);
            t.setTextColor(which.equals(t.getTag()) ? ACCENT : MUTED);
        }
        sysCol.setVisibility(which.equals("system") ? View.VISIBLE : View.GONE);
        dnsCol.setVisibility(which.equals("dns") ? View.VISIBLE : View.GONE);
        subsCol.setVisibility(which.equals("subs") ? View.VISIBLE : View.GONE);
    }

    /** The DNS tab: the server for sites and the one for the servers' own addresses. */
    private void buildDNS() {
        LinearLayout remote = ui.card();
        remote.addView(ui.label(L.t("DNS для сайтов", "DNS for sites")));
        remote.addView(ui.text(L.t("Идёт через сервер: провайдер не видит запросы.",
                "Goes through the server: your provider doesn't see the queries."), 13, MUTED), ui.below(ui.dp(4)));
        dnsRemote = dnsInput(L.t("по умолчанию: dns.google (DNS-over-TLS)", "default: dns.google (DNS-over-TLS)"));
        remote.addView(dnsRemote, ui.below(ui.dp(10)));
        dnsCol.addView(remote);

        LinearLayout direct = ui.card();
        direct.addView(ui.label(L.t("DNS для адресов серверов", "DNS for server addresses")));
        direct.addView(ui.text(L.t("Находит адреса самих серверов и сайтов из правил «напрямую»; идёт мимо сервера.",
                "Finds the servers' own addresses and sites of \"direct\" rules; goes past the server."), 13, MUTED), ui.below(ui.dp(4)));
        dnsDirect = dnsInput(L.t("по умолчанию: системный DNS", "default: the system's DNS"));
        direct.addView(dnsDirect, ui.below(ui.dp(10)));
        dnsCol.addView(direct, ui.below(ui.dp(10)));

        dnsCol.addView(ui.text(L.t("IP (9.9.9.9) — обычный DNS · домен (dns.quad9.net) — DNS-over-TLS · https://dns.quad9.net/dns-query — DNS-over-HTTPS · ещё tls://, quic://, h3://, tcp://. Пусто — по умолчанию.",
                "An IP (9.9.9.9) — plain DNS · a domain (dns.quad9.net) — DNS-over-TLS · https://dns.quad9.net/dns-query — DNS-over-HTTPS · also tls://, quic://, h3://, tcp://. Empty — the default."),
                12, MUTED), ui.below(ui.dp(10)));
        dnsCol.addView(ui.primary(L.t("Сохранить", "Save"), v -> {
            String r = dnsRemote.getText().toString(), d = dnsDirect.getText().toString();
            dnsRemote.clearFocus();
            dnsDirect.clearFocus();
            a.run(() -> Mobile.setDNS(r, d), L.t("DNS сохранён", "DNS saved"));
        }), ui.below(ui.dp(12)));
    }

    private android.widget.EditText dnsInput(String hint) {
        android.widget.EditText e = ui.input(hint, false);
        e.setTypeface(android.graphics.Typeface.MONOSPACE);
        e.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_VARIATION_URI
                | android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        return e;
    }

    /** The Subscriptions tab. */
    private void buildSubs() {
        LinearLayout card = ui.card();
        card.addView(ui.label(L.t("Подписки", "Subscriptions")));
        subAutoSw = toggle();
        subAutoSw.setOnCheckedChangeListener((v, on) -> {
            if (on == subAuto) return; // set by render
            subAuto = on;
            saveSubs();
        });
        card.addView(row(L.t("Автообновление", "Auto-update"), subAutoSw), ui.below(ui.dp(8)));

        // every N minutes / hours / days
        subN = ui.input("", false);
        subN.setInputType(android.text.InputType.TYPE_CLASS_NUMBER);
        subN.setGravity(android.view.Gravity.END);
        subN.setMinWidth(ui.dp(56));
        subN.setOnEditorActionListener((v, id, ev) -> {
            saveSubs();
            return false;
        });
        subN.setOnFocusChangeListener((v, has) -> {
            if (!has) saveSubs();
        });
        subUnitBtn = ui.secondary("", v -> pickUnit(v));
        LinearLayout every = ui.horizontal();
        every.setGravity(android.view.Gravity.CENTER_VERTICAL);
        every.addView(subN);
        every.addView(subUnitBtn, ui.beside(ui.dp(6)));
        subHoursRow = row(L.t("Каждые", "Every"), every);
        card.addView(subHoursRow, ui.below(ui.dp(8)));

        subTunnelSw = toggle();
        subTunnelSw.setOnCheckedChangeListener((v, on) -> {
            if (on == !subDirect) return;
            subDirect = !on;
            saveSubs();
        });
        card.addView(row(L.t("Через VPN", "Via VPN"), subTunnelSw), ui.below(ui.dp(8)));

        deviceSw = toggle();
        deviceSw.setOnCheckedChangeListener((v, on) -> {
            if (on != sendDevice) saveDevice(on, deviceModel);
        });
        card.addView(row(L.t("Отправлять ID устройства", "Send device ID"), deviceSw), ui.below(ui.dp(8)));
        card.addView(note(L.t("Случайный x-hwid, без данных о телефоне. Без него панель с лимитом устройств может не отдать подписку.",
                "A random x-hwid, nothing from the phone. Panels with a device limit may refuse without it.")));
        deviceBox = ui.vertical();
        deviceBox.addView(note(L.t("Имя устройства в панели. Пусто — придуманное.", "Device name in the panel. Empty: the made-up one.")));
        LinearLayout name = ui.horizontal();
        deviceName = ui.input("", false);
        name.addView(deviceName, ui.fill());
        name.addView(ui.secondary(L.t("Сохранить", "Save"), v -> saveDevice(sendDevice, deviceName.getText().toString())), ui.beside(ui.dp(8)));
        deviceBox.addView(name, ui.below(ui.dp(4)));
        LinearLayout roll = ui.horizontal();
        roll.setGravity(android.view.Gravity.END);
        roll.addView(ui.link(L.t("Два слова", "Two words"), v -> newName(true)));
        roll.addView(ui.link(L.t("Слово-число", "Word-number"), v -> newName(false)), ui.beside(ui.dp(8)));
        deviceBox.addView(roll, ui.below(0));
        ownDeviceSw = toggle();
        ownDeviceSw.setOnCheckedChangeListener((v, on) -> {
            if (on != ownDevice) a.run(() -> Mobile.setOwnDevice(on), L.t("Сохранено", "Saved"));
        });
        deviceBox.addView(row(L.t("Отдельный ID для каждой подписки", "Separate ID per subscription"), ownDeviceSw), ui.below(ui.dp(8)));
        deviceBox.addView(note(L.t("Панели не свяжут подписки по ID и имени. Только для добавленных после включения: остальные сохранят свой ID.",
                "Panels can't link your subscriptions by the ID and the name. Only for ones added after turning it on: the others keep their ID.")));
        card.addView(deviceBox, ui.below(ui.dp(4)));

        // User-Agent, folded away
        LinearLayout ua = ui.horizontal();
        subUA = ui.input("User-Agent", false);
        ua.addView(subUA, ui.fill());
        ua.addView(ui.secondary(L.t("Сохранить", "Save"), v -> saveSubs()), ui.beside(ui.dp(8)));
        ua.setVisibility(View.GONE);
        android.widget.Button more = ui.link(L.t("Расширенные ▸", "Advanced ▸"), null);
        more.setOnClickListener(v -> {
            boolean open = ua.getVisibility() != View.VISIBLE;
            ua.setVisibility(open ? View.VISIBLE : View.GONE);
            more.setText(open ? L.t("Расширенные ▾", "Advanced ▾") : L.t("Расширенные ▸", "Advanced ▸"));
        });
        card.addView(more, ui.below(ui.dp(4)));
        card.addView(ua);
        subsCol.addView(card);
    }

    private android.widget.Switch deviceSw, ownDeviceSw;
    private boolean ownDevice;
    private android.widget.EditText deviceName;
    private LinearLayout deviceBox;
    private boolean sendDevice = true;
    private String deviceModel = "";

    /** Another made-up name: "Amber Fox" or "river-54". */
    private void newName(boolean twoWords) {
        deviceName.clearFocus(); // to show it
        a.run(() -> Mobile.newDeviceName(twoWords), L.t("Сохранено", "Saved"));
    }

    private void saveDevice(boolean send, String model) {
        a.run(() -> Mobile.setDevice(send, model), L.t("Сохранено", "Saved"));
    }

    private android.widget.Switch subAutoSw, subTunnelSw;
    private android.widget.Button subUnitBtn;
    private android.widget.EditText subN;
    private int subMinutes = 720, subUnit = 60;

    private String unitName(int unit) {
        return unit == 1 ? L.t("минут", "minutes") : unit == 60 ? L.t("часов", "hours") : L.t("дней", "days");
    }

    private void pickUnit(View anchor) {
        android.widget.PopupMenu m = new android.widget.PopupMenu(a, anchor);
        for (int u : new int[]{1, 60, 1440}) m.getMenu().add(0, u, 0, unitName(u));
        m.setOnMenuItemClickListener(item -> {
            subUnit = item.getItemId();
            subUnitBtn.setText(unitName(subUnit) + " ▾");
            saveSubs();
            return true;
        });
        m.show();
    }

    /** A setting's line: its name on the left, its control on the right. */
    private LinearLayout row(String title, View control) {
        LinearLayout r = ui.horizontal();
        r.setGravity(android.view.Gravity.CENTER_VERTICAL);
        r.addView(ui.text(title, 15, TEXT), ui.fill());
        r.addView(control);
        return r;
    }

    private TextView note(String text) {
        TextView t = ui.text(text, 12, MUTED);
        t.setPadding(0, ui.dp(4), 0, 0);
        return t;
    }

    private android.widget.Switch toggle() {
        android.widget.Switch sw = new android.widget.Switch(a);
        int[][] states = {{android.R.attr.state_checked}, {}};
        sw.setThumbTintList(new android.content.res.ColorStateList(states, new int[]{ACCENT, MUTED}));
        sw.setTrackTintList(new android.content.res.ColorStateList(states, new int[]{ACCENT_LINE, BORDER}));
        return sw;
    }

    private void saveSubs() {
        int n;
        try {
            n = Integer.parseInt(subN.getText().toString().trim());
        } catch (NumberFormatException e) {
            n = subMinutes / subUnit;
        }
        int minutes = n * subUnit;
        boolean auto = subAuto, direct = subDirect;
        String ua = subUA.getText().toString();
        if (minutes == subMinutes && auto == lastAuto && direct == lastDirect && ua.equals(lastUA)) return;
        a.run(() -> Mobile.setSubSettings(auto, minutes, direct, ua), L.t("Сохранено", "Saved"));
    }

    private boolean lastAuto = true, lastDirect;
    private String lastUA = "";

    void render(JSONObject st) {
        subAuto = st.optBoolean("sub_auto_update", true);
        subMinutes = st.optInt("sub_minutes", 720);
        subDirect = st.optBoolean("sub_direct");
        lastAuto = subAuto;
        lastDirect = subDirect;
        lastUA = st.optString("sub_user_agent");
        subAutoSw.setChecked(subAuto);
        subTunnelSw.setChecked(!subDirect);
        if (!subN.hasFocus()) {
            subUnit = subMinutes % 1440 == 0 ? 1440 : subMinutes % 60 == 0 ? 60 : 1;
            subN.setText(String.valueOf(subMinutes / subUnit));
            subUnitBtn.setText(unitName(subUnit) + " ▾");
        }
        subHoursRow.setVisibility(subAuto ? View.VISIBLE : View.GONE);
        sendDevice = st.optBoolean("send_device", true);
        deviceModel = st.optString("device_model");
        deviceSw.setChecked(sendDevice);
        ownDevice = st.optBoolean("own_device");
        ownDeviceSw.setChecked(ownDevice);
        deviceBox.setVisibility(sendDevice ? View.VISIBLE : View.GONE);
        deviceName.setHint(st.optString("device_name"));
        if (!deviceName.hasFocus()) deviceName.setText(deviceModel);
        subUA.setHint("User-Agent: " + st.optString("sub_default_ua"));
        if (!subUA.hasFocus()) subUA.setText(st.optString("sub_user_agent"));
        if (!dnsRemote.hasFocus()) dnsRemote.setText(st.optString("remote_dns"));
        if (!dnsDirect.hasFocus()) dnsDirect.setText(st.optString("direct_dns"));
        ui.mark(langRow, st.optString("language", "en"));
        ui.mark(stackRow, st.optString("stack").isEmpty() ? "mixed" : st.optString("stack"));
        ui.mark(coreRow, st.optString("vless_core", "sing-box"));
        boolean free = a.getSystemService(PowerManager.class).isIgnoringBatteryOptimizations(a.getPackageName());
        battery.setText(free ? L.t("Батарея: без ограничений — Android не остановит VPN в фоне.",
                "Battery: unrestricted, Android won't stop the VPN in the background.")
                : L.t("Батарея: оптимизируется — Android может остановить VPN в фоне.",
                "Battery: optimised, Android may stop the VPN in the background."));
        battery.setTextColor(free ? GOOD : ACCENT);
        batteryButton.setVisibility(free ? View.GONE : View.VISIBLE);
        // connections every two seconds while shown
        if (shows.equals("conns") && tick++ % 2 == 0) show();
    }

    private void askBattery() {
        try {
            a.startActivity(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                    Uri.parse("package:" + a.getPackageName())));
        } catch (Exception e) {
            a.startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS));
        }
    }

    private void show() {
        ui.mark(viewRow, shows);
        boolean l = shows.equals("logs");
        logs.setVisibility(l ? View.VISIBLE : View.GONE);
        conns.setVisibility(l ? View.GONE : View.VISIBLE);
        a.bg.execute(() -> {
            String text = l ? Mobile.logs() : Mobile.connections();
            a.main.post(() -> {
                if (l) logs.setText(text.isEmpty() ? L.t("Пока пусто — ошибок не было.", "Nothing yet: no errors.") : text);
                else drawConns(text);
            });
        });
    }

    private void drawConns(String json) {
        conns.removeAllViews();
        JSONArray arr;
        try {
            arr = new JSONArray(json);
        } catch (Exception e) {
            return;
        }
        LinearLayout head = ui.horizontal();
        head.addView(ui.mono(L.t("Открыто: ", "Open: ") + arr.length(), 11, DIM), ui.fill());
        if (arr.length() > 0) {
            android.widget.Button all = ui.link(L.t("Закрыть все", "Close all"),
                    v -> a.run(() -> Mobile.closeConnections(""), null));
            all.setTextColor(BAD);
            head.addView(all);
        }
        conns.addView(head);
        if (arr.length() == 0) {
            conns.addView(ui.text(L.t("Нет подключений (VPN выключен или трафика нет).",
                    "No connections (the VPN is off or idle)."), 13, MUTED), ui.below(ui.dp(6)));
            return;
        }
        for (int i = 0; i < arr.length() && i < 150; i++) {
            JSONObject c = arr.optJSONObject(i);
            LinearLayout row = ui.vertical();
            row.setBackground(ui.box(SURFACE, BORDER, 1, 8));
            row.setPadding(ui.dp(10), ui.dp(6), ui.dp(10), ui.dp(6));
            TextView host = ui.mono(c.optString("host"), 12, TEXT);
            host.setSingleLine(true);
            host.setEllipsize(TextUtils.TruncateAt.MIDDLE);
            row.addView(host);
            String out = c.optString("outbound");
            int color = out.equals("direct") ? GOOD : out.equals("block") ? BAD : ACCENT;
            TextView meta = ui.mono(c.optString("network") + " · " + out
                    + (c.optString("rule").isEmpty() ? "" : " · " + c.optString("rule"))
                    + " · ↓ " + Ui.bytes(c.optLong("down")) + " ↑ " + Ui.bytes(c.optLong("up")), 10, color);
            meta.setSingleLine(true);
            meta.setEllipsize(TextUtils.TruncateAt.END);
            row.addView(meta);
            String id = c.optString("id");
            row.setOnLongClickListener(v -> {
                a.run(() -> Mobile.closeConnections(id), L.t("Закрыто", "Closed"));
                return true;
            });
            conns.addView(row, ui.below(ui.dp(4)));
        }
    }

    /** The file picked for export or import. */
    void onFile(int req, Uri uri) {
        a.bg.execute(() -> {
            try {
                if (req == PhoneActivity.REQ_EXPORT) {
                    try (OutputStream out = a.getContentResolver().openOutputStream(uri, "wt")) {
                        out.write(Mobile.exportAll().getBytes(StandardCharsets.UTF_8));
                    }
                    a.toast(L.t("Сохранено", "Saved"));
                } else {
                    Mobile.importAll(a.readFile(uri));
                    L.en = "en".equals(Mobile.language());
                    a.toast(L.t("Настройки загружены", "Settings imported"));
                    a.main.post(a::recreate);
                }
            } catch (Exception e) {
                a.toast(e.getMessage());
            }
        });
    }

    private LinearLayout setting(String title, String hint, LinearLayout choices) {
        LinearLayout box = ui.card();
        box.addView(ui.label(title));
        box.addView(choices, ui.below(ui.dp(10))); // the setting first, its note under it
        if (hint != null) box.addView(note(hint), ui.below(ui.dp(2)));
        return box;
    }
}
