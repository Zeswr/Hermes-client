package app.hermes.phone;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipboardManager;
import android.content.Intent;
import android.graphics.Typeface;
import android.net.Uri;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.PopupMenu;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.InputStream;
import java.nio.charset.StandardCharsets;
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

import static app.hermes.phone.Ui.*;

/**
 * Hermes for phones: tabs at the bottom (home, apps, routing, settings).
 * All logic is in Go (Mobile); the screens draw its state and pass on taps.
 */
public class PhoneActivity extends Activity implements State.Listener, Listener {
    static final int REQ_VPN = 1, REQ_FILE = 2, REQ_PROFILE_FILE = 3, REQ_SCAN = 4, REQ_QR_IMAGE = 5,
            REQ_EXPORT = 6, REQ_IMPORT = 7;

    final ExecutorService bg = Executors.newSingleThreadExecutor();
    final Handler main = new Handler(Looper.getMainLooper());
    Ui ui;

    private FrameLayout content;
    private LinearLayout nav;
    private View subnav;
    private FrameLayout routingPage;
    private LinearLayout routeNav;
    private String routeTab = "profiles";

    /** A bar of words like the bottom one, the open one in orange; picks the first. */
    private LinearLayout subBar(String[][] tabs, java.util.function.Consumer<String> onPick) {
        LinearLayout bar = ui.horizontal();
        bar.setBackground(ui.box(BG, BORDER, 1, 0));
        for (String[] tb : tabs) {
            TextView t = ui.mono(tb[1].toUpperCase(Locale.ROOT), 11, MUTED);
            t.setLetterSpacing(0.1f);
            t.setGravity(Gravity.CENTER);
            t.setPadding(0, ui.dp(10), 0, ui.dp(10));
            t.setBackground(ui.pressable(ui.box(0, 0, 0, 0)));
            t.setTag(tb[0]);
            t.setOnClickListener(v -> {
                for (int i = 0; i < bar.getChildCount(); i++) {
                    TextView o = (TextView) bar.getChildAt(i);
                    o.setTextColor(o == v ? ACCENT : MUTED);
                }
                onPick.accept((String) v.getTag());
            });
            bar.addView(t, new LinearLayout.LayoutParams(0, -2, 1));
        }
        bar.getChildAt(0).performClick();
        return bar;
    }
    private View[] pages;
    private int page;
    private AppsView apps;
    private RoutingView routing;
    private SettingsView settings;
    Updater updater; // SettingsView checks through it

    // home
    private View dot;
    private TextView version, state, server, down, up, subsTitle;
    private LinearLayout pending; // the server in use changed: reconnect
    private Button connect;
    private LinearLayout list;
    private String lastList = "";
    private volatile boolean resumed;

    private final Runnable tick = new Runnable() { // speeds; "auto" may move to another server
        @Override
        public void run() {
            if (page == 0 || page == 2) refresh();
            if (resumed) main.postDelayed(this, 1000);
        }
    };

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        try {
            Mobile.setup(getFilesDir().getAbsolutePath());
            Mobile.ensureProfiles();
        } catch (Exception e) {
            State.set(State.FAILED, e.getMessage());
        }
        L.en = "en".equals(Mobile.language());
        ui = new Ui(this);
        getWindow().setStatusBarColor(BG);
        getWindow().setNavigationBarColor(SURFACE);
        getWindow().setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);

        LinearLayout root = ui.vertical();
        root.setBackgroundColor(BG);
        content = new FrameLayout(this);
        root.addView(content, new LinearLayout.LayoutParams(-1, 0, 1));
        nav = ui.horizontal();
        nav.setBackgroundColor(SURFACE);
        nav.setPadding(0, ui.dp(4), 0, ui.dp(4));
        String[] names = {L.t("Главная", "Home"), L.t("Роутинг", "Routing"), L.t("Настройки", "Settings")};
        for (int i = 0; i < names.length; i++) {
            final int n = i;
            TextView t = ui.mono(names[i].toUpperCase(Locale.ROOT), 11, MUTED);
            t.setLetterSpacing(0.1f);
            t.setGravity(Gravity.CENTER);
            t.setPadding(0, ui.dp(12), 0, ui.dp(12));
            t.setBackground(ui.pressable(ui.box(0, 0, 0, 0)));
            t.setOnClickListener(v -> show(n));
            nav.addView(t, new LinearLayout.LayoutParams(0, -2, 1));
        }
        root.addView(nav, new LinearLayout.LayoutParams(-1, -2));
        setContentView(root);

        apps = new AppsView(this);
        routing = new RoutingView(this);
        updater = new Updater(this, "phone");
        settings = new SettingsView(this);
        // Routing holds the profiles and the apps, switched by a bar above the bottom one
        routingPage = new FrameLayout(this);
        View profilesView = routing.view(), appsView = apps.view();
        routingPage.addView(profilesView);
        routingPage.addView(appsView);
        pages = new View[]{home(), routingPage, settings.view()};
        routeNav = subBar(new String[][]{{"profiles", L.t("Профили", "Profiles")}, {"apps", L.t("Приложения", "Apps")}}, v -> {
            routeTab = v;
            profilesView.setVisibility(v.equals("profiles") ? View.VISIBLE : View.GONE);
            appsView.setVisibility(v.equals("apps") ? View.VISIBLE : View.GONE);
            refresh();
        });
        root.addView(routeNav, root.indexOfChild(nav), new LinearLayout.LayoutParams(-1, -2));
        subnav = settings.tabBar(); // System | DNS | Subscriptions, above the bottom bar
        root.addView(subnav, root.indexOfChild(nav), new LinearLayout.LayoutParams(-1, -2));
        show(0);

        if (Build.VERSION.SDK_INT >= 33) { // the VPN's notification
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 0);
        }
        updater.auto();
    }


    void show(int n) {
        page = n;
        content.removeAllViews();
        content.addView(pages[n], new FrameLayout.LayoutParams(-1, -1));
        subnav.setVisibility(n == 2 ? View.VISIBLE : View.GONE);
        routeNav.setVisibility(n == 1 ? View.VISIBLE : View.GONE);
        for (int i = 0; i < nav.getChildCount(); i++) {
            ((TextView) nav.getChildAt(i)).setTextColor(i == n ? ACCENT : MUTED);
        }
        refresh();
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

    @Override
    public void changed() {
        refresh();
    }

    @Override
    public void onState(int s, String error) {
        refresh();
        if (s == State.FAILED && error != null) Toast.makeText(this, error, Toast.LENGTH_LONG).show();
    }

    void refresh() {
        bg.execute(() -> {
            String notice = resumed ? Mobile.takeNotice() : "";
            if (!notice.isEmpty()) main.post(() -> Toast.makeText(this, notice, Toast.LENGTH_LONG).show());
            String status = Mobile.status();
            String routingJSON = Mobile.routing();
            main.post(() -> {
                try {
                    JSONObject st = new JSONObject(status);
                    JSONObject r = new JSONObject(routingJSON);
                    if (page == 0) renderHome(st, r);
                    else if (page == 1 && routeTab.equals("apps")) apps.render(r);
                    else if (page == 1) routing.render(r, st);
                    else settings.render(st);
                } catch (Exception ignored) {
                }
            });
        });
    }

    void toast(String s) {
        // Go's errors start in lower case
        String t = s == null || s.isEmpty() ? s : Character.toUpperCase(s.charAt(0)) + s.substring(1);
        main.post(() -> Toast.makeText(this, t, Toast.LENGTH_SHORT).show());
    }

    /** Runs a Go call in the background; errors go to a toast. */
    void run(GoCall c, String okMessage) {
        bg.execute(() -> {
            try {
                c.call();
                if (okMessage != null) toast(okMessage);
            } catch (Exception e) {
                toast(e.getMessage());
            }
            refresh();
        });
    }

    interface GoCall {
        void call() throws Exception;
    }

    // ---- home ----

    private View home() {
        LinearLayout page = ui.vertical();
        ScrollView scroll = new ScrollView(this);
        LinearLayout col = ui.vertical();
        col.setPadding(ui.dp(14), ui.dp(14), ui.dp(14), ui.dp(20));
        scroll.addView(col);
        page.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));

        LinearLayout card = ui.card();
        LinearLayout head = ui.horizontal();
        head.addView(ui.label(L.t("Подключение", "Connection")), ui.fill());
        version = ui.mono("", 11, DIM);
        head.addView(version);
        card.addView(head);
        LinearLayout stateLine = ui.horizontal();
        dot = new View(this);
        stateLine.addView(dot, new LinearLayout.LayoutParams(ui.dp(9), ui.dp(9)));
        state = ui.bold("", 20, TEXT);
        stateLine.addView(state, ui.beside(ui.dp(9)));
        card.addView(stateLine, ui.below(ui.dp(8)));
        server = ui.text("", 14, MUTED);
        server.setSingleLine(true);
        server.setEllipsize(TextUtils.TruncateAt.END);
        card.addView(server);
        LinearLayout speeds = ui.horizontal();
        down = ui.mono("0", 13, TEXT);
        up = ui.mono("0", 13, TEXT);
        speeds.addView(ui.mono("↓ ", 13, MUTED));
        speeds.addView(down);
        speeds.addView(ui.mono("  ·  ", 13, DIM));
        speeds.addView(ui.mono("↑ ", 13, MUTED));
        speeds.addView(up);
        card.addView(speeds, ui.below(ui.dp(6)));
        pending = ui.horizontal();
        TextView pt = ui.text(L.t("Текущий сервер изменился в подписке.", "The server in use changed in its subscription."), 13, ACCENT);
        pending.addView(pt, ui.fill());
        pending.addView(ui.link(L.t("Переподключить", "Reconnect"), v -> run(Mobile::reconnect, null)));
        pending.setVisibility(View.GONE);
        card.addView(pending, ui.below(ui.dp(8)));
        col.addView(card);
        // the button stays at the bottom, above the tabs (as in Mullvad)
        connect = ui.primary("", v -> toggle());
        LinearLayout bottom = ui.vertical();
        bottom.setPadding(ui.dp(14), ui.dp(8), ui.dp(14), ui.dp(12));
        bottom.addView(connect, ui.below(0));
        page.addView(bottom, new LinearLayout.LayoutParams(-1, -2));

        LinearLayout listHead = ui.horizontal();
        subsTitle = ui.label("");
        subsTitle.setSingleLine(true);
        listHead.addView(subsTitle, ui.fill());
        listHead.addView(ui.link("+ " + L.t("Добавить", "Add"), v -> addDialog()));
        listHead.addView(ui.link(L.t("Пинг", "Ping"), v -> {
            toast(L.t("Проверяю серверы…", "Testing servers…"));
            run(Mobile::ping, null);
        }));
        col.addView(listHead, ui.below(ui.dp(16)));
        list = ui.vertical();
        col.addView(list, ui.below(ui.dp(6)));
        return page;
    }

    private void renderHome(JSONObject st, JSONObject r) {
        boolean running = st.optBoolean("running");
        int s = State.get();
        boolean busy = s == State.CONNECTING && !running;
        String selSub = st.optString("sel_sub"), selNode = st.optString("sel_node"), autoNow = st.optString("auto_now");

        // the core the picked server goes through: Xray while it runs, else sing-box
        version.setText(st.optString("xray_version").isEmpty() ? "sing-box " + st.optString("version")
                : "Xray " + st.optString("xray_version"));
        dot.setBackground(ui.circle(running ? ACCENT : s == State.FAILED ? BAD : busy ? ACCENT_LINE : DIM));
        state.setText(busy ? L.t("Подключение…", "Connecting…") : running ? L.t("Подключено", "Connected")
                : s == State.FAILED ? L.t("Ошибка", "Error") : L.t("Отключено", "Disconnected"));
        String name = selNode.equals("auto") ? (autoNow.isEmpty() ? L.t("Авто", "Auto") : L.t("Авто", "Auto") + " → " + autoNow) : selNode;
        String profile = activeProfileName(r);
        server.setText((name.isEmpty() ? L.t("Сервер не выбран", "No server selected") : name)
                + (profile.isEmpty() ? "" : " · " + profile));
        pending.setVisibility(running && st.optBoolean("pending_change") ? View.VISIBLE : View.GONE);
        down.setText(Ui.speed(st.optLong("down")));
        up.setText(Ui.speed(st.optLong("up")));
        down.setAlpha(running ? 1f : 0.45f);
        up.setAlpha(running ? 1f : 0.45f);
        boolean on = running || busy;
        connect.setText(busy ? "…" : on ? L.t("ОТКЛЮЧИТЬ", "DISCONNECT") : L.t("ПОДКЛЮЧИТЬ", "CONNECT"));
        connect.setTextColor(on ? BAD : ON_ACCENT);
        connect.setBackground(ui.pressable(on ? ui.box(0xFF1C0F0D, 0xFF8C3A2F, 1, 10) : ui.box(ACCENT, ACCENT, 1, 10)));

        JSONArray subs = st.optJSONArray("subs");
        int servers = 0;
        for (int i = 0; subs != null && i < subs.length(); i++) {
            JSONArray n = subs.optJSONObject(i).optJSONArray("nodes");
            servers += n == null ? 0 : n.length();
        }
        subsTitle.setText((L.t("Подписки", "Subs") + " · " + (subs == null ? 0 : subs.length()) + " · "
                + L.t("Серверы", "Servers") + " · " + servers).toUpperCase(Locale.ROOT));

        String key = String.valueOf(subs) + selSub + selNode + autoNow + L.en;
        if (DragSort.active) return; // redrawn after the drop
        if (key.equals(lastList)) return;
        lastList = key;
        list.removeAllViews();
        if (subs == null || subs.length() == 0) {
            TextView empty = ui.text(L.t("Подписок пока нет. Нажмите «+ Добавить» и вставьте ссылку.",
                    "No subscriptions yet. Tap «+ Add» and paste a link."), 14, MUTED);
            empty.setGravity(Gravity.CENTER);
            empty.setPadding(0, ui.dp(30), 0, ui.dp(30));
            list.addView(empty);
            return;
        }
        // groups move by their header held and dragged
        DragSort groups = new DragSort(list, ids -> run(() -> Mobile.setGroupOrder(new JSONArray(ids).toString()), null));
        for (int i = 0; i < subs.length(); i++) {
            JSONObject sub = subs.optJSONObject(i);
            ViewGroup block = (ViewGroup) subBlock(sub, sub.optString("id").equals(selSub), selNode, autoNow, subs.length());
            list.addView(block, ui.below(i == 0 ? 0 : ui.dp(10)));
            groups.add(block, block.getChildAt(0), sub.optString("id"), null);
        }
    }

    private static String activeProfileName(JSONObject r) {
        String active = r.optString("active");
        JSONArray ps = r.optJSONArray("profiles");
        for (int i = 0; ps != null && i < ps.length(); i++) {
            if (ps.optJSONObject(i).optString("id").equals(active)) return ps.optJSONObject(i).optString("name");
        }
        return "";
    }

    private View subBlock(JSONObject sub, boolean holds, String selNode, String autoNow, int count) {
        String id = sub.optString("id");
        LinearLayout block = ui.vertical();
        block.setBackground(ui.box(SURFACE, holds ? 0xFF3A2A14 : BORDER, 1, 12));
        block.setPadding(ui.dp(8), ui.dp(4), ui.dp(8), ui.dp(8));
        boolean open = getSharedPreferences("ui", MODE_PRIVATE).getBoolean("open:" + id, holds || count == 1);

        LinearLayout head = ui.horizontal();
        head.setPadding(ui.dp(8), ui.dp(8), ui.dp(8), ui.dp(6));
        head.setBackground(ui.pressable(ui.box(0, 0, 0, 8)));
        // ▾ Name on one line, the meta under the name
        LinearLayout t = ui.vertical();
        LinearLayout nameLine = ui.horizontal();
        nameLine.addView(ui.mono(open ? "▾" : "▸", 15, ACCENT), new LinearLayout.LayoutParams(ui.dp(20), -2));
        TextView name = ui.bold(sub.optString("name"), 16, TEXT);
        name.setSingleLine(true);
        name.setEllipsize(TextUtils.TruncateAt.END);
        nameLine.addView(name, ui.fill());
        t.addView(nameLine);
        TextView meta = ui.mono(subMeta(sub), 11, DIM);
        meta.setSingleLine(true);
        meta.setEllipsize(TextUtils.TruncateAt.END);
        meta.setPadding(ui.dp(20), 0, 0, 0);
        t.addView(meta);
        String device = sub.optString("device"); // has an ID of its own
        if (!device.isEmpty()) {
            TextView d = ui.mono(L.t("Устройство: ", "Device: ") + device, 11, DIM);
            d.setPadding(ui.dp(20), 0, 0, 0);
            t.addView(d);
        }
        head.addView(t, ui.fill());
        if (holds) {
            TextView pill = ui.mono(L.t("АКТИВНА", "ACTIVE"), 10, ON_ACCENT);
            pill.setTypeface(Typeface.create(Typeface.MONOSPACE, Typeface.BOLD));
            pill.setBackground(ui.box(ACCENT, 0, 0, 99));
            pill.setPadding(ui.dp(8), ui.dp(2), ui.dp(8), ui.dp(2));
            head.addView(pill, ui.beside(ui.dp(8)));
        }
        TextView more = ui.bold("⋮", 20, MUTED);
        more.setGravity(Gravity.CENTER);
        more.setBackground(ui.pressable(ui.box(0, 0, 0, 99)));
        more.setOnClickListener(v -> subMenu(v, sub));
        head.addView(more, new LinearLayout.LayoutParams(ui.dp(36), ui.dp(36)));
        head.setOnClickListener(v -> {
            getSharedPreferences("ui", MODE_PRIVATE).edit().putBoolean("open:" + id, !open).apply();
            lastList = "";
            refresh();
        });
        block.addView(head);
        String message = message(sub);
        if (!message.isEmpty()) block.addView(messageBox(id, message, sub.optJSONObject("info").optJSONArray("links")), ui.below(ui.dp(4)));
        if (!open) return block;

        JSONArray nodes = sub.optJSONArray("nodes");
        // a server held and dragged moves; held and let go: its menu
        DragSort rows = new DragSort(block, tags -> run(() -> Mobile.setNodeOrder(id, new JSONArray(tags).toString()), null));
        if (sub.optBoolean("can_auto")) {
            // the best ping of its servers (which one: in the card and "· auto")
            int best = 0;
            for (int j = 0; nodes != null && j < nodes.length(); j++) {
                int d = nodes.optJSONObject(j).optInt("delay");
                if (d > 0 && (best == 0 || d < best)) best = d;
            }
            boolean chosen = holds && selNode.equals("auto");
            block.addView(nodeRow(id, "auto", L.t("Авто", "Auto"), L.t("самый быстрый", "fastest"), "",
                    best, "", chosen, true), ui.below(ui.dp(6)));
        }
        for (int j = 0; nodes != null && j < nodes.length(); j++) {
            JSONObject n = nodes.optJSONObject(j);
            String tag = n.optString("tag");
            boolean chosen = holds && tag.equals(selNode);
            boolean picked = holds && selNode.equals("auto") && tag.equals(autoNow);
            CharSequence label = tag;
            String type = n.optString("type"), country = n.optString("country");
            JSONArray hops = n.optJSONArray("hops");
            if (sub.optBoolean("chains") && hops != null) {
                // a flag before each server, the count before the protocols
                android.text.SpannableStringBuilder b = new android.text.SpannableStringBuilder();
                for (int k = 0; k < hops.length(); k++) {
                    JSONObject h = hops.optJSONObject(k);
                    if (k > 0) b.append(" → ");
                    ui.flag(b, h.optString("country"), 15);
                    b.append(h.optString("tag"));
                }
                label = b;
                type = hops.length() + L.t(" серв. · ", " servers · ") + type;
                country = "";
            }
            if (!n.optString("refused").isEmpty()) type = L.t("неисправен · ", "broken · ") + type;
            View row = nodeRow(id, tag, label, type + (picked ? L.t(" · авто", " · auto") : ""), "",
                    n.optInt("delay"), country, chosen, false, sub.optBoolean("chains"));
            Runnable menu;
            if (sub.optBoolean("chains")) {
                menu = () -> chainMenu(row, tag, hops);
            } else if (sub.optBoolean("manual")) {
                // a server added on its own: copy its link or delete just it
                menu = () -> {
                    PopupMenu m = new PopupMenu(this, row);
                    m.getMenu().add(0, 1, 0, L.t("Копировать ссылку", "Copy link"));
                    m.getMenu().add(0, 3, 0, L.t("Изменить", "Edit"));
                    m.getMenu().add(0, 2, 0, L.t("Удалить", "Delete"));
                    m.setOnMenuItemClickListener(item -> {
                        if (item.getItemId() == 1) copyLinks(id, tag);
                        else if (item.getItemId() == 3) editNode(id, tag);
                        else confirm(L.t("Удалить «", "Delete «") + tag + "»?", () -> run(() -> Mobile.deleteNode(id, tag), null));
                        return true;
                    });
                    m.show();
                };
            } else {
                menu = () -> copyLinks(id, tag);
            }
            block.addView(row, ui.below(ui.dp(6)));
            rows.add(row, row, tag, menu);
        }
        return block;
    }

    private void copy(String text) {
        ClipboardManager cm = getSystemService(ClipboardManager.class);
        cm.setPrimaryClip(android.content.ClipData.newPlainText("Hermes", text));
        toast(L.t("Скопировано", "Copied"));
    }

    /** The links of a subscription's servers, or of one, to the clipboard. */
    private void copyLinks(String subID, String tag) {
        bg.execute(() -> {
            try {
                String links = Mobile.shareLinks(subID, tag);
                main.post(() -> copy(links));
            } catch (Exception e) {
                toast(e.getMessage());
            }
        });
    }

    /** A server added on its own is edited as its link; a wrong one keeps the dialog open. */
    private void editNode(String subID, String tag) {
        bg.execute(() -> {
            String link;
            try {
                link = Mobile.shareLinks(subID, tag);
            } catch (Exception e) {
                toast(e.getMessage());
                return;
            }
            main.post(() -> {
                LinearLayout box = ui.vertical();
                box.setPadding(ui.dp(20), ui.dp(8), ui.dp(20), 0);
                EditText input = ui.input("vless://…", true);
                input.setText(link);
                box.addView(input, ui.below(0));
                AlertDialog d = new AlertDialog.Builder(this)
                        .setTitle(tag)
                        .setView(box)
                        .setPositiveButton(L.t("Сохранить", "Save"), null)
                        .setNegativeButton(L.t("Отмена", "Cancel"), null)
                        .show();
                d.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
                    String text = input.getText().toString().trim();
                    if (text.equals(link.trim())) {
                        d.dismiss();
                        return;
                    }
                    bg.execute(() -> {
                        try {
                            Mobile.editNode(subID, tag, text);
                            main.post(d::dismiss);
                            toast(L.t("Сохранено", "Saved"));
                        } catch (Exception e) {
                            toast(e.getMessage());
                        }
                        refresh();
                    });
                });
            });
        });
    }

    /** The message of the subscription's service, "" if none or hidden. */
    private String message(JSONObject sub) {
        JSONObject info = sub.optJSONObject("info");
        String m = info == null ? "" : info.optString("message");
        return m.equals(getSharedPreferences("ui", MODE_PRIVATE).getString("message:" + sub.optString("id"), "")) ? "" : m;
    }

    /** ×: hidden until the service sends another one. */
    private View messageBox(String id, String message, JSONArray links) {
        LinearLayout box = ui.horizontal();
        box.setGravity(Gravity.TOP);
        box.setBaselineAligned(false);
        box.setPadding(ui.dp(12), ui.dp(6), ui.dp(2), ui.dp(6));
        box.setBackground(ui.box(ACCENT_SOFT, ACCENT_LINE, 1, 10));
        android.text.SpannableStringBuilder text = new android.text.SpannableStringBuilder(message);
        for (int i = 0; links != null && i < links.length(); i++) {
            String l = links.optString(i);
            int at = message.indexOf(l);
            if (at < 0) { // sent apart from the message
                at = text.append("\n").length();
                text.append(L.t("Открыть ссылку", "Open link"));
                link(text, l, at, text.length());
            }
            for (int p = message.indexOf(l); p >= 0; p = message.indexOf(l, p + l.length())) link(text, l, p, p + l.length());
        }
        TextView m = ui.text("", 14, TEXT);
        m.setText(text);
        m.setLinkTextColor(ACCENT);
        m.setPadding(0, ui.dp(4), 0, ui.dp(4));
        m.setTextIsSelectable(true);
        if (links != null) m.setMovementMethod(android.text.method.LinkMovementMethod.getInstance());
        box.addView(m, ui.fill());
        TextView x = ui.text("×", 20, MUTED);
        x.setGravity(Gravity.CENTER);
        x.setContentDescription(L.t("Скрыть сообщение", "Hide the message"));
        x.setBackground(ui.pressable(ui.box(0, 0, 0, 99)));
        x.setOnClickListener(v -> {
            getSharedPreferences("ui", MODE_PRIVATE).edit().putString("message:" + id, message).apply();
            lastList = "";
            refresh();
        });
        box.addView(x, new LinearLayout.LayoutParams(ui.dp(36), ui.dp(30)));
        return box;
    }

    private void link(android.text.SpannableStringBuilder text, String link, int from, int to) {
        // one link may begin another: the longer one stays
        for (android.text.style.ClickableSpan s : text.getSpans(from, to, android.text.style.ClickableSpan.class)) {
            if (text.getSpanEnd(s) - text.getSpanStart(s) >= to - from) return;
            text.removeSpan(s);
        }
        text.setSpan(new android.text.style.ClickableSpan() {
            @Override
            public void onClick(View v) {
                askLink(link);
            }
        }, from, to, 0);
    }

    /** A link a service sent: where it leads is shown before it opens. */
    private void askLink(String link) {
        String host = android.net.Uri.parse(link).getHost();
        if (host == null) return;
        try { // as the browser takes it: look-alike letters show as xn--…
            host = java.net.IDN.toASCII(host);
        } catch (IllegalArgumentException e) { // not a name: as it is
        }
        LinearLayout box = ui.vertical();
        box.setPadding(ui.dp(24), ui.dp(12), ui.dp(24), 0);
        TextView site = ui.text(host, 18, TEXT);
        site.setTypeface(android.graphics.Typeface.DEFAULT_BOLD);
        site.setTextDirection(View.TEXT_DIRECTION_LTR);
        box.addView(site);
        TextView full = ui.mono(link, 12, MUTED);
        full.setTextDirection(View.TEXT_DIRECTION_LTR);
        full.setPadding(0, ui.dp(8), 0, 0);
        box.addView(full);
        android.widget.ScrollView scroll = new android.widget.ScrollView(this);
        scroll.addView(box);
        new AlertDialog.Builder(this)
                .setTitle(L.t("Открыть сайт?", "Open the site?"))
                .setView(scroll)
                .setPositiveButton(L.t("Открыть", "Open"), (d, w) -> openLink(link))
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .setNeutralButton(L.t("Копировать", "Copy"), (d, w) -> copy(link))
                .show();
    }

    private void openLink(String link) {
        try {
            if (link.startsWith("https://")) startActivity(new android.content.Intent(android.content.Intent.ACTION_VIEW, android.net.Uri.parse(link)));
        } catch (Exception e) { // no browser
            copy(link);
        }
    }

    /** ⋮ of a subscription: refresh, support, copy links, delete. */
    private void subMenu(View anchor, JSONObject sub) {
        String id = sub.optString("id");
        PopupMenu m = new PopupMenu(this, anchor);
        if (sub.optBoolean("has_url")) m.getMenu().add(0, 1, 0, L.t("Обновить", "Refresh"));
        JSONObject info = sub.optJSONObject("info");
        String support = info == null ? "" : info.optString("support");
        if (!support.isEmpty()) m.getMenu().add(0, 5, 0, L.t("Поддержка", "Support"));
        if (sub.optBoolean("has_url")) m.getMenu().add(0, 3, 0, L.t("Копировать ссылку подписки", "Copy subscription link"));
        if (!sub.optBoolean("chains")) m.getMenu().add(0, 4, 0, L.t("Копировать ссылки серверов", "Copy server links"));
        m.getMenu().add(0, 2, 0, sub.optBoolean("manual") || sub.optBoolean("chains") ? L.t("Удалить все", "Delete all") : L.t("Удалить", "Delete"));
        m.setOnMenuItemClickListener(item -> {
            if (item.getItemId() == 1) {
                toast(L.t("Обновляю…", "Refreshing…"));
                run(() -> Mobile.refreshSubscription(id), L.t("Подписка обновлена", "Subscription refreshed"));
            } else if (item.getItemId() == 5) {
                askLink(support);
            } else if (item.getItemId() == 3) {
                copy(sub.optString("url"));
            } else if (item.getItemId() == 4) {
                copyLinks(id, "");
            } else {
                confirm(L.t("Удалить «", "Delete «") + sub.optString("name") + "»?", () -> run(() -> Mobile.deleteSubscription(id), null));
            }
            return true;
        });
        m.show();
    }

    private String subMeta(JSONObject sub) {
        StringBuilder b = new StringBuilder();
        JSONArray nodes = sub.optJSONArray("nodes");
        b.append(nodes == null ? 0 : nodes.length()).append(L.t(" серв.", " servers"));
        JSONObject info = sub.optJSONObject("info");
        if (info != null) {
            long used = info.optLong("upload") + info.optLong("download"), total = info.optLong("total");
            if (total > 0 && total < 100L * (1L << 40)) b.append(" · ").append(Ui.bytes(used)).append(" / ").append(Ui.bytes(total));
            else if (used > 0) b.append(" · ").append(Ui.bytes(used)).append(" / ∞");
            long expire = info.optLong("expire");
            if (expire > 0) {
                long days = (long) Math.ceil((expire * 1000.0 - System.currentTimeMillis()) / 86400000.0);
                String date = new SimpleDateFormat("dd.MM.yyyy", Locale.ROOT).format(new Date(expire * 1000));
                b.append(days <= 0 ? L.t(" · истекла ", " · expired ") + date
                        : L.t(" · до ", " · until ") + date + " (" + days + L.t(" дн.)", " d left)"));
            }
        }
        return b.toString();
    }

    private View nodeRow(String subID, String tag, CharSequence name, String type, String right, int delay,
                         String country, boolean chosen, boolean autoRow) {
        return nodeRow(subID, tag, name, type, right, delay, country, chosen, autoRow, false);
    }

    /** stacked: the type under the name (a chain's protocols are long). */
    private View nodeRow(String subID, String tag, CharSequence name, String type, String right, int delay,
                         String country, boolean chosen, boolean autoRow, boolean stacked) {
        LinearLayout row = ui.horizontal();
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setPadding(ui.dp(12), ui.dp(12), ui.dp(12), ui.dp(12));
        row.setBackground(ui.pressable(ui.box(chosen ? ACCENT_SOFT : BG, chosen ? ACCENT_LINE : BORDER, 1, 10)));
        TextView n = ui.bold("", 15, autoRow ? ACCENT : TEXT);
        android.text.SpannableStringBuilder nb = new android.text.SpannableStringBuilder();
        ui.flag(nb, country, 15);
        n.setText(nb.append(name));
        n.setSingleLine(true);
        n.setEllipsize(TextUtils.TruncateAt.END);
        TextView t = ui.mono(type.toUpperCase(Locale.ROOT), 10, MUTED);
        t.setSingleLine(true);
        t.setEllipsize(TextUtils.TruncateAt.END);
        if (stacked) {
            LinearLayout left = ui.vertical();
            left.addView(n);
            left.addView(t, ui.below(ui.dp(3)));
            row.addView(left, ui.fill());
        } else {
            row.addView(n, ui.fill());
            t.setMaxWidth(ui.dp(150));
            row.addView(t, ui.beside(ui.dp(8)));
        }
        TextView d = ui.mono(right, 12, DIM);
        if (right.isEmpty() && delay > 0) {
            d.setText(delay + L.t(" мс", " ms"));
            d.setTextColor(delay < 100 ? GOOD : delay < 250 ? ACCENT : BAD);
        } else if (right.isEmpty()) {
            d.setText(delay < 0 ? L.t("нет ответа", "no reply") : "—");
            if (delay < 0) d.setTextColor(BAD);
        } else {
            d.setTextColor(ACCENT);
        }
        d.setMinWidth(ui.dp(64));
        d.setGravity(Gravity.END);
        row.addView(d, ui.beside(ui.dp(8)));
        row.setOnClickListener(v -> run(() -> Mobile.select(subID, tag), null));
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

    private void start() {
        startForegroundService(new Intent(this, HermesVpnService.class).setAction(HermesVpnService.ACTION_START));
    }

    void confirm(String question, Runnable yes) {
        new AlertDialog.Builder(this)
                .setTitle(question)
                .setPositiveButton(L.t("Да", "Yes"), (d, w) -> yes.run())
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .show();
    }

    String clipboard() {
        ClipboardManager cm = getSystemService(ClipboardManager.class);
        if (cm == null || !cm.hasPrimaryClip() || cm.getPrimaryClip().getItemCount() == 0) return "";
        CharSequence t = cm.getPrimaryClip().getItemAt(0).coerceToText(this);
        return t == null ? "" : t.toString();
    }

    void pickFile(int request) {
        Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
        startActivityForResult(i, request);
    }

    String readFile(Uri uri) throws Exception {
        try (InputStream in = getContentResolver().openInputStream(uri)) {
            byte[] buf = new byte[4 << 20];
            int n = 0, r;
            while (n < buf.length && (r = in.read(buf, n, buf.length - n)) > 0) n += r;
            return new String(buf, 0, n, StandardCharsets.UTF_8);
        }
    }

    /** Paste a link or a subscription's content, from the clipboard or a file. */
    private void addDialog() {
        LinearLayout box = ui.vertical();
        box.setPadding(ui.dp(20), ui.dp(8), ui.dp(20), 0);
        EditText input = ui.input("https://…  vless://…  hy2://…  ss://…  trojan://…", true);
        box.addView(input, ui.below(0));
        LinearLayout row = ui.horizontal();
        row.addView(ui.secondary(L.t("Вставить", "Paste"), v -> input.setText(clipboard())));
        row.addView(ui.secondary(L.t("Файл…", "File…"), v -> pickFile(REQ_FILE)), ui.beside(ui.dp(8)));
        box.addView(row, ui.below(ui.dp(10)));
        LinearLayout row2 = ui.horizontal();
        row2.addView(ui.secondary(L.t("QR камерой", "Scan QR"), v -> startActivityForResult(new Intent(this, ScanActivity.class), REQ_SCAN)));
        row2.addView(ui.secondary(L.t("QR с картинки", "QR from image"), v -> {
            Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("image/*");
            startActivityForResult(i, REQ_QR_IMAGE);
        }), ui.beside(ui.dp(8)));
        box.addView(row2, ui.below(ui.dp(8)));
        box.addView(ui.secondary(L.t("Цепочка из двух серверов…", "Chain of two servers…"), v -> chainDialog()), ui.below(ui.dp(8)));
        addDialog = new AlertDialog.Builder(this)
                .setTitle(L.t("Добавить подписку", "Add a subscription"))
                .setView(box)
                .setPositiveButton(L.t("Добавить", "Add"), (d, w) -> addSubscription(input.getText().toString()))
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .show();
    }

    private AlertDialog addDialog;

    private void closeAddDialog() {
        if (addDialog != null && addDialog.isShowing()) addDialog.dismiss();
    }

    /** A chain: traffic goes through the servers in order, out of the last one. */
    private void chainDialog() {
        closeAddDialog();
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
        for (String[] s : servers) if (!picked.contains(s)) left.add(s);
        CharSequence[] labels = new CharSequence[left.size()];
        for (int i = 0; i < labels.length; i++) labels[i] = ui.withFlag(left.get(i)[3], left.get(i)[2], 15);
        int n = picked.size() + 1;
        String title = n == 1 ? L.t("1. Вход (к нему подключается телефон)", "1. Entry (the phone connects to it)")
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

    /** Long press on a chain: edit or delete it. */
    private void chainMenu(View anchor, String name, JSONArray hops) {
        PopupMenu m = new PopupMenu(this, anchor);
        m.getMenu().add(0, 1, 0, L.t("Изменить", "Edit"));
        m.getMenu().add(0, 2, 0, L.t("Удалить", "Delete"));
        m.setOnMenuItemClickListener(item -> {
            if (item.getItemId() == 2) {
                confirm(L.t("Удалить цепочку «", "Delete chain «") + name + "»?", () -> run(() -> Mobile.deleteChain(name), null));
                return true;
            }
            bg.execute(() -> {
                java.util.List<String[]> servers = chainServers();
                java.util.List<String[]> picked = new java.util.ArrayList<>();
                for (int i = 0; hops != null && i < hops.length(); i++) {
                    JSONObject h = hops.optJSONObject(i);
                    for (String[] sv : servers) {
                        if (sv[0].equals(h.optString("sub")) && sv[1].equals(h.optString("tag"))) picked.add(sv);
                    }
                }
                main.post(() -> chainMore(servers, picked, name));
            });
            return true;
        });
        m.show();
    }

    /** Servers a chain can use: sub id, tag, label with the protocol. */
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
                    String c = n.optString("country");
                    servers.add(new String[]{sub.optString("id"), tag,
                            tag + " (" + n.optString("type") + ")  ·  " + sub.optString("name"), c});
                }
            }
        } catch (Exception ignored) {
        }
        return servers;
    }

    /**
     * The chain so far: tap a server to replace or remove it, add one more,
     * create it (editing: save it under the old name).
     */
    private void chainMore(java.util.List<String[]> servers, java.util.List<String[]> picked, String editing) {
        CharSequence[] items = new CharSequence[picked.size()];
        for (int i = 0; i < items.length; i++) {
            String role = i == 0 ? L.t("вход", "entry") : i == items.length - 1 ? L.t("выход", "exit") : "";
            android.text.SpannableStringBuilder b = new android.text.SpannableStringBuilder((i + 1) + ". ");
            ui.flag(b, picked.get(i)[3], 15);
            items[i] = b.append(picked.get(i)[2]).append(role.isEmpty() ? "" : "  — " + role);
        }
        AlertDialog.Builder b = new AlertDialog.Builder(this)
                .setTitle(L.t("Цепочка (нажмите сервер, чтобы заменить или убрать)", "Chain (tap a server to replace or remove it)"))
                .setItems(items, (d, i) -> hopMenu(servers, picked, i, editing))
                .setPositiveButton(editing == null ? L.t("Создать", "Create") : L.t("Сохранить", "Save"), (d, w) -> {
                    JSONArray hops = new JSONArray();
                    try {
                        for (String[] s : picked) hops.put(new JSONObject().put("sub", s[0]).put("tag", s[1]));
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

    /** A server of the chain tapped: replace or remove it. */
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
        for (String[] s : servers) if (!picked.contains(s)) left.add(s);
        CharSequence[] labels = new CharSequence[left.size()];
        for (int i = 0; i < labels.length; i++) labels[i] = ui.withFlag(left.get(i)[3], left.get(i)[2], 15);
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

    private void addSubscription(String text) {
        if (text == null || text.trim().isEmpty()) return;
        toast(L.t("Добавляю…", "Adding…"));
        run(() -> Mobile.addSubscription(text), L.t("Добавлено", "Added"));
    }

    String fileName(Uri uri) {
        try (android.database.Cursor c = getContentResolver().query(uri,
                new String[]{android.provider.OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (c != null && c.moveToFirst()) return c.getString(0);
        } catch (Exception ignored) {
        }
        return "";
    }

    /** A QR code in a picture (a screenshot); "" when there is none. */
    private String qrFromImage(Uri uri) throws Exception {
        android.graphics.Bitmap bmp;
        try (InputStream in = getContentResolver().openInputStream(uri)) {
            bmp = android.graphics.BitmapFactory.decodeStream(in);
        }
        if (bmp == null) throw new Exception(L.t("не картинка", "not a picture"));
        int max = Math.max(bmp.getWidth(), bmp.getHeight());
        if (max > 1600) {
            float k = 1600f / max;
            bmp = android.graphics.Bitmap.createScaledBitmap(bmp, Math.round(bmp.getWidth() * k), Math.round(bmp.getHeight() * k), true);
        }
        int w = bmp.getWidth(), h = bmp.getHeight();
        int[] px = new int[w * h];
        bmp.getPixels(px, 0, w, 0, 0, w, h);
        byte[] gray = new byte[w * h];
        for (int i = 0; i < px.length; i++) {
            int c = px[i];
            gray[i] = (byte) ((((c >> 16) & 0xFF) * 77 + ((c >> 8) & 0xFF) * 150 + (c & 0xFF) * 29) >> 8);
        }
        return Mobile.decodeQR(gray, w, h);
    }

    @Override
    protected void onActivityResult(int req, int result, Intent data) {
        if (req == REQ_VPN) {
            if (result == RESULT_OK) start();
            else State.set(State.FAILED, L.t("Нет разрешения на VPN", "No VPN permission"));
            return;
        }
        if (result != RESULT_OK || data == null) return;
        if (req == REQ_SCAN) {
            closeAddDialog();
            addSubscription(data.getStringExtra("text"));
            return;
        }
        Uri uri = data.getData();
        if (uri == null) return;
        if (req == REQ_EXPORT || req == REQ_IMPORT) {
            settings.onFile(req, uri);
            return;
        }
        bg.execute(() -> {
            try {
                if (req == REQ_QR_IMAGE) {
                    String text = qrFromImage(uri);
                    if (text.isEmpty()) throw new Exception(L.t("QR-код на картинке не найден", "No QR code in the picture"));
                    main.post(() -> {
                        closeAddDialog();
                        addSubscription(text);
                    });
                    return;
                }
                String text = readFile(uri);
                if (req == REQ_FILE) {
                    String name = fileName(uri);
                    main.post(() -> {
                        closeAddDialog();
                        toast(L.t("Добавляю…", "Adding…"));
                        run(() -> Mobile.addFile(text, name), L.t("Добавлено", "Added"));
                    });
                } else if (req == REQ_PROFILE_FILE) {
                    main.post(() -> routing.importText(text));
                }
            } catch (Exception e) {
                toast(e.getMessage());
            }
        });
    }
}
