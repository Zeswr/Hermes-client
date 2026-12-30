package app.hermes.tv;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Typeface;
import android.graphics.drawable.BitmapDrawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.StateListDrawable;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.VpnService;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.TextUtils;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.net.Inet4Address;
import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

import app.hermes.common.HermesVpnService;
import app.hermes.common.L;
import app.hermes.common.State;
import app.hermes.common.Updater;
import app.hermes.mobile.Listener;
import app.hermes.mobile.Mobile;

/**
 * The one screen, laid out like the Windows app: a connection card with
 * speeds, then the subscriptions and their servers. All logic is in Go
 * (Mobile); this draws its status and passes the remote's clicks on.
 */
public class MainActivity extends Activity implements State.Listener, Listener {
    // the Windows app's palette (internal/gui/frontend/style.css)
    static final int BG = 0xFF070707, SURFACE = 0xFF0C0C0C, SURFACE2 = 0xFF131313, BORDER = 0xFF1F1F1F,
            TEXT = 0xFFE7E5E1, MUTED = 0xFF8A8782, DIM = 0xFF55524E,
            ACCENT = 0xFFF7931A, ACCENT_SOFT = 0xFF1A1208, ACCENT_LINE = 0xFF8C5711, ON_ACCENT = 0xFF120A00,
            GOOD = 0xFF8FBF7A, BAD = 0xFFE5604D;
    private static final int REQ_VPN = 1;

    private final ExecutorService bg = Executors.newSingleThreadExecutor();
    private final Handler main = new Handler(Looper.getMainLooper());
    private View dot;
    private TextView version, state, server, down, up, subsTitle;
    private Button connect, tabServers, tabLogs, tabSettings;
    private LinearLayout list, serversView, logsView, settingsView, updRow;
    private Updater updater;
    private LinearLayout langRow, stackRow;
    private TextView logs;
    private int tab; // 0 servers, 1 logs, 2 settings
    private Button pingLink;
    private int logTick;
    private String focusKey; // the row the remote was on, kept across redraws
    private String lastList = ""; // the servers are redrawn only when they change
    private String lastJson = "";
    private volatile boolean resumed;

    private final Runnable tick = new Runnable() { // speeds; "auto" may move to another server
        @Override
        public void run() {
            refresh();
            if (tab == 1 && logTick++ % 3 == 0) refreshLogs();
            if (resumed) main.postDelayed(this, 1000);
        }
    };

    private void showTab(int which) {
        tab = which;
        int down = which == 1 ? logs.getId() : which == 2 ? langRow.getChildAt(0).getId() : pingLink.getId();
        for (Button b : new Button[]{tabServers, tabLogs, tabSettings}) b.setNextFocusDownId(down);
        serversView.setVisibility(which == 0 ? View.VISIBLE : View.GONE);
        logsView.setVisibility(which == 1 ? View.VISIBLE : View.GONE);
        settingsView.setVisibility(which == 2 ? View.VISIBLE : View.GONE);
        styleTabs();
        if (which == 1) refreshLogs();
    }

    private void refreshLogs() {
        bg.execute(() -> {
            String text = Mobile.logs();
            main.post(() -> logs.setText(text.isEmpty() ? L.t("Пока пусто — ошибок не было.", "Nothing yet: no errors.") : text));
        });
    }

    private Button tab(String label, View.OnClickListener onClick) {
        Button b = new Button(this);
        b.setText(label.toUpperCase(Locale.ROOT));
        styleMono(b, 12, 0.16f);
        b.setPadding(dp(14), dp(8), dp(14), dp(8));
        b.setOnClickListener(onClick);
        return b;
    }

    /** The open tab in orange, the other muted; a frame under the remote. */
    private void styleTabs() {
        Button[] all = {tabServers, tabLogs, tabSettings};
        for (int i = 0; i < all.length; i++) {
            Button b = all[i];
            boolean on = i == tab;
            b.setTextColor(on ? ACCENT : MUTED);
            StateListDrawable s = new StateListDrawable();
            s.addState(new int[]{android.R.attr.state_focused}, box(SURFACE2, ACCENT_LINE, 1, 8));
            s.addState(new int[]{}, box(0, 0, 0, 8));
            b.setBackground(s);
        }
    }

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        try {
            Mobile.setup(getFilesDir().getAbsolutePath());
        } catch (Exception e) {
            State.set(State.FAILED, e.getMessage());
        }
        L.en = "en".equals(Mobile.language());
        ScrollView scroll = new ScrollView(this);
        scroll.setBackgroundColor(BG);
        scroll.setFillViewport(true);
        FrameLayout center = new FrameLayout(this);
        scroll.addView(center);
        LinearLayout col = vertical();
        col.setPadding(dp(8), dp(22), dp(8), dp(24));
        center.addView(col, new FrameLayout.LayoutParams(dp(760), ViewGroup.LayoutParams.WRAP_CONTENT,
                Gravity.CENTER_HORIZONTAL));

        // connection card: ПОДКЛЮЧЕНИЕ … sing-box 1.14.1, then ● state
        LinearLayout card = vertical();
        card.setBackground(box(SURFACE, BORDER, 1, 10));
        card.setPadding(dp(18), dp(14), dp(18), dp(16));
        LinearLayout cardHead = horizontal();
        cardHead.addView(label(L.t("Подключение", "Connection")), new LinearLayout.LayoutParams(0, -2, 1));
        version = mono("", 12, DIM);
        cardHead.addView(version);
        card.addView(cardHead);
        LinearLayout row = horizontal();
        LinearLayout texts = vertical();
        LinearLayout stateLine = horizontal();
        dot = new View(this);
        stateLine.addView(dot, new LinearLayout.LayoutParams(dp(10), dp(10)));
        state = text("", 21, TEXT);
        state.setTypeface(Typeface.DEFAULT_BOLD);
        stateLine.addView(state, beside(dp(10)));
        server = text("", 15, MUTED);
        server.setSingleLine(true);
        server.setEllipsize(TextUtils.TruncateAt.END);
        texts.addView(stateLine);
        texts.addView(server);
        row.addView(texts, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        connect = new Button(this);
        connect.setOnClickListener(v -> toggle());
        styleMono(connect, 14, 0.14f);
        connect.setTypeface(Typeface.create(Typeface.MONOSPACE, Typeface.BOLD));
        connect.setPadding(dp(22), dp(12), dp(22), dp(12));
        card.addView(row, below(dp(6)));

        // ↓ 1.2 МБ/с · ↑ 80 КБ/с, one line (as on Windows)
        LinearLayout speeds = horizontal();
        down = mono("0", 14, TEXT);
        up = mono("0", 14, TEXT);
        speeds.addView(mono("↓ ", 14, MUTED));
        speeds.addView(down);
        speeds.addView(mono("  ·  ", 14, DIM));
        speeds.addView(mono("↑ ", 14, MUTED));
        speeds.addView(up);
        card.addView(speeds, below(dp(8)));
        // at the bottom of the card, full width (as in Mullvad)
        card.addView(connect, below(dp(16)));
        col.addView(card, below(dp(14)));

        // tabs, as on Windows: СЕРВЕРЫ | ЛОГИ
        LinearLayout tabs = horizontal();
        tabServers = tab(L.t("Серверы", "Servers"), v -> showTab(0));
        tabLogs = tab(L.t("Логи", "Logs"), v -> showTab(1));
        tabSettings = tab(L.t("Настройки", "Settings"), v -> showTab(2));
        tabs.addView(tabServers);
        tabs.addView(tabLogs, beside(dp(4)));
        tabs.addView(tabSettings, beside(dp(4)));
        col.addView(tabs, below(dp(16)));
        View rule = new View(this);
        rule.setBackgroundColor(BORDER);
        col.addView(rule, new LinearLayout.LayoutParams(-1, dp(1)));

        // ПОДПИСКИ · 1 · СЕРВЕРЫ · 3             ПРОВЕРИТЬ ПИНГ   ДОБАВИТЬ
        serversView = vertical();
        LinearLayout head = horizontal();
        subsTitle = label("");
        head.addView(subsTitle, new LinearLayout.LayoutParams(0, -2, 1));
        pingLink = link(L.t("Проверить пинг", "Ping"), v -> ping());
        head.addView(pingLink);
        head.addView(link(L.t("Цепочка", "Chain"), v -> chainDialog()), beside(dp(8)));
        head.addView(link(L.t("Добавить", "Add"), v -> addDialog()), beside(dp(8)));
        serversView.addView(head, below(dp(12)));
        list = vertical();
        serversView.addView(list, below(dp(10)));
        col.addView(serversView, below(0));

        // the core's warnings and errors, newest first
        logsView = vertical();
        logsView.setVisibility(View.GONE);
        TextView hint = mono(L.t("Предупреждения и ошибки ядра, новые сверху", "The core's warnings and errors, newest first"), 12, DIM);
        logsView.addView(hint, below(dp(12)));
        logs = mono("", 12, MUTED);
        logs.setBackground(box(SURFACE, BORDER, 1, 10));
        logs.setPadding(dp(14), dp(10), dp(14), dp(10));
        logs.setFocusable(true); // the remote scrolls through it
        logs.setLineSpacing(0, 1.15f);
        logsView.addView(logs, below(dp(8)));
        col.addView(logsView, below(0));

        // settings: language and the TUN stack
        settingsView = vertical();
        settingsView.setVisibility(View.GONE);
        langRow = choices(new String[]{"ru", "en"}, new String[]{"Русский", "English"}, v -> setLanguage((String) v.getTag()));
        settingsView.addView(setting(L.t("Язык", "Language"), null, langRow), below(dp(12)));
        stackRow = choices(new String[]{"mixed", "system", "gvisor"},
                new String[]{L.t("Смешанный", "Mixed"), L.t("Системный", "System"), "gVisor"},
                v -> setStack((String) v.getTag()));
        settingsView.addView(setting(L.t("Сетевой стек", "Network stack"),
                L.t("Как VPN обрабатывает трафик. Менять, только если что-то не работает.",
                        "How the VPN handles traffic. Change only if something doesn't work."), stackRow), below(dp(10)));
        // DNS: the server for sites and the one for the servers' own addresses
        dnsRow = choices(new String[]{"remote", "direct"},
                new String[]{L.t("Для сайтов", "For sites"), L.t("Для адресов серверов", "For server addresses")},
                v -> editDNS((String) v.getTag()));
        markChoices(dnsRow, "");
        LinearLayout dnsBox = setting("DNS", " ", dnsRow);
        dnsHint = (TextView) dnsBox.getChildAt(1);
        settingsView.addView(dnsBox, below(dp(10)));
        // subscriptions: auto-update and how they are downloaded
        subAutoRow = choices(new String[]{"on", "off"}, new String[]{L.t("Вкл", "On"), L.t("Выкл", "Off")}, v -> {
            subAuto = v.getTag().equals("on");
            saveSubs();
        });
        settingsView.addView(setting(L.t("Автообновление подписок", "Subscription auto-update"),
                L.t("Подписки по ссылке скачиваются заново; подключение не прерывается.",
                        "Subscriptions with a link are downloaded again; the connection stays."), subAutoRow), below(dp(10)));
        subHoursRow = choices(new String[]{"1", "3", "6", "12", "24"},
                new String[]{"1" + L.t(" ч", " h"), "3" + L.t(" ч", " h"), "6" + L.t(" ч", " h"), "12" + L.t(" ч", " h"), "24" + L.t(" ч", " h")}, v -> {
                    subHours = Integer.parseInt((String) v.getTag());
                    saveSubs();
                });
        subHoursBox = setting(L.t("Каждые", "Every"), null, subHoursRow);
        settingsView.addView(subHoursBox, below(dp(10)));
        subDirectRow = choices(new String[]{"on", "off"}, new String[]{L.t("Вкл", "On"), L.t("Выкл", "Off")}, v -> {
                    subDirect = v.getTag().equals("off");
                    saveSubs();
                });
        settingsView.addView(setting(L.t("Подписки через VPN", "Subscriptions via VPN"),
                L.t("Выключено — напрямую: для панелей, которые не пускают адреса VPN.",
                        "Off: directly, for panels that refuse VPN addresses."), subDirectRow), below(dp(10)));
        // x-hwid and the device's name for panels
        deviceRow = choices(new String[]{"on", "off", "name", "words", "number"},
                new String[]{L.t("Вкл", "On"), L.t("Выкл", "Off"), L.t("Имя…", "Name…"),
                        L.t("Два слова", "Two words"), L.t("Слово-число", "Word-number")}, v -> {
                    if (v.getTag().equals("name")) editDeviceName();
                    else if (v.getTag().equals("words") || v.getTag().equals("number")) newDeviceName(v.getTag().equals("words"));
                    else saveDevice(v.getTag().equals("on"), deviceModel);
                });
        LinearLayout deviceCard = setting(L.t("Отправлять ID устройства", "Send device ID"), " ", deviceRow);
        deviceHint = (TextView) deviceCard.getChildAt(1);
        settingsView.addView(deviceCard, below(dp(10)));
        ownDeviceRow = choices(new String[]{"on", "off"}, new String[]{L.t("Вкл", "On"), L.t("Выкл", "Off")},
                v -> setOwnDevice(v.getTag().equals("on")));
        ownDeviceCard = setting(L.t("Отдельный ID для каждой подписки", "Separate ID per subscription"),
                L.t("Панели не свяжут подписки по ID и имени. Только для добавленных после включения: остальные сохранят свой ID.",
                        "Panels can't link your subscriptions by the ID and the name. Only for ones added after turning it on: the others keep their ID."), ownDeviceRow);
        settingsView.addView(ownDeviceCard, below(dp(10)));
        // updates from GitHub: the version, a check; found ones are offered
        updater = new Updater(this, "tv");
        updRow = choices(new String[]{"check"}, new String[]{L.t("Проверить", "Check")},
                v -> updater.check(line -> Toast.makeText(this, line, Toast.LENGTH_SHORT).show()));
        markChoices(updRow, "");
        settingsView.addView(setting(L.t("Обновления", "Updates"),
                L.t("Версия ", "Version ") + Updater.version(this), updRow), below(dp(10)));
        col.addView(settingsView, below(0));
        styleTabs();
        // the remote goes button -> tabs -> the open tab's content, whatever
        // the columns: the tabs are on the left, the button on the right
        for (View v : new View[]{connect, tabServers, tabLogs, tabSettings, pingLink, logs}) v.setId(View.generateViewId());
        connect.setNextFocusDownId(tabServers.getId());
        for (Button b : new Button[]{tabServers, tabLogs, tabSettings}) b.setNextFocusUpId(connect.getId());
        pingLink.setNextFocusUpId(tabServers.getId());
        logs.setNextFocusUpId(tabLogs.getId());
        for (LinearLayout r : new LinearLayout[]{langRow, stackRow, dnsRow, subAutoRow, subHoursRow, subDirectRow, deviceRow, ownDeviceRow, updRow}) {
            for (int i = 0; i < r.getChildCount(); i++) r.getChildAt(i).setId(View.generateViewId());
        }
        for (int i = 0; i < langRow.getChildCount(); i++) langRow.getChildAt(i).setNextFocusUpId(tabSettings.getId());
        showTab(0);
        setContentView(scroll);
        styleConnect(false, false);
        connect.requestFocus();

        bg.execute(() -> {
            try {
                Mobile.setup(getFilesDir().getAbsolutePath());
            } catch (Exception e) {
                State.set(State.FAILED, e.getMessage());
            }
            refresh();
            main.post(updater::auto);
        });
    }


    @Override
    protected void onResume() {
        super.onResume();
        resumed = true;
        State.listen(this);
        Mobile.setListener(this);
        main.post(tick);
    }

    @Override
    protected void onPause() {
        resumed = false;
        main.removeCallbacks(tick);
        State.listen(null);
        Mobile.setListener(null);
        super.onPause();
    }

    // Go and the service tell us something changed
    @Override
    public void changed() {
        refresh();
    }

    @Override
    public void onState(int s, String error) {
        refresh();
        if (s == State.FAILED && error != null) Toast.makeText(this, error, Toast.LENGTH_LONG).show();
    }

    private void refresh() {
        bg.execute(() -> {
            String notice = resumed ? Mobile.takeNotice() : "";
            if (!notice.isEmpty()) main.post(() -> Toast.makeText(this, notice, Toast.LENGTH_LONG).show());
            String json = Mobile.status();
            main.post(() -> render(json));
        });
    }

    // ---- drawing ----

    private void render(String json) {
        JSONObject st;
        try {
            st = new JSONObject(json);
        } catch (Exception e) {
            return;
        }
        boolean running = st.optBoolean("running");
        int s = State.get();
        boolean busy = s == State.CONNECTING && !running;
        String selSub = st.optString("sel_sub"), selNode = st.optString("sel_node"), autoNow = st.optString("auto_now");

        // the core the picked server goes through: Xray while it runs, else sing-box
        version.setText(st.optString("xray_version").isEmpty() ? "sing-box " + st.optString("version")
                : "Xray " + st.optString("xray_version"));
        markChoices(langRow, st.optString("language", "ru"));
        markChoices(stackRow, st.optString("stack").isEmpty() ? "mixed" : st.optString("stack"));
        subAuto = st.optBoolean("sub_auto_update", true);
        subHours = st.optInt("sub_minutes", 720) / 60;
        subDirect = st.optBoolean("sub_direct");
        subUA = st.optString("sub_user_agent");
        sendDevice = st.optBoolean("send_device", true);
        deviceModel = st.optString("device_model");
        deviceName = st.optString("device_name");
        markChoices(deviceRow, sendDevice ? "on" : "off");
        markChoices(ownDeviceRow, st.optBoolean("own_device") ? "on" : "off");
        ownDeviceCard.setVisibility(sendDevice ? View.VISIBLE : View.GONE);
        for (int i = 2; i < deviceRow.getChildCount(); i++) deviceRow.getChildAt(i).setVisibility(sendDevice ? View.VISIBLE : View.GONE);
        deviceHint.setText(L.t("Случайный x-hwid, без данных о приставке. Без него панель с лимитом устройств может не отдать подписку.",
                "A random x-hwid, nothing from the box. Panels with a device limit may refuse without it.")
                + (sendDevice ? "\n" + L.t("Имя в панели: ", "Name in the panel: ") + (deviceModel.isEmpty() ? deviceName : deviceModel) : ""));
        remoteDNS = st.optString("remote_dns");
        directDNS = st.optString("direct_dns");
        dnsHint.setText(L.t("Для сайтов (через сервер): ", "For sites (through the server): ")
                + (remoteDNS.isEmpty() ? L.t("по умолчанию, dns.google", "default, dns.google") : remoteDNS) + "\n"
                + L.t("Для адресов серверов (мимо сервера): ", "For server addresses (past the server): ")
                + (directDNS.isEmpty() ? L.t("по умолчанию, системный", "default, the system's") : directDNS));
        markChoices(subAutoRow, subAuto ? "on" : "off");
        markChoices(subHoursRow, String.valueOf(subHours));
        markChoices(subDirectRow, subDirect ? "off" : "on");
        subHoursBox.setVisibility(subAuto ? View.VISIBLE : View.GONE);
        dot.setBackground(circle(running ? ACCENT : s == State.FAILED ? BAD : busy ? ACCENT_LINE : DIM));
        state.setText(busy ? L.t("Подключение…", "Connecting…") : running ? L.t("Подключено", "Connected") : s == State.FAILED ? L.t("Ошибка", "Error") : L.t("Отключено", "Disconnected"));
        String name = selNode.equals("auto") ? (autoNow.isEmpty() ? L.t("Авто", "Auto") : L.t("Авто", "Auto") + " → " + autoNow) : selNode;
        server.setText(name.isEmpty() ? L.t("Сервер не выбран", "No server selected") : name + subName(st, selSub)
                + (running && st.optBoolean("pending_change")
                ? L.t("  ·  изменился в подписке: переподключитесь", "  ·  changed in its subscription: reconnect") : ""));
        styleConnect(running || busy, busy);
        down.setText(speed(st.optLong("down")));
        up.setText(speed(st.optLong("up")));
        for (View v : new View[]{down, up}) v.setAlpha(running ? 1f : 0.45f);

        JSONArray subs = st.optJSONArray("subs");
        int servers = 0;
        for (int i = 0; subs != null && i < subs.length(); i++) {
            JSONArray n = subs.optJSONObject(i).optJSONArray("nodes");
            servers += n == null ? 0 : n.length();
        }
        subsTitle.setText((L.t("Подписки", "Subs") + " · " + (subs == null ? 0 : subs.length()) + " · " + L.t("Серверы", "Servers") + " · " + servers)
                .toUpperCase(Locale.ROOT));

        lastJson = json;
        String key = String.valueOf(subs) + selSub + selNode + autoNow;
        if (key.equals(lastList)) return;
        lastList = key;
        View focused = getCurrentFocus();
        if (focused != null && focused.getTag() instanceof String) focusKey = (String) focused.getTag();
        list.removeAllViews();
        if (subs == null || subs.length() == 0) {
            TextView empty = text(L.t("Подписок пока нет. Нажмите «Добавить» — ссылку можно вставить с телефона.", "No subscriptions yet. Press «Add»: the link can be pasted from a phone."), 15, MUTED);
            empty.setGravity(Gravity.CENTER);
            empty.setPadding(0, dp(30), 0, dp(30));
            list.addView(empty);
            return;
        }
        View restore = null;
        for (int i = 0; i < subs.length(); i++) {
            JSONObject sub = subs.optJSONObject(i);
            String id = sub.optString("id");
            boolean holds = id.equals(selSub);
            LinearLayout block = vertical();
            block.setBackground(box(SURFACE, holds ? 0xFF3A2A14 : BORDER, 1, 10));
            block.setPadding(dp(8), dp(4), dp(8), dp(8));

            boolean open = isOpen(id, holds || subs.length() == 1);
            View h = subHeader(sub, holds, open);
            block.addView(h);
            if (h.getTag().equals(focusKey)) restore = h;
            JSONObject info = sub.optJSONObject("info");
            String support = info == null ? "" : info.optString("support");
            String message = info == null ? "" : info.optString("message");
            if (message.equals(getSharedPreferences("ui", MODE_PRIVATE).getString("message:" + id, ""))) message = "";
            if (!message.isEmpty()) {
                TextView m = text(message, 15, TEXT);
                m.setBackground(box(ACCENT_SOFT, ACCENT_LINE, 1, 10));
                m.setPadding(dp(14), dp(8), dp(14), dp(8));
                block.addView(m, below(dp(4)));
            }
            if (!open) {
                list.addView(block, below(i == 0 ? 0 : dp(10)));
                continue;
            }
            // the links under the name, reached with the remote in order:
            // header -> links -> servers
            LinearLayout tools = horizontal();
            tools.setPadding(dp(22), 0, 0, 0);
            h.setId(View.generateViewId());
            Button first = null;
            if (sub.optBoolean("has_url")) {
                Button r = link(L.t("Обновить", "Refresh"), v -> refreshSub(id));
                r.setTag("refresh:" + id);
                tools.addView(r);
                first = r;
                if (r.getTag().equals(focusKey)) restore = r;
            }
            if (!support.isEmpty()) {
                Button help = link(L.t("Поддержка", "Support"), v -> linkDialog(L.t("Поддержка", "Support"), support));
                help.setTag("support:" + id);
                tools.addView(help, first == null ? beside(0) : beside(dp(8)));
                if (first == null) first = help;
                if (help.getTag().equals(focusKey)) restore = help;
            }
            JSONArray links = info == null ? null : info.optJSONArray("links");
            if (!message.isEmpty() && links != null && links.length() > 0) {
                Button l = link(L.t("Ссылка", "Link"), v -> messageLinks(links));
                l.setTag("link:" + id);
                tools.addView(l, first == null ? beside(0) : beside(dp(8)));
                if (first == null) first = l;
                if (l.getTag().equals(focusKey)) restore = l;
            }
            if (!message.isEmpty()) {
                String shown = message;
                Button x = link(L.t("Скрыть сообщение", "Hide message"), v -> {
                    getSharedPreferences("ui", MODE_PRIVATE).edit().putString("message:" + id, shown).apply();
                    lastList = "";
                    h.requestFocus();
                    if (!lastJson.isEmpty()) render(lastJson);
                });
                x.setTag("message:" + id);
                tools.addView(x, first == null ? beside(0) : beside(dp(8)));
                if (first == null) first = x;
                if (x.getTag().equals(focusKey)) restore = x;
            }
            boolean chains = sub.optBoolean("chains");
            Button del = link(sub.optBoolean("manual") || chains ? L.t("Удалить все", "Delete all") : L.t("Удалить", "Delete"), v -> confirmDelete(sub));
            del.setTextColor(BAD);
            del.setTag("delete:" + id);
            tools.addView(del, first == null ? beside(0) : beside(dp(8)));
            if (first == null) first = del;
            if (del.getTag().equals(focusKey)) restore = del;
            h.setNextFocusDownId(View.generateViewId());
            first.setId(h.getNextFocusDownId());
            for (int k = 0; k < tools.getChildCount(); k++) tools.getChildAt(k).setNextFocusUpId(h.getId());
            if (chains) {
                TextView hint = mono(L.t("удерживайте OK на цепочке: изменить или удалить", "hold OK on a chain: edit or delete"), 11, DIM);
                hint.setPadding(dp(12), 0, 0, 0);
                tools.addView(hint, new LinearLayout.LayoutParams(0, -2, 1));
            }
            block.addView(tools, below(0));
            JSONArray nodes = sub.optJSONArray("nodes");
            if (sub.optBoolean("can_auto")) {
                // the best ping of its servers (which one: in the card and "· auto")
                int best = 0;
                for (int j = 0; nodes != null && j < nodes.length(); j++) {
                    int d = nodes.optJSONObject(j).optInt("delay");
                    if (d > 0 && (best == 0 || d < best)) best = d;
                }
                boolean chosen = holds && selNode.equals("auto");
                View r = nodeRow(id, "auto", L.t("Авто", "Auto"), L.t("самый быстрый", "fastest"), "",
                        best, "", chosen, false, true);
                block.addView(r, below(dp(6)));
                if (r.getTag().equals(focusKey)) restore = r;
            }
            for (int j = 0; nodes != null && j < nodes.length(); j++) {
                JSONObject n = nodes.optJSONObject(j);
                String tag = n.optString("tag");
                boolean chosen = holds && tag.equals(selNode);
                boolean picked = holds && selNode.equals("auto") && tag.equals(autoNow);
                CharSequence label = tag;
                String type = n.optString("type"), country = n.optString("country");
                JSONArray hops = n.optJSONArray("hops");
                if (chains && hops != null) {
                    // a flag before each server, the count before the protocols
                    android.text.SpannableStringBuilder b = new android.text.SpannableStringBuilder();
                    for (int k = 0; k < hops.length(); k++) {
                        JSONObject hp = hops.optJSONObject(k);
                        if (k > 0) b.append(" → ");
                        app.hermes.common.Flags.append(this, b, hp.optString("country"), 16);
                        b.append(hp.optString("tag"));
                    }
                    label = b;
                    type = hops.length() + L.t(" серв. · ", " servers · ") + type;
                    country = "";
                }
                if (!n.optString("refused").isEmpty()) type = L.t("неисправен · ", "broken · ") + type;
                View r = nodeRow(id, tag, label, type + (picked ? L.t(" · авто", " · auto") : ""), "",
                        n.optInt("delay"), country, chosen, picked, false);
                if (chains) {
                    r.setLongClickable(true);
                    r.setOnLongClickListener(v -> {
                        chainMenu(tag, hops);
                        return true;
                    });
                }
                block.addView(r, below(dp(6)));
                if (r.getTag().equals(focusKey)) restore = r;
            }
            list.addView(block, below(i == 0 ? 0 : dp(10)));
        }
        if (restore != null) restore.requestFocus();
    }

    private static String subName(JSONObject st, String subID) {
        JSONArray subs = st.optJSONArray("subs");
        if (subs == null || subs.length() < 2) return "";
        for (int i = 0; i < subs.length(); i++) {
            JSONObject s = subs.optJSONObject(i);
            if (s.optString("id").equals(subID)) return " · " + s.optString("name");
        }
        return "";
    }

    private boolean isOpen(String id, boolean byDefault) {
        return getSharedPreferences("ui", MODE_PRIVATE).getBoolean("open:" + id, byDefault);
    }

    private void setOpen(String id, boolean open) {
        getSharedPreferences("ui", MODE_PRIVATE).edit().putBoolean("open:" + id, open).apply();
        lastList = ""; // redraw now
        if (!lastJson.isEmpty()) render(lastJson);
    }

    private View subHeader(JSONObject sub, boolean holds, boolean open) {
        LinearLayout h = horizontal();
        h.setPadding(dp(10), dp(8), dp(10), dp(6));
        h.setFocusable(true);
        StateListDrawable bgd = new StateListDrawable();
        bgd.addState(new int[]{android.R.attr.state_focused}, box(SURFACE2, ACCENT, 2, 8));
        bgd.addState(new int[]{}, box(0, 0, 0, 8));
        h.setBackground(bgd);
        h.setTag("sub:" + sub.optString("id"));
        TextView chev = mono(open ? "▾" : "▸", 16, ACCENT);
        h.addView(chev, new LinearLayout.LayoutParams(dp(22), -2));
        LinearLayout t = vertical();
        TextView name = text(sub.optString("name"), 17, TEXT);
        name.setTypeface(Typeface.DEFAULT_BOLD);
        t.addView(name);
        TextView meta = mono(subMeta(sub), 12, subWarn(sub) ? BAD : DIM);
        meta.setSingleLine(true);
        meta.setEllipsize(TextUtils.TruncateAt.END);
        t.addView(meta);
        String device = sub.optString("device"); // has an ID of its own
        if (!device.isEmpty()) t.addView(mono(L.t("Устройство: ", "Device: ") + device, 12, DIM));
        h.addView(t, new LinearLayout.LayoutParams(0, -2, 1));
        if (holds) {
            TextView pill = mono(L.t("АКТИВНА", "ACTIVE"), 11, ON_ACCENT);
            pill.setTypeface(Typeface.create(Typeface.MONOSPACE, Typeface.BOLD));
            pill.setLetterSpacing(0.14f);
            pill.setBackground(box(ACCENT, 0, 0, 99));
            pill.setPadding(dp(10), dp(2), dp(10), dp(2));
            h.addView(pill);
        }
        String id = sub.optString("id");
        h.setOnClickListener(v -> setOpen(id, !open));
        return h;
    }

    private String subMeta(JSONObject sub) {
        StringBuilder b = new StringBuilder();
        JSONArray nodes = sub.optJSONArray("nodes");
        b.append(nodes == null ? 0 : nodes.length()).append(L.t(" серв.", " servers"));
        JSONObject info = sub.optJSONObject("info");
        if (info != null) {
            long used = info.optLong("upload") + info.optLong("download"), total = info.optLong("total");
            if (total > 0 && total < 100L * (1L << 40)) b.append(" · ").append(bytes(used)).append(" / ").append(bytes(total));
            else if (used > 0) b.append(" · ").append(bytes(used)).append(" / ∞");
            long expire = info.optLong("expire");
            if (expire > 0) {
                long days = daysLeft(expire);
                String date = new SimpleDateFormat("dd.MM.yyyy", Locale.ROOT).format(new Date(expire * 1000));
                b.append(days <= 0 ? L.t(" · истекла ", " · expired ") + date : L.t(" · до ", " · until ") + date + " (" + days + L.t(" дн.)", " d left)"));
            }
        }
        return b.toString();
    }

    private static boolean subWarn(JSONObject sub) {
        JSONObject info = sub.optJSONObject("info");
        if (info == null) return false;
        long used = info.optLong("upload") + info.optLong("download"), total = info.optLong("total");
        boolean traffic = total > 0 && total < 100L * (1L << 40) && used >= total * 0.9;
        long expire = info.optLong("expire");
        return traffic || (expire > 0 && daysLeft(expire) < 3);
    }

    private static long daysLeft(long expire) {
        return (long) Math.ceil((expire * 1000.0 - System.currentTimeMillis()) / 86400000.0);
    }

    private View nodeRow(String subID, String tag, CharSequence name, String type, String right, int delay,
                         String country, boolean chosen, boolean autoPick, boolean autoRow) {
        LinearLayout row = horizontal();
        row.setPadding(dp(14), dp(11), dp(14), dp(11));
        row.setFocusable(true);
        int line = chosen || autoPick ? ACCENT_LINE : BORDER;
        StateListDrawable s = new StateListDrawable();
        s.addState(new int[]{android.R.attr.state_focused}, box(chosen ? ACCENT_SOFT : BG, ACCENT, 2, 10));
        s.addState(new int[]{}, box(chosen ? ACCENT_SOFT : BG, line, 1, 10));
        row.setBackground(s);
        row.setTag("node:" + subID + "\u0000" + tag);

        TextView n = text("", 16, autoRow ? ACCENT : TEXT);
        n.setText(app.hermes.common.Flags.with(this, country, name, 16));
        n.setTypeface(Typeface.DEFAULT_BOLD);
        n.setSingleLine(true);
        n.setEllipsize(TextUtils.TruncateAt.END);
        row.addView(n, new LinearLayout.LayoutParams(0, -2, 1));
        TextView t = mono(type.toUpperCase(Locale.ROOT), 11, MUTED);
        t.setLetterSpacing(0.1f);
        row.addView(t, beside(dp(12)));
        TextView d = mono(right, 13, DIM);
        if (right.isEmpty() && delay > 0) {
            d.setText(delay + L.t(" мс", " ms"));
            d.setTextColor(delay < 100 ? GOOD : delay < 250 ? ACCENT : BAD);
        } else if (right.isEmpty()) {
            d.setText(delay < 0 ? L.t("нет ответа", "no reply") : "—");
            if (delay < 0) d.setTextColor(BAD);
        } else {
            d.setTextColor(ACCENT);
        }
        d.setMinWidth(dp(96));
        d.setGravity(Gravity.END);
        row.addView(d, beside(dp(12)));
        row.setOnClickListener(v -> bg.execute(() -> {
            try {
                Mobile.select(subID, tag);
            } catch (Exception e) {
                toast(e.getMessage());
            }
        }));
        return row;
    }

    // ---- actions ----

    private void toggle() {
        int s = State.get();
        if (s == State.CONNECTING || Mobile.running()) {
            startService(new Intent(this, HermesVpnService.class).setAction(HermesVpnService.ACTION_STOP));
            return;
        }
        Intent ask = VpnService.prepare(this);
        if (ask != null) startActivityForResult(ask, REQ_VPN);
        else start();
    }

    @Override
    protected void onActivityResult(int req, int result, Intent data) {
        if (req == REQ_VPN && result == RESULT_OK) start();
        else if (req == REQ_VPN) State.set(State.FAILED, L.t("Нет разрешения на VPN", "No VPN permission"));
    }

    private void start() {
        startForegroundService(new Intent(this, HermesVpnService.class).setAction(HermesVpnService.ACTION_START));
    }

    private void ping() {
        toast(L.t("Проверяю серверы…", "Testing servers…"));
        bg.execute(() -> {
            try {
                Mobile.ping();
            } catch (Exception e) {
                toast(e.getMessage());
            }
        });
    }

    private void refreshSub(String id) {
        toast(L.t("Обновляю…", "Refreshing…"));
        bg.execute(() -> {
            try {
                Mobile.refreshSubscription(id);
                toast(L.t("Подписка обновлена", "Subscription refreshed"));
            } catch (Exception e) {
                toast(e.getMessage());
            }
        });
    }

    private void confirmDelete(JSONObject sub) {
        new AlertDialog.Builder(this)
                .setTitle(L.t("Удалить «", "Delete «") + sub.optString("name") + "»?")
                .setPositiveButton(L.t("Удалить", "Delete"), (d, w) -> bg.execute(() -> {
                    try {
                        Mobile.deleteSubscription(sub.optString("id"));
                    } catch (Exception e) {
                        toast(e.getMessage());
                    }
                }))
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .show();
    }

    // ---- chains ----

    interface Task {
        void go() throws Exception;
    }

    /** Runs t in the background; ok is shown when it worked (null: nothing). */
    private void run(Task t, String ok) {
        bg.execute(() -> {
            try {
                t.go();
                if (ok != null) toast(ok);
            } catch (Exception e) {
                toast(e.getMessage());
            }
        });
    }

    /** A chain: traffic goes through the servers in order, out of the last one. */
    private void chainDialog() {
        bg.execute(() -> {
            java.util.List<String[]> servers = chainServers();
            main.post(() -> {
                if (servers.size() < 2) {
                    toast(L.t("Для цепочки нужно хотя бы два сервера", "A chain needs at least two servers"));
                    return;
                }
                pickChainHop(servers, new java.util.ArrayList<>());
            });
        });
    }

    /** Asks for the next server of the chain; picked are the ones so far. */
    private void pickChainHop(java.util.List<String[]> servers, java.util.List<String[]> picked) {
        java.util.List<String[]> left = new java.util.ArrayList<>();
        for (String[] sv : servers) if (!picked.contains(sv)) left.add(sv);
        CharSequence[] labels = new CharSequence[left.size()];
        for (int i = 0; i < labels.length; i++) labels[i] = app.hermes.common.Flags.with(this, left.get(i)[3], left.get(i)[2], 16);
        int n = picked.size() + 1;
        String title = n == 1 ? L.t("1. Вход (к нему подключается приставка)", "1. Entry (the box connects to it)")
                : n + ". " + L.t("Дальше через (последний — выход, его адрес видят сайты)",
                "Then through (the last one is the exit, sites see its address)");
        new AlertDialog.Builder(this)
                .setTitle(title)
                .setItems(labels, (d, i) -> {
                    picked.add(left.get(i));
                    if (picked.size() < 2) pickChainHop(servers, picked);
                    else chainMore(servers, picked, null);
                })
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .show();
    }

    /** OK held on a chain: edit or delete it. */
    private void chainMenu(String name, JSONArray hops) {
        new AlertDialog.Builder(this)
                .setTitle(name)
                .setItems(new String[]{L.t("Изменить", "Edit"), L.t("Удалить", "Delete")}, (d, w) -> {
                    if (w == 1) {
                        new AlertDialog.Builder(this)
                                .setTitle(L.t("Удалить цепочку «", "Delete chain «") + name + "»?")
                                .setPositiveButton(L.t("Удалить", "Delete"), (x, y) -> run(() -> Mobile.deleteChain(name), null))
                                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                                .show();
                        return;
                    }
                    bg.execute(() -> {
                        java.util.List<String[]> servers = chainServers();
                        java.util.List<String[]> picked = new java.util.ArrayList<>();
                        for (int i = 0; hops != null && i < hops.length(); i++) {
                            JSONObject hp = hops.optJSONObject(i);
                            for (String[] sv : servers) {
                                if (sv[0].equals(hp.optString("sub")) && sv[1].equals(hp.optString("tag"))) picked.add(sv);
                            }
                        }
                        main.post(() -> chainMore(servers, picked, name));
                    });
                })
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .show();
    }

    /** Servers a chain can use: sub id, tag, label with the protocol, country. */
    private java.util.List<String[]> chainServers() {
        java.util.List<String[]> servers = new java.util.ArrayList<>();
        try {
            JSONArray subs = new JSONObject(Mobile.status()).optJSONArray("subs");
            for (int i = 0; subs != null && i < subs.length(); i++) {
                JSONObject sub = subs.optJSONObject(i);
                if (sub.optBoolean("chains")) continue;
                JSONArray nodes = sub.optJSONArray("nodes");
                for (int j = 0; nodes != null && j < nodes.length(); j++) {
                    JSONObject n = nodes.optJSONObject(j);
                    String tag = n.optString("tag");
                    servers.add(new String[]{sub.optString("id"), tag,
                            tag + " (" + n.optString("type") + ")  ·  " + sub.optString("name"), n.optString("country")});
                }
            }
        } catch (Exception ignored) {
        }
        return servers;
    }

    /**
     * The chain so far: pick a server to replace or remove it, add one more,
     * create it (editing: save it under the old name).
     */
    private void chainMore(java.util.List<String[]> servers, java.util.List<String[]> picked, String editing) {
        CharSequence[] items = new CharSequence[picked.size()];
        for (int i = 0; i < items.length; i++) {
            String role = i == 0 ? L.t("вход", "entry") : i == items.length - 1 ? L.t("выход", "exit") : "";
            android.text.SpannableStringBuilder b = new android.text.SpannableStringBuilder((i + 1) + ". ");
            app.hermes.common.Flags.append(this, b, picked.get(i)[3], 16);
            items[i] = b.append(picked.get(i)[2]).append(role.isEmpty() ? "" : "  — " + role);
        }
        AlertDialog.Builder b = new AlertDialog.Builder(this)
                .setTitle(L.t("Цепочка (выберите сервер, чтобы заменить или убрать)", "Chain (pick a server to replace or remove it)"))
                .setItems(items, (d, i) -> hopMenu(servers, picked, i, editing))
                .setPositiveButton(editing == null ? L.t("Создать", "Create") : L.t("Сохранить", "Save"), (d, w) -> {
                    JSONArray hops = new JSONArray();
                    try {
                        for (String[] sv : picked) hops.put(new JSONObject().put("sub", sv[0]).put("tag", sv[1]));
                    } catch (Exception ignored) {
                    }
                    if (editing == null) run(() -> Mobile.addChain(hops.toString()), L.t("Цепочка добавлена", "Chain added"));
                    else run(() -> Mobile.editChain(editing, hops.toString()), L.t("Цепочка изменена", "Chain changed"));
                })
                .setNegativeButton(L.t("Отмена", "Cancel"), null);
        if (picked.size() < servers.size()) {
            b.setNeutralButton(L.t("+ Сервер", "+ Server"), (d, w) -> pickServer(servers, picked, picked.size(), null, editing));
        }
        b.show();
    }

    /** A server of the chain picked: replace or remove it. */
    private void hopMenu(java.util.List<String[]> servers, java.util.List<String[]> picked, int i, String editing) {
        java.util.List<String> acts = new java.util.ArrayList<>();
        acts.add(L.t("Заменить", "Replace"));
        if (picked.size() > 2) acts.add(L.t("Убрать из цепочки", "Remove from the chain"));
        new AlertDialog.Builder(this)
                .setTitle(picked.get(i)[1])
                .setItems(acts.toArray(new String[0]), (d, w) -> {
                    if (w == 0) {
                        pickServer(servers, picked, i, picked.remove(i), editing);
                    } else {
                        picked.remove(i);
                        chainMore(servers, picked, editing);
                    }
                })
                .setNegativeButton(L.t("Назад", "Back"), (d, w) -> chainMore(servers, picked, editing))
                .show();
    }

    /** Picks a server not in the chain yet and puts it at position at (back: restore goes back there). */
    private void pickServer(java.util.List<String[]> servers, java.util.List<String[]> picked, int at,
                            String[] restore, String editing) {
        java.util.List<String[]> left = new java.util.ArrayList<>();
        for (String[] sv : servers) if (!picked.contains(sv)) left.add(sv);
        CharSequence[] labels = new CharSequence[left.size()];
        for (int i = 0; i < labels.length; i++) labels[i] = app.hermes.common.Flags.with(this, left.get(i)[3], left.get(i)[2], 16);
        new AlertDialog.Builder(this)
                .setTitle((at + 1) + ". " + L.t("Сервер", "Server"))
                .setItems(labels, (d, i) -> {
                    picked.add(at, left.get(i));
                    chainMore(servers, picked, editing);
                })
                .setNegativeButton(L.t("Назад", "Back"), (d, w) -> {
                    if (restore != null) picked.add(at, restore);
                    chainMore(servers, picked, editing);
                })
                .show();
    }

    /** The links of the service's message: the only one, or a choice. */
    private void messageLinks(JSONArray links) {
        String title = L.t("Ссылка", "Link");
        if (links.length() == 1) {
            linkDialog(title, links.optString(0));
            return;
        }
        String[] items = new String[links.length()];
        for (int i = 0; i < items.length; i++) items[i] = links.optString(i);
        new AlertDialog.Builder(this).setTitle(title).setItems(items, (d, i) -> linkDialog(title, items[i])).show();
    }

    /** A link as a QR code: a TV box rarely has a browser. */
    private void linkDialog(String title, String link) {
        LinearLayout box = vertical();
        box.setGravity(Gravity.CENTER_HORIZONTAL);
        box.setPadding(dp(24), dp(16), dp(24), dp(8));
        ImageView qr = new ImageView(this);
        box.addView(qr, new LinearLayout.LayoutParams(dp(220), dp(220)));
        TextView url = mono(link, 16, TEXT);
        url.setGravity(Gravity.CENTER);
        url.setPadding(0, dp(12), 0, dp(4));
        box.addView(url);
        TextView hint = text(L.t("Отсканируйте телефоном.", "Scan with a phone."), 14, MUTED);
        hint.setGravity(Gravity.CENTER);
        box.addView(hint);
        new AlertDialog.Builder(this)
                .setTitle(title)
                .setView(box)
                .setPositiveButton(L.t("Готово", "Done"), null)
                .show();
        bg.execute(() -> {
            try {
                byte[] png = Mobile.qr(link);
                Bitmap bmp = BitmapFactory.decodeByteArray(png, 0, png.length);
                main.post(() -> {
                    BitmapDrawable bd = new BitmapDrawable(getResources(), bmp);
                    bd.setFilterBitmap(false); // sharp modules when scaled up
                    qr.setImageDrawable(bd);
                });
            } catch (Exception e) {
                toast(e.getMessage());
            }
        });
    }

    /** QR code and address of the page where a phone or computer pastes the link. */
    private void addDialog() {
        LinearLayout box = vertical();
        box.setGravity(Gravity.CENTER_HORIZONTAL);
        box.setPadding(dp(24), dp(16), dp(24), dp(8));
        ImageView qr = new ImageView(this);
        box.addView(qr, new LinearLayout.LayoutParams(dp(220), dp(220)));
        TextView url = mono("…", 18, TEXT);
        url.setGravity(Gravity.CENTER);
        url.setPadding(0, dp(12), 0, dp(4));
        box.addView(url);
        TextView hint = text(L.t("Отсканируйте телефоном или откройте адрес на компьютере в той же сети "
                + "и вставьте ссылку на подписку или сервер.",
                "Scan with a phone or open the address on a computer in the same network "
                + "and paste a subscription or server link."), 14, MUTED);
        hint.setGravity(Gravity.CENTER);
        box.addView(hint);
        // Android lets an app into the home network only with this permission
        TextView chrome = text(L.t("Не открывается в Chrome? В настройках телефона разрешите Chrome «Устройства поблизости».",
                "Won't open in Chrome? Allow Chrome \"Nearby devices\" in the phone's settings."), 12, MUTED);
        chrome.setGravity(Gravity.CENTER);
        chrome.setAlpha(0.7f);
        chrome.setPadding(0, dp(8), 0, 0);
        box.addView(chrome);

        AlertDialog d = new AlertDialog.Builder(this)
                .setTitle(L.t("Добавить подписку", "Add a subscription"))
                .setView(box)
                .setPositiveButton(L.t("Готово", "Done"), null)
                .create();
        d.setOnDismissListener(x -> bg.execute(Mobile::shareStop));
        d.show();

        String ip = lanAddress();
        bg.execute(() -> {
            try {
                if (ip == null) throw new Exception(L.t("приставка не подключена к домашней сети", "the box is not in a home network"));
                String link = Mobile.shareStart(ip);
                byte[] png = Mobile.qr(link);
                Bitmap bmp = BitmapFactory.decodeByteArray(png, 0, png.length);
                main.post(() -> {
                    BitmapDrawable bd = new BitmapDrawable(getResources(), bmp);
                    bd.setFilterBitmap(false); // sharp modules when scaled up
                    qr.setImageDrawable(bd);
                    url.setText(link.replace("http://", ""));
                });
            } catch (Exception e) {
                main.post(() -> url.setText(e.getMessage()));
            }
        });
    }

    /** The box's IPv4 address in the home network (not the VPN's). */
    private String lanAddress() {
        ConnectivityManager cm = getSystemService(ConnectivityManager.class);
        for (Network net : cm.getAllNetworks()) {
            NetworkCapabilities caps = cm.getNetworkCapabilities(net);
            LinkProperties lp = cm.getLinkProperties(net);
            if (caps == null || lp == null || caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) continue;
            for (LinkAddress la : lp.getLinkAddresses()) {
                if (la.getAddress() instanceof Inet4Address && la.getAddress().isSiteLocalAddress()) {
                    return la.getAddress().getHostAddress();
                }
            }
        }
        return null;
    }

    // ---- settings ----

    private LinearLayout subAutoRow, subHoursRow, subDirectRow, subHoursBox;
    private boolean subAuto = true, subDirect;
    private int subHours = 12;
    private String subUA = ""; // set on the phone or Windows; kept as it is

    private void saveSubs() {
        boolean auto = subAuto, direct = subDirect;
        int minutes = subHours * 60;
        String ua = subUA;
        bg.execute(() -> {
            try {
                Mobile.setSubSettings(auto, minutes, direct, ua);
                toast(L.t("Сохранено", "Saved"));
            } catch (Exception e) {
                toast(e.getMessage());
            }
        });
    }

    private LinearLayout deviceRow, ownDeviceRow, ownDeviceCard;
    private TextView deviceHint;
    private boolean sendDevice = true;
    private String deviceModel = "", deviceName = "";

    private void saveDevice(boolean send, String model) {
        bg.execute(() -> {
            try {
                Mobile.setDevice(send, model);
                toast(L.t("Сохранено", "Saved"));
            } catch (Exception e) {
                toast(e.getMessage());
            }
            refresh();
        });
    }

    private void setOwnDevice(boolean on) {
        bg.execute(() -> {
            try {
                Mobile.setOwnDevice(on);
                toast(L.t("Сохранено", "Saved"));
            } catch (Exception e) {
                toast(e.getMessage());
            }
            refresh();
        });
    }

    /** Another made-up name: "Amber Fox" or "river-54". */
    private void newDeviceName(boolean twoWords) {
        bg.execute(() -> {
            try {
                Mobile.newDeviceName(twoWords);
            } catch (Exception e) {
                toast(e.getMessage());
            }
            refresh();
        });
    }

    private void editDeviceName() {
        android.widget.EditText e = new android.widget.EditText(this);
        e.setSingleLine(true);
        e.setText(deviceModel);
        e.setSelection(e.getText().length());
        e.setHint(deviceName);
        LinearLayout box = vertical();
        box.setPadding(dp(20), dp(8), dp(20), 0);
        box.addView(text(L.t("Латиница, цифры и знаки. Пусто — придуманное.", "Latin letters, digits and signs. Empty: the made-up one."), 13, MUTED));
        box.addView(e, below(dp(8)));
        new AlertDialog.Builder(this)
                .setTitle(L.t("Имя устройства в панели", "Device name in the panel"))
                .setView(box)
                .setPositiveButton(L.t("Сохранить", "Save"), (d, w) -> saveDevice(sendDevice, e.getText().toString()))
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .show();
    }

    private LinearLayout dnsRow;
    private TextView dnsHint;
    private String remoteDNS = "", directDNS = "";

    /** Edits one of the two DNS servers in a dialog (the remote's keyboard). */
    private void editDNS(String which) {
        boolean remote = which.equals("remote");
        android.widget.EditText e = new android.widget.EditText(this);
        e.setSingleLine(true);
        e.setText(remote ? remoteDNS : directDNS);
        e.setSelection(e.getText().length());
        e.setHint(remote ? L.t("пусто: dns.google", "empty: dns.google") : L.t("пусто: системный DNS", "empty: the system's DNS"));
        e.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_VARIATION_URI
                | android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        LinearLayout box = vertical();
        box.setPadding(dp(20), dp(8), dp(20), 0);
        TextView help = text(L.t("IP (9.9.9.9) — обычный DNS · домен (dns.quad9.net) — DNS-over-TLS · https://dns.quad9.net/dns-query — DNS-over-HTTPS. Пусто — по умолчанию.",
                "An IP (9.9.9.9) — plain DNS · a domain (dns.quad9.net) — DNS-over-TLS · https://dns.quad9.net/dns-query — DNS-over-HTTPS. Empty — the default."), 13, MUTED);
        box.addView(help);
        box.addView(e, below(dp(8)));
        new android.app.AlertDialog.Builder(this)
                .setTitle(remote ? L.t("DNS для сайтов", "DNS for sites") : L.t("DNS для адресов серверов", "DNS for server addresses"))
                .setView(box)
                .setPositiveButton(L.t("Сохранить", "Save"), (d, w) -> {
                    String v = e.getText().toString();
                    String r = remote ? v : remoteDNS, dr = remote ? directDNS : v;
                    bg.execute(() -> {
                        try {
                            Mobile.setDNS(r, dr);
                            toast(L.t("DNS сохранён", "DNS saved"));
                        } catch (Exception ex) {
                            toast(ex.getMessage());
                        }
                        refresh();
                    });
                })
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .show();
    }

    private void setLanguage(String lang) {
        bg.execute(() -> {
            try {
                Mobile.setLanguage(lang);
                L.en = "en".equals(lang);
                main.post(this::recreate); // the screen is rebuilt in the new language
            } catch (Exception e) {
                toast(e.getMessage());
            }
        });
    }

    private void setStack(String stack) {
        bg.execute(() -> {
            try {
                Mobile.setStack(stack);
                toast(L.t("Сетевой стек изменён", "Network stack changed"));
            } catch (Exception e) {
                toast(e.getMessage());
            }
        });
    }

    /** A labelled setting with its buttons. */
    private LinearLayout setting(String title, String hint, LinearLayout choices) {
        LinearLayout box = vertical();
        box.setBackground(box(SURFACE, BORDER, 1, 10));
        box.setPadding(dp(18), dp(12), dp(18), dp(14));
        box.addView(label(title));
        if (hint != null) {
            TextView h = text(hint, 13, MUTED);
            box.addView(h, below(dp(4)));
        }
        box.addView(choices, below(dp(10)));
        return box;
    }

    /** A row of buttons; the picked one in orange (see markChoices). */
    private LinearLayout choices(String[] values, String[] labels, View.OnClickListener onClick) {
        LinearLayout row = horizontal();
        for (int i = 0; i < values.length; i++) {
            Button b = new Button(this);
            b.setText(labels[i].toUpperCase(Locale.ROOT));
            styleMono(b, 13, 0.12f);
            b.setPadding(dp(18), dp(8), dp(18), dp(8));
            b.setTag(values[i]);
            b.setOnClickListener(onClick);
            row.addView(b, i == 0 ? beside(0) : beside(dp(8)));
        }
        return row;
    }

    private void markChoices(LinearLayout row, String value) {
        for (int i = 0; i < row.getChildCount(); i++) {
            Button b = (Button) row.getChildAt(i);
            boolean on = b.getTag().equals(value);
            b.setTextColor(on ? ON_ACCENT : TEXT);
            StateListDrawable d = new StateListDrawable();
            d.addState(new int[]{android.R.attr.state_focused}, box(on ? ACCENT : SURFACE2, TEXT, 2, 8));
            d.addState(new int[]{}, box(on ? ACCENT : SURFACE2, BORDER, 1, 8));
            b.setBackground(d);
        }
    }

    // ---- building blocks, after the Windows app's CSS ----

    /** The main button: filled orange to connect, an orange outline to disconnect. */
    private void styleConnect(boolean on, boolean busy) {
        // connect: filled orange; disconnect: red, as in Mullvad
        int fill = on ? 0xFF1C0F0D : ACCENT, line = on ? 0xFF8C3A2F : ACCENT;
        StateListDrawable s = new StateListDrawable();
        s.addState(new int[]{android.R.attr.state_focused}, box(fill, TEXT, 2, 8));
        s.addState(new int[]{}, box(fill, line, 1, 8));
        connect.setBackground(s);
        connect.setTextColor(on ? BAD : ON_ACCENT);
        connect.setText(busy ? "…" : on ? L.t("ОТКЛЮЧИТЬ", "DISCONNECT") : L.t("ПОДКЛЮЧИТЬ", "CONNECT"));
    }

    /** ПРОВЕРИТЬ ПИНГ, ДОБАВИТЬ: orange mono links, framed under the remote. */
    private Button link(String label, View.OnClickListener onClick) {
        Button b = new Button(this);
        b.setText(label.toUpperCase(Locale.ROOT));
        styleMono(b, 12, 0.14f);
        b.setTextColor(ACCENT);
        StateListDrawable s = new StateListDrawable();
        s.addState(new int[]{android.R.attr.state_focused}, box(SURFACE2, ACCENT_LINE, 1, 8));
        s.addState(new int[]{}, box(0, 0, 0, 8));
        b.setBackground(s);
        b.setPadding(dp(12), dp(6), dp(12), dp(6));
        b.setOnClickListener(onClick);
        return b;
    }

    private void styleMono(Button b, int sp, float spacing) {
        b.setAllCaps(false);
        b.setTypeface(Typeface.MONOSPACE);
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        b.setLetterSpacing(spacing);
        b.setMinHeight(0);
        b.setMinimumHeight(0);
        b.setMinWidth(0);
        b.setMinimumWidth(0);
        b.setStateListAnimator(null);
    }

    private static String speed(long bps) {
        return bytes(bps) + L.t("/с", "/s");
    }

    private void toast(String s) {
        // Go's errors start in lower case
        String t = s == null || s.isEmpty() ? s : Character.toUpperCase(s.charAt(0)) + s.substring(1);
        main.post(() -> Toast.makeText(this, t, Toast.LENGTH_SHORT).show());
    }

    static String bytes(long n) {
        String[] u = L.en ? new String[]{"B", "KB", "MB", "GB", "TB"} : new String[]{"Б", "КБ", "МБ", "ГБ", "ТБ"};
        double v = n;
        int i = 0;
        while (v >= 1024 && i < u.length - 1) {
            v /= 1024;
            i++;
        }
        return (i == 0 ? String.valueOf(n) : String.format(Locale.ROOT, v < 10 ? "%.1f" : "%.0f", v)) + " " + u[i];
    }

    private TextView text(String s, int sp, int color) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setTextColor(color);
        return t;
    }

    private TextView mono(String s, int sp, int color) {
        TextView t = text(s, sp, color);
        t.setTypeface(Typeface.MONOSPACE);
        return t;
    }

    /** The small caps labels: ПОДКЛЮЧЕНИЕ, СКАЧИВАНИЕ… */
    private TextView label(String s) {
        TextView t = mono(s.toUpperCase(Locale.ROOT), 11, MUTED);
        t.setLetterSpacing(0.16f);
        return t;
    }

    private GradientDrawable box(int fill, int stroke, int strokeDp, int radiusDp) {
        GradientDrawable d = new GradientDrawable();
        d.setColor(fill);
        d.setCornerRadius(dp(radiusDp));
        if (strokeDp > 0) d.setStroke(dp(strokeDp), stroke);
        return d;
    }

    private GradientDrawable circle(int color) {
        GradientDrawable d = new GradientDrawable();
        d.setShape(GradientDrawable.OVAL);
        d.setColor(color);
        return d;
    }

    private LinearLayout vertical() {
        LinearLayout l = new LinearLayout(this);
        l.setOrientation(LinearLayout.VERTICAL);
        return l;
    }

    private LinearLayout horizontal() {
        LinearLayout l = new LinearLayout(this);
        l.setOrientation(LinearLayout.HORIZONTAL);
        l.setGravity(Gravity.CENTER_VERTICAL);
        return l;
    }

    /** Full width, below the previous view. */
    private LinearLayout.LayoutParams below(int top) {
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        p.topMargin = top;
        return p;
    }

    /** Its own width, right of the previous view. */
    private LinearLayout.LayoutParams beside(int left) {
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        p.leftMargin = left;
        return p;
    }

    private int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }
}
