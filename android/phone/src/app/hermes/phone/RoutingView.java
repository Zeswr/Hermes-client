package app.hermes.phone;

import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.text.TextUtils;
import android.view.View;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;

import app.hermes.common.L;
import app.hermes.mobile.Mobile;

import static app.hermes.phone.Ui.*;

/**
 * Routing profiles, as on Windows: one is active; its rules send domains,
 * lists (geosite, geoip, rf-…) and addresses direct, through the proxy or
 * nowhere. Profiles come from the Windows app and v2rayN too.
 */
final class RoutingView {
    private final PhoneActivity a;
    private final Ui ui;
    private FrameLayout holder;
    private View listPage;
    private LinearLayout profiles;
    private TextView lists, inUse;
    private LinearLayout custom;
    private String customDrawn = "";
    private String drawn = "";
    private boolean editing;

    RoutingView(PhoneActivity a) {
        this.a = a;
        this.ui = a.ui;
    }

    View view() {
        holder = new FrameLayout(a);
        ScrollView scroll = new ScrollView(a);
        LinearLayout col = ui.vertical();
        col.setPadding(ui.dp(14), ui.dp(14), ui.dp(14), ui.dp(20));
        scroll.addView(col);

        LinearLayout head = ui.horizontal();
        head.addView(ui.label(L.t("Профили", "Profiles")), ui.fill());
        head.addView(ui.link("+ " + L.t("Новый", "New"), v -> edit(null)));
        head.addView(ui.link(L.t("Импорт", "Import"), v -> importDialog()));
        col.addView(head);
        profiles = ui.vertical();
        col.addView(profiles, ui.below(ui.dp(6)));

        LinearLayout card = ui.card();
        LinearLayout lh = ui.horizontal();
        lh.addView(ui.label(L.t("Списки", "Lists")), ui.fill());
        lh.addView(ui.link(L.t("Обновить", "Update"), v -> {
            a.toast(L.t("Скачиваю списки…", "Downloading lists…"));
            a.run(Mobile::updateRuleSets, L.t("Списки обновлены", "Lists updated"));
        }));
        card.addView(lh);
        lists = ui.text("", 13, MUTED);
        card.addView(lists, ui.below(ui.dp(4)));
        inUse = ui.mono("", 11, DIM);
        card.addView(inUse, ui.below(ui.dp(6)));
        // the user's own lists: list:name in rules
        LinearLayout ch = ui.horizontal();
        ch.addView(ui.text(L.t("Свои списки", "Your lists"), 15, TEXT), ui.fill());
        ch.addView(ui.link("+ " + L.t("Список", "List"), v -> addList()));
        card.addView(ch, ui.below(ui.dp(12)));
        custom = ui.vertical();
        card.addView(custom, ui.below(ui.dp(4)));
        card.addView(ui.text(L.t("В правиле: list:имя. Ссылка на .srs, .json sing-box или текст: домен, IP или подсеть в строке.",
                "In a rule: list:name. A link to a sing-box .srs or .json, or text: a domain, IP or subnet per line."), 12, MUTED), ui.below(ui.dp(6)));
        col.addView(card, ui.below(ui.dp(16)));

        TextView help = ui.text(L.t(
                "Правила проверяются сверху вниз, первое подходящее решает. Что не подошло ни под одно — идёт через прокси. "
                        + "Списки geosite/geoip скачиваются через VPN и обновляются раз в день.",
                "Rules are checked top to bottom; the first match decides. Anything no rule matches goes through the proxy. "
                        + "geosite/geoip lists are downloaded through the VPN and refreshed daily."), 12, DIM);
        col.addView(help, ui.below(ui.dp(12)));
        listPage = scroll;
        holder.addView(listPage);
        return holder;
    }

    void render(JSONObject r, JSONObject st) {
        if (editing) return;
        JSONObject l = r.optJSONObject("lists");
        if (l == null || l.optInt("total") == 0) {
            lists.setText(L.t("Профили не используют списков.", "The profiles use no lists."));
        } else {
            StringBuilder b = new StringBuilder();
            b.append(L.t("Всего: ", "Total: ")).append(l.optInt("total"));
            if (l.optInt("missing") > 0) {
                b.append(L.t(" · не скачано: ", " · not downloaded: ")).append(l.optInt("missing"));
                if (!st.optBoolean("running")) b.append(L.t(" (скачаются после подключения)", " (downloaded once connected)"));
            }
            String upd = l.optString("updated");
            if (!upd.isEmpty()) b.append(L.t(" · обновлены ", " · updated ")).append(date(upd));
            if (!l.optString("error").isEmpty()) b.append("\n").append(l.optString("error"));
            lists.setText(b);
            lists.setTextColor(l.optString("error").isEmpty() ? MUTED : BAD);
        }

        JSONArray used = r.optJSONArray("in_use");
        StringBuilder u = new StringBuilder();
        for (int i = 0; used != null && i < used.length(); i++) u.append(i == 0 ? "" : ", ").append(used.optString(i));
        inUse.setText(u.length() == 0 ? "" : L.t("Используются: ", "In use: ") + u);
        inUse.setVisibility(u.length() == 0 ? View.GONE : View.VISIBLE);
        JSONArray cl = r.optJSONArray("custom");
        if (!String.valueOf(cl).equals(customDrawn)) {
            customDrawn = String.valueOf(cl);
            custom.removeAllViews();
            for (int i = 0; cl != null && i < cl.length(); i++) {
                JSONObject c = cl.optJSONObject(i);
                String name = c.optString("name");
                LinearLayout row = ui.horizontal();
                row.setGravity(android.view.Gravity.CENTER_VERTICAL);
                LinearLayout t = ui.vertical();
                t.addView(ui.mono("list:" + name, 13, TEXT));
                TextView url = ui.mono(c.optString("url"), 10, DIM);
                url.setSingleLine(true);
                url.setEllipsize(TextUtils.TruncateAt.MIDDLE);
                t.addView(url);
                row.addView(t, ui.fill());
                android.widget.Button del = ui.link("×", v -> a.confirm(L.t("Удалить список «", "Delete list «") + name + "»?",
                        () -> a.run(() -> Mobile.deleteCustomList(name), null)));
                del.setTextColor(BAD);
                row.addView(del);
                custom.addView(row, ui.below(ui.dp(4)));
            }
            if (cl == null || cl.length() == 0) custom.addView(ui.text(L.t("Пока нет.", "None yet."), 13, DIM));
        }

        String active = r.optString("active");
        JSONArray ps = r.optJSONArray("profiles");
        String key = String.valueOf(ps) + active + L.en;
        if (key.equals(drawn)) return;
        drawn = key;
        profiles.removeAllViews();
        profiles.addView(profileRow(null, active.isEmpty()));
        for (int i = 0; ps != null && i < ps.length(); i++) {
            JSONObject p = ps.optJSONObject(i);
            profiles.addView(profileRow(p, p.optString("id").equals(active)), ui.below(ui.dp(6)));
        }
    }

    /** A list of the user's own: its name (list:name in rules) and link. */
    private void addList() {
        LinearLayout box = ui.vertical();
        box.setPadding(ui.dp(20), ui.dp(8), ui.dp(20), 0);
        EditText name = ui.input(L.t("имя, например mylist", "name, e.g. mylist"), false);
        EditText url = ui.input("https://…", false);
        box.addView(name);
        box.addView(url, ui.below(ui.dp(8)));
        new AlertDialog.Builder(a)
                .setTitle(L.t("Свой список", "Your list"))
                .setView(box)
                .setPositiveButton(L.t("Добавить", "Add"), (d, w) -> {
                    String n = name.getText().toString().trim().toLowerCase(Locale.ROOT), u = url.getText().toString().trim();
                    a.run(() -> Mobile.addCustomList(n, u), L.t("Список добавлен: list:", "List added: list:") + n);
                })
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .show();
    }

    private static String date(String rfc3339) {
        try {
            Date d = new SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss", Locale.ROOT).parse(rfc3339.substring(0, 19));
            return new SimpleDateFormat("dd.MM HH:mm", Locale.ROOT).format(d);
        } catch (Exception e) {
            return rfc3339;
        }
    }

    /** A profile (null: no routing, everything through the proxy). */
    private View profileRow(JSONObject p, boolean active) {
        LinearLayout row = ui.vertical();
        row.setPadding(ui.dp(14), ui.dp(12), ui.dp(8), ui.dp(8));
        row.setBackground(ui.pressable(ui.box(active ? ACCENT_SOFT : SURFACE, active ? ACCENT_LINE : BORDER, 1, 10)));
        LinearLayout top = ui.horizontal();
        TextView name = ui.bold(p == null ? L.t("Без роутинга", "No routing") : p.optString("name"), 15, TEXT);
        name.setSingleLine(true);
        name.setEllipsize(TextUtils.TruncateAt.END);
        top.addView(name, ui.fill());
        if (active) top.addView(ui.mono(L.t("АКТИВЕН", "ACTIVE"), 10, ACCENT), ui.beside(ui.dp(8)));
        row.addView(top);
        JSONArray rules = p == null ? null : p.optJSONArray("rules");
        int on = 0;
        for (int i = 0; rules != null && i < rules.length(); i++) if (rules.optJSONObject(i).optBoolean("enabled")) on++;
        row.addView(ui.mono(p == null ? L.t("всё через прокси", "everything through the proxy")
                : L.t("правил: ", "rules: ") + on + (rules != null && on < rules.length() ? " / " + rules.length() : ""), 11, DIM));
        String id = p == null ? "" : p.optString("id");
        row.setOnClickListener(v -> a.run(() -> Mobile.setActiveProfile(id), null));
        if (p != null) {
            LinearLayout tools = ui.horizontal();
            tools.addView(ui.link(L.t("Изменить", "Edit"), v -> edit(p)));
            tools.addView(ui.link(L.t("Экспорт", "Export"), v -> export(id)));
            android.widget.Button del = ui.link(L.t("Удалить", "Delete"),
                    v -> a.confirm(L.t("Удалить профиль «", "Delete profile «") + p.optString("name") + "»?",
                            () -> a.run(() -> Mobile.deleteProfile(id), null)));
            del.setTextColor(BAD);
            tools.addView(del);
            LinearLayout.LayoutParams lp = ui.below(ui.dp(2));
            lp.leftMargin = -ui.dp(10);
            row.addView(tools, lp);
        }
        return row;
    }

    private void export(String id) {
        a.bg.execute(() -> {
            try {
                String text = Mobile.exportProfile(id, false);
                a.main.post(() -> {
                    ClipboardManager cm = a.getSystemService(ClipboardManager.class);
                    cm.setPrimaryClip(ClipData.newPlainText("Hermes profile", text));
                    a.toast(L.t("Профиль скопирован", "Profile copied"));
                });
            } catch (Exception e) {
                a.toast(e.getMessage());
            }
        });
    }

    private void importDialog() {
        LinearLayout box = ui.vertical();
        box.setPadding(ui.dp(20), ui.dp(8), ui.dp(20), 0);
        TextView hint = ui.text(L.t("Профиль из Hermes на Windows или правила v2rayN / Xray (JSON).",
                "A profile from Hermes on Windows, or v2rayN / Xray rules (JSON)."), 13, MUTED);
        box.addView(hint);
        EditText input = ui.input("{ … }", true);
        input.setMaxLines(8);
        box.addView(input, ui.below(ui.dp(8)));
        LinearLayout row = ui.horizontal();
        row.addView(ui.secondary(L.t("Вставить", "Paste"), v -> input.setText(a.clipboard())));
        row.addView(ui.secondary(L.t("Файл…", "File…"), v -> a.pickFile(PhoneActivity.REQ_PROFILE_FILE)), ui.beside(ui.dp(8)));
        box.addView(row, ui.below(ui.dp(10)));
        new AlertDialog.Builder(a)
                .setTitle(L.t("Импорт профилей", "Import profiles"))
                .setView(box)
                .setPositiveButton(L.t("Импорт", "Import"), (d, w) -> importText(input.getText().toString()))
                .setNegativeButton(L.t("Отмена", "Cancel"), null)
                .show();
    }

    void importText(String text) {
        if (text.trim().isEmpty()) return;
        a.bg.execute(() -> {
            try {
                JSONObject res = new JSONObject(Mobile.importProfiles(text));
                JSONArray names = res.optJSONArray("names");
                JSONArray skipped = res.optJSONArray("skipped");
                StringBuilder b = new StringBuilder(L.t("Добавлено: ", "Added: "));
                b.append(names == null ? 0 : names.length());
                if (skipped != null && skipped.length() > 0) {
                    b.append(L.t(". Пропущено: ", ". Skipped: ")).append(skipped.length());
                }
                String msg = b.toString();
                String details = skipped == null ? "" : join(skipped, "\n");
                a.main.post(() -> {
                    if (details.isEmpty()) a.toast(msg);
                    else new AlertDialog.Builder(a).setTitle(msg).setMessage(details).setPositiveButton("OK", null).show();
                });
            } catch (Exception e) {
                a.toast(e.getMessage());
            }
            a.refresh();
        });
    }

    private static String join(JSONArray arr, String sep) {
        StringBuilder b = new StringBuilder();
        for (int i = 0; arr != null && i < arr.length(); i++) {
            if (i > 0) b.append(sep);
            b.append(arr.opt(i));
        }
        return b.toString();
    }

    // ---- profile editor ----

    private JSONObject profile; // the copy being edited
    private LinearLayout rulesBox;

    private void edit(JSONObject p) {
        try {
            profile = p == null ? new JSONObject().put("id", "").put("name", "").put("rules", new JSONArray())
                    : new JSONObject(p.toString());
        } catch (Exception e) {
            return;
        }
        editing = true;
        ScrollView scroll = new ScrollView(a);
        LinearLayout col = ui.vertical();
        col.setPadding(ui.dp(14), ui.dp(14), ui.dp(14), ui.dp(20));
        scroll.addView(col);

        LinearLayout head = ui.horizontal();
        head.addView(ui.link("← " + L.t("Назад", "Back"), v -> close()), ui.fill());
        head.addView(ui.primary(L.t("Сохранить", "Save"), v -> save()));
        col.addView(head);

        col.addView(ui.label(L.t("Название", "Name")), ui.below(ui.dp(14)));
        EditText name = ui.input(L.t("Например: Россия напрямую", "E.g. Russia direct"), false);
        name.setText(profile.optString("name"));
        name.addTextChangedListener(new SimpleWatcher(s -> put(profile, "name", s)));
        col.addView(name, ui.below(ui.dp(6)));

        CheckBox dns = checkbox(L.t("DNS прямых доменов тоже через прокси", "Resolve direct domains through the proxy too"),
                profile.optBoolean("remote_dns_for_all"));
        dns.setOnCheckedChangeListener((b, on) -> put(profile, "remote_dns_for_all", on));
        col.addView(dns, ui.below(ui.dp(10)));

        LinearLayout rh = ui.horizontal();
        rh.addView(ui.label(L.t("Правила", "Rules")), ui.fill());
        rh.addView(ui.link("+ " + L.t("Правило", "Rule"), v -> editRule(-1)));
        col.addView(rh, ui.below(ui.dp(16)));
        rulesBox = ui.vertical();
        col.addView(rulesBox, ui.below(ui.dp(4)));
        drawRules();

        holder.removeAllViews();
        holder.addView(scroll);
    }

    private void close() {
        editing = false;
        drawn = "";
        holder.removeAllViews();
        holder.addView(listPage);
        a.refresh();
    }

    private void save() {
        String json = profile.toString();
        a.bg.execute(() -> {
            try {
                Mobile.saveProfile(json);
                a.main.post(this::close);
                a.toast(L.t("Сохранено", "Saved"));
            } catch (Exception e) {
                a.toast(e.getMessage());
            }
        });
    }

    private JSONArray rules() {
        JSONArray r = profile.optJSONArray("rules");
        if (r == null) {
            r = new JSONArray();
            put(profile, "rules", r);
        }
        return r;
    }

    private void drawRules() {
        rulesBox.removeAllViews();
        JSONArray rules = rules();
        if (rules.length() == 0) {
            TextView t = ui.text(L.t("Правил нет: всё идёт через прокси.", "No rules: everything goes through the proxy."), 13, MUTED);
            t.setPadding(0, ui.dp(10), 0, ui.dp(10));
            rulesBox.addView(t);
        }
        java.util.List<String[]> servers = ruleServers();
        // hold a rule and drag it to change the order (saved with the profile)
        DragSort sort = new DragSort(rulesBox, order -> {
            JSONArray now = rules(), moved = new JSONArray();
            for (String i : order) moved.put(now.opt(Integer.parseInt(i)));
            put(profile, "rules", moved);
            // not inside the touch that dropped it: the rows are still being drawn
            rulesBox.postDelayed(this::drawRules, 150);
        });
        for (int i = 0; i < rules.length(); i++) {
            View row = ruleRow(i, rules.optJSONObject(i), servers);
            rulesBox.addView(row, ui.below(ui.dp(6)));
            sort.add(row, row, String.valueOf(i), null);
        }
    }

    private View ruleRow(int i, JSONObject r, java.util.List<String[]> servers) {
        LinearLayout row = ui.horizontal();
        row.setPadding(ui.dp(6), ui.dp(6), ui.dp(4), ui.dp(6));
        row.setBackground(ui.pressable(ui.box(SURFACE, BORDER, 1, 10)));
        CheckBox on = new CheckBox(a);
        on.setChecked(r.optBoolean("enabled"));
        on.setButtonTintList(android.content.res.ColorStateList.valueOf(ACCENT));
        on.setOnCheckedChangeListener((b, v) -> put(r, "enabled", v));
        row.addView(on);
        LinearLayout t = ui.vertical();
        TextView name = ui.bold(r.optString("name").isEmpty() ? L.t("Без названия", "Untitled") : r.optString("name"), 14, TEXT);
        name.setSingleLine(true);
        name.setEllipsize(TextUtils.TruncateAt.END);
        t.addView(name);
        TextView what = ui.mono(summary(r), 11, DIM);
        what.setSingleLine(true);
        what.setEllipsize(TextUtils.TruncateAt.END);
        t.addView(what);
        row.addView(t, ui.fill());
        String act = r.optString("action");
        if (act.equals("server")) {
            // the server's name; red when it is gone (the rule blocks)
            JSONObject srv = r.optJSONObject("server");
            String tag = srv == null ? "?" : srv.optString("tag");
            boolean gone = serverLabel(servers, srv) == null;
            TextView s = ui.mono(gone ? tag + " · " + L.t("блок", "blocked") : tag, 10, gone ? BAD : TEXT);
            s.setSingleLine(true);
            s.setEllipsize(TextUtils.TruncateAt.END);
            s.setMaxWidth(ui.dp(170));
            row.addView(s, ui.beside(ui.dp(6)));
        } else {
            row.addView(ui.mono(actionName(act).toUpperCase(Locale.ROOT), 10,
                    act.equals("direct") ? GOOD : act.equals("block") ? BAD : ACCENT), ui.beside(ui.dp(6)));
        }
        row.setOnClickListener(v -> editRule(i));
        return row;
    }

    private static String summary(JSONObject r) {
        StringBuilder b = new StringBuilder();
        for (String k : new String[]{"domains", "ips", "ports", "processes", "protocols"}) {
            JSONArray arr = r.optJSONArray(k);
            if (arr == null || arr.length() == 0) continue;
            if (b.length() > 0) b.append(" · ");
            b.append(join(arr, ", "));
        }
        if (!r.optString("network").isEmpty()) b.append(b.length() > 0 ? " · " : "").append(r.optString("network"));
        return b.toString();
    }

    private static String actionName(String a) {
        return a.equals("direct") ? L.t("Напрямую", "Direct") : a.equals("block") ? L.t("Блок", "Block")
                : a.equals("server") ? L.t("Сервер", "Server") : L.t("Прокси", "Proxy");
    }

    /** Servers a rule can send traffic through: sub id, tag, label; chains too. */
    private static java.util.List<String[]> ruleServers() {
        java.util.List<String[]> out = new java.util.ArrayList<>();
        try {
            JSONArray subs = new JSONObject(Mobile.status()).optJSONArray("subs");
            for (int i = 0; subs != null && i < subs.length(); i++) {
                JSONObject sub = subs.optJSONObject(i);
                String group = sub.optBoolean("chains") ? L.t("Цепочки", "Chains") : sub.optString("name");
                JSONArray nodes = sub.optJSONArray("nodes");
                for (int j = 0; nodes != null && j < nodes.length(); j++) {
                    String tag = nodes.optJSONObject(j).optString("tag");
                    out.add(new String[]{sub.optString("id"), tag, tag + "  ·  " + group});
                }
            }
        } catch (Exception ignored) {
        }
        return out;
    }

    /** The label of a rule's server, null when it is gone. */
    private static String serverLabel(java.util.List<String[]> servers, JSONObject srv) {
        if (srv == null) return null;
        for (String[] s : servers) {
            if (s[0].equals(srv.optString("sub")) && s[1].equals(srv.optString("tag"))) return s[2];
        }
        return null;
    }

    /** A rule's dialog: name, action, domains, IPs, ports (one per line). */
    private void editRule(int index) {
        JSONObject r;
        try {
            r = index < 0 ? new JSONObject().put("name", "").put("enabled", true).put("action", "direct")
                    : new JSONObject(rules().optJSONObject(index).toString());
        } catch (Exception e) {
            return;
        }
        ScrollView scroll = new ScrollView(a);
        LinearLayout box = ui.vertical();
        box.setPadding(ui.dp(20), ui.dp(8), ui.dp(20), ui.dp(8));
        scroll.addView(box);

        EditText name = ui.input(L.t("Название", "Name"), false);
        name.setText(r.optString("name"));
        box.addView(name);
        String[] action = {r.optString("action", "direct")};
        LinearLayout acts = ui.choices(new String[]{"direct", "proxy", "block", "server"},
                new String[]{actionName("direct"), actionName("proxy"), actionName("block"), actionName("server")}, null);
        // the server a "server" rule sends traffic through (whichever is picked
        // for the rest); kept as it is when gone, until another is chosen
        java.util.List<String[]> servers = ruleServers();
        JSONObject[] server = {r.optJSONObject("server")};
        TextView pick = ui.link("", null);
        Runnable showServer = () -> {
            String label = serverLabel(servers, server[0]);
            pick.setText(L.t("Сервер: ", "Server: ") + (label != null ? label
                    : server[0] != null ? server[0].optString("tag") + L.t(" (нет)", " (gone)") : L.t("выбрать…", "pick…")));
            pick.setVisibility(action[0].equals("server") ? View.VISIBLE : View.GONE);
        };
        pick.setOnClickListener(v -> {
            if (servers.isEmpty()) {
                a.toast(L.t("Сначала добавьте сервер", "Add a server first"));
                return;
            }
            CharSequence[] items = new CharSequence[servers.size()];
            for (int i = 0; i < items.length; i++) items[i] = servers.get(i)[2];
            new AlertDialog.Builder(a).setTitle(L.t("Сервер или цепочка", "Server or chain"))
                    .setItems(items, (d, i) -> {
                        try {
                            server[0] = new JSONObject().put("sub", servers.get(i)[0]).put("tag", servers.get(i)[1]);
                        } catch (Exception ignored) {
                        }
                        showServer.run();
                    }).show();
        });
        for (int i = 0; i < acts.getChildCount(); i++) {
            View btn = acts.getChildAt(i);
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f);
            lp.leftMargin = i == 0 ? 0 : ui.dp(6);
            btn.setLayoutParams(lp); // four in a row: equal widths
            btn.setPadding(ui.dp(4), ui.dp(10), ui.dp(4), ui.dp(10));
            btn.setOnClickListener(v -> {
                action[0] = (String) v.getTag();
                ui.mark(acts, action[0]);
                showServer.run();
            });
        }
        ui.mark(acts, action[0]);
        box.addView(acts, ui.below(ui.dp(10)));
        box.addView(pick, ui.below(ui.dp(6)));
        showServer.run();

        EditText domains = field(box, L.t("Домены", "Domains"), "youtube.com\ngeosite:category-ru\nrf-geosite:ru-blocked\nkeyword:google\nlist:mylist", r, "domains");
        EditText ips = field(box, L.t("IP и подсети", "IPs and subnets"), "1.1.1.1\n10.0.0.0/8\ngeoip:ru\nlist:mylist", r, "ips");
        EditText ports = field(box, L.t("Порты", "Ports"), "443\n6881-6889", r, "ports");

        AlertDialog.Builder b = new AlertDialog.Builder(a)
                .setTitle(index < 0 ? L.t("Новое правило", "New rule") : L.t("Правило", "Rule"))
                .setView(scroll)
                .setPositiveButton("OK", (d, w) -> {
                    if (action[0].equals("server") && server[0] == null) {
                        a.toast(L.t("Не выбран сервер", "No server picked"));
                        return;
                    }
                    put(r, "name", name.getText().toString().trim());
                    put(r, "action", action[0]);
                    if (action[0].equals("server")) put(r, "server", server[0]);
                    else r.remove("server");
                    put(r, "domains", lines(domains));
                    put(r, "ips", lines(ips));
                    put(r, "ports", lines(ports));
                    try {
                        if (index < 0) rules().put(r);
                        else rules().put(index, r);
                    } catch (Exception ignored) {
                    }
                    drawRules();
                })
                .setNegativeButton(L.t("Отмена", "Cancel"), null);
        if (index >= 0) b.setNeutralButton(L.t("Удалить", "Delete"), (d, w) -> {
            rules().remove(index);
            drawRules();
        });
        b.show();
    }

    private EditText field(LinearLayout box, String label, String hint, JSONObject r, String key) {
        box.addView(ui.label(label), ui.below(ui.dp(12)));
        EditText e = ui.input(hint, true);
        e.setMinLines(2);
        e.setMaxLines(6);
        e.setText(join(r.optJSONArray(key), "\n"));
        box.addView(e, ui.below(ui.dp(4)));
        return e;
    }

    /** One entry per line (commas too), empty ones dropped. */
    private static JSONArray lines(EditText e) {
        JSONArray out = new JSONArray();
        for (String s : e.getText().toString().split("[\\n,]")) {
            if (!s.trim().isEmpty()) out.put(s.trim());
        }
        return out;
    }

    private CheckBox checkbox(String text, boolean checked) {
        CheckBox c = new CheckBox(a);
        c.setText(text);
        c.setTextColor(TEXT);
        c.setChecked(checked);
        c.setButtonTintList(android.content.res.ColorStateList.valueOf(ACCENT));
        return c;
    }

    private static void put(JSONObject o, String k, Object v) {
        try {
            o.put(k, v);
        } catch (Exception ignored) {
        }
    }

    interface OnText {
        void text(String s);
    }

    static final class SimpleWatcher implements android.text.TextWatcher {
        private final OnText f;

        SimpleWatcher(OnText f) {
            this.f = f;
        }

        public void beforeTextChanged(CharSequence s, int a, int b, int c) {
        }

        public void onTextChanged(CharSequence s, int a, int b, int c) {
        }

        public void afterTextChanged(android.text.Editable e) {
            f.text(e.toString());
        }
    }
}
