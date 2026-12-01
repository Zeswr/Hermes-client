package app.hermes.phone;

import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.graphics.drawable.Drawable;
import android.text.Editable;
import android.text.TextUtils;
import android.text.TextWatcher;
import android.view.View;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Collections;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;

import app.hermes.common.L;
import app.hermes.mobile.Mobile;

import static app.hermes.phone.Ui.*;

/**
 * Which apps use the VPN: all, all but the ticked ones (bypass), or only
 * the ticked ones. Changes apply at once (a running VPN restarts).
 */
final class AppsView {
    private final PhoneActivity a;
    private final Ui ui;
    private LinearLayout modes, list;
    private TextView hint, count;
    private EditText search;
    private boolean systemApps;
    private TextView systemToggle;

    private String mode = "";
    private final Set<String> picked = new HashSet<>();
    private List<App> apps; // loaded once, in the background
    private boolean loaded, loading;
    private String drawn = "";

    static final class App {
        String pkg, name;
        boolean system;
        Drawable icon;
    }

    AppsView(PhoneActivity a) {
        this.a = a;
        this.ui = a.ui;
    }

    View view() {
        LinearLayout col = ui.vertical();
        col.setPadding(ui.dp(14), ui.dp(14), ui.dp(14), 0);

        LinearLayout card = ui.card();
        card.addView(ui.label(L.t("Приложения через VPN", "Apps through the VPN")));
        modes = ui.choices(new String[]{"", "bypass", "only"},
                new String[]{L.t("Все", "All"), L.t("Кроме", "Bypass"), L.t("Только", "Only")},
                v -> setMode((String) v.getTag()));
        card.addView(modes, ui.below(ui.dp(10)));
        hint = ui.text("", 13, MUTED);
        card.addView(hint, ui.below(ui.dp(8)));
        col.addView(card);

        LinearLayout tools = ui.horizontal();
        search = ui.input(L.t("Поиск", "Search"), false);
        search.addTextChangedListener(new TextWatcher() {
            public void beforeTextChanged(CharSequence s, int st, int c, int af) {
            }

            public void onTextChanged(CharSequence s, int st, int b, int c) {
            }

            public void afterTextChanged(Editable e) {
                drawList();
            }
        });
        tools.addView(search, ui.fill());
        systemToggle = ui.link("", v -> {
            systemApps = !systemApps;
            drawList();
        });
        tools.addView(systemToggle, ui.beside(ui.dp(6)));
        col.addView(tools, ui.below(ui.dp(12)));
        count = ui.mono("", 11, DIM);
        col.addView(count, ui.below(ui.dp(6)));

        ScrollView scroll = new ScrollView(a);
        list = ui.vertical();
        list.setPadding(0, 0, 0, ui.dp(20));
        scroll.addView(list);
        col.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        return col;
    }

    void render(JSONObject r) {
        mode = r.optString("apps_mode");
        picked.clear();
        JSONArray list = r.optJSONArray("apps");
        for (int i = 0; list != null && i < list.length(); i++) picked.add(list.optString(i));
        ui.mark(modes, mode);
        hint.setText(mode.equals("bypass")
                ? L.t("Отмеченные приложения идут напрямую, остальные — через VPN.",
                "The ticked apps go direct, the rest through the VPN.")
                : mode.equals("only")
                ? L.t("Через VPN идут только отмеченные приложения.", "Only the ticked apps go through the VPN.")
                : L.t("Все приложения идут через VPN (дальше решает профиль роутинга).",
                "Every app goes through the VPN (then the routing profile decides)."));
        if (!loaded) load();
        else drawList();
    }

    private void load() {
        if (loading) return;
        loading = true;
        count.setText(L.t("Загружаю список…", "Loading apps…"));
        new Thread(() -> {
            PackageManager pm = a.getPackageManager();
            Set<String> launchable = new HashSet<>();
            Intent main = new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER);
            for (ResolveInfo ri : pm.queryIntentActivities(main, 0)) launchable.add(ri.activityInfo.packageName);
            List<App> out = new ArrayList<>();
            for (ApplicationInfo ai : pm.getInstalledApplications(0)) {
                if (ai.packageName.equals(a.getPackageName())) continue;
                App app = new App();
                app.pkg = ai.packageName;
                app.name = String.valueOf(ai.loadLabel(pm));
                app.system = (ai.flags & ApplicationInfo.FLAG_SYSTEM) != 0 && !launchable.contains(ai.packageName);
                try {
                    app.icon = ai.loadIcon(pm);
                } catch (Exception ignored) {
                }
                out.add(app);
            }
            Collections.sort(out, (x, y) -> x.name.compareToIgnoreCase(y.name));
            a.main.post(() -> {
                apps = out;
                loaded = true;
                loading = false;
                drawn = "";
                drawList();
            });
        }).start();
    }

    private void drawList() {
        if (apps == null) return;
        systemToggle.setText((systemApps ? L.t("Скрыть системные", "Hide system") : L.t("Системные", "System"))
                .toUpperCase(Locale.ROOT));
        String q = search.getText().toString().trim().toLowerCase(Locale.ROOT);
        String key = q + systemApps + mode + new ArrayList<>(picked) + L.en;
        if (key.equals(drawn)) return;
        drawn = key;
        list.removeAllViews();
        boolean off = mode.isEmpty();
        // the ticked ones first, then by name
        List<App> shown = new ArrayList<>();
        for (App app : apps) {
            if (!systemApps && app.system && !picked.contains(app.pkg)) continue;
            if (!q.isEmpty() && !app.name.toLowerCase(Locale.ROOT).contains(q) && !app.pkg.contains(q)) continue;
            shown.add(app);
        }
        Collections.sort(shown, (x, y) -> Boolean.compare(!picked.contains(x.pkg), !picked.contains(y.pkg)));
        count.setText(L.t("Отмечено: ", "Ticked: ") + picked.size() + "  ·  " + L.t("показано: ", "shown: ") + shown.size());
        for (App app : shown) list.addView(row(app, off), ui.below(ui.dp(4)));
    }

    private View row(App app, boolean off) {
        LinearLayout row = ui.horizontal();
        row.setPadding(ui.dp(10), ui.dp(8), ui.dp(6), ui.dp(8));
        row.setBackground(ui.pressable(ui.box(picked.contains(app.pkg) && !off ? ACCENT_SOFT : SURFACE, BORDER, 1, 10)));
        ImageView icon = new ImageView(a);
        if (app.icon != null) icon.setImageDrawable(app.icon);
        row.addView(icon, new LinearLayout.LayoutParams(ui.dp(34), ui.dp(34)));
        LinearLayout t = ui.vertical();
        TextView name = ui.text(app.name, 15, TEXT);
        name.setSingleLine(true);
        name.setEllipsize(TextUtils.TruncateAt.END);
        t.addView(name);
        TextView pkg = ui.mono(app.pkg, 10, DIM);
        pkg.setSingleLine(true);
        pkg.setEllipsize(TextUtils.TruncateAt.MIDDLE);
        t.addView(pkg);
        LinearLayout.LayoutParams tp = ui.fill();
        tp.leftMargin = ui.dp(12);
        row.addView(t, tp);
        CheckBox box = new CheckBox(a);
        box.setChecked(picked.contains(app.pkg));
        box.setButtonTintList(android.content.res.ColorStateList.valueOf(ACCENT));
        box.setClickable(false);
        row.addView(box);
        row.setAlpha(off ? 0.5f : 1f);
        row.setOnClickListener(v -> {
            if (off) {
                a.toast(L.t("Сначала выберите «Кроме» или «Только»", "Pick «Bypass» or «Only» first"));
                return;
            }
            if (!picked.remove(app.pkg)) picked.add(app.pkg);
            save(mode);
        });
        return row;
    }

    private void setMode(String m) {
        if (!m.isEmpty() && picked.isEmpty()) {
            a.toast(L.t("Теперь отметьте приложения", "Now tick the apps"));
        }
        save(m);
    }

    private void save(String m) {
        JSONArray arr = new JSONArray();
        for (String p : picked) arr.put(p);
        mode = m;
        ui.mark(modes, m);
        drawList();
        a.run(() -> Mobile.setApps(m, arr.toString()), null);
    }
}
