package app.hermes.common;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.os.Handler;
import android.os.Looper;
import android.provider.MediaStore;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONObject;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;

import app.hermes.mobile.Mobile;

/**
 * Updates from the GitHub releases: a check at start (at most twice a day)
 * and from Settings. Hermes doesn't install apps itself (Play Protect calls
 * apps that may do it "harmful"): the phone opens the new apk's link in the
 * browser; the TV, usually without one, downloads it (checked on the Go
 * side) into Download for a file manager to install.
 */
public final class Updater {
    private static final long EVERY = 12 * 60 * 60 * 1000L;

    private final Activity a;
    private final String app; // "phone" or "tv"
    private final Handler main = new Handler(Looper.getMainLooper());
    private boolean busy;

    public Updater(Activity a, String app) {
        this.a = a;
        this.app = app;
    }

    /** The app's own version: "1.0.0". */
    public static String version(Context c) {
        try {
            return c.getPackageManager().getPackageInfo(c.getPackageName(), 0).versionName;
        } catch (Exception e) {
            return "";
        }
    }

    private SharedPreferences prefs() {
        return a.getSharedPreferences("update", Context.MODE_PRIVATE);
    }

    /** At start: checks unless it did within 12 hours; offers a newer version. */
    public void auto() {
        long last = prefs().getLong("checked", 0);
        if (System.currentTimeMillis() - last < EVERY) return;
        check(null);
    }

    public interface Status {
        void show(String line);
    }

    /**
     * Checks now. status, if set, gets a line for the Settings screen
     * ("This is the latest version", an error...).
     */
    public void check(Status status) {
        if (busy) return;
        busy = true;
        if (status != null) status.show(L.t("Проверка…", "Checking…"));
        new Thread(() -> {
            String found = null, err = null;
            try {
                found = Mobile.updateCheck(version(a), app);
                prefs().edit().putLong("checked", System.currentTimeMillis()).apply();
            } catch (Exception e) {
                err = capitalize(e.getMessage());
            }
            String f = found, e = err;
            main.post(() -> {
                busy = false;
                if (a.isFinishing()) return;
                if (e != null) {
                    if (status != null) status.show(e);
                    return;
                }
                if (f == null || f.isEmpty()) {
                    if (status != null) status.show(L.t("Это последняя версия.", "This is the latest version."));
                    return;
                }
                try {
                    JSONObject o = new JSONObject(f);
                    String v = o.getString("version");
                    if (status != null) status.show(available(v));
                    offer(v, o.optString("page"), o.getString("url"), o.getString("name"));
                } catch (Exception ignored) {
                }
            });
        }).start();
    }

    private static String available(String v) {
        return L.t("Доступен Hermes ", "Hermes ") + v + L.t("", " is available");
    }

    private boolean opens(Intent i) {
        return i.resolveActivity(a.getPackageManager()) != null;
    }

    private void offer(String v, String page, String url, String name) {
        Intent download = new Intent(Intent.ACTION_VIEW, Uri.parse(url));
        boolean browser = app.equals("phone") && opens(download);
        AlertDialog.Builder b = new AlertDialog.Builder(a)
                .setTitle(available(v))
                .setMessage(browser
                        ? L.t("Новая версия скачается в браузере; откройте файл и установите, как в первый раз.",
                        "The new version downloads in the browser; open the file and install it as the first time.")
                        : L.t("Hermes скачает её в папку «Download»; затем откройте файл файловым менеджером и установите, как в первый раз.",
                        "Hermes downloads it into the Download folder; then open the file with a file manager and install it as the first time."))
                .setPositiveButton(L.t("Скачать", "Download"), (d, w) -> {
                    if (browser) a.startActivity(download);
                    else download(name);
                })
                .setNegativeButton(L.t("Позже", "Later"), null);
        Intent notes = new Intent(Intent.ACTION_VIEW, Uri.parse(page));
        if (!page.isEmpty() && opens(notes)) {
            b.setNeutralButton(L.t("Что нового", "What's new"), (d, w) -> a.startActivity(notes));
        }
        b.show();
    }

    /** Downloads the apk (checked against its SHA-256) and puts it in Download. */
    private void download(String name) {
        ProgressBar bar = new ProgressBar(a, null, android.R.attr.progressBarStyleHorizontal);
        bar.setMax(100);
        TextView text = new TextView(a);
        text.setText(L.t("Скачивание…", "Downloading…"));
        LinearLayout box = new LinearLayout(a);
        box.setOrientation(LinearLayout.VERTICAL);
        int pad = (int) (20 * a.getResources().getDisplayMetrics().density);
        box.setPadding(pad, pad, pad, pad / 2);
        box.addView(text);
        box.addView(bar);
        AlertDialog progress = new AlertDialog.Builder(a).setView(box).setCancelable(false).show();
        Runnable tick = new Runnable() {
            @Override
            public void run() {
                if (!progress.isShowing()) return;
                bar.setProgress((int) Mobile.updateProgress());
                main.postDelayed(this, 200);
            }
        };
        main.post(tick);
        new Thread(() -> {
            String err = null, where = null;
            File dir = new File(a.getCacheDir(), "update");
            try {
                deleteAll(dir);
                //noinspection ResultOfMethodCallIgnored
                dir.mkdirs();
                File apk = new File(Mobile.updateDownload(dir.getPath()));
                where = save(apk, name);
            } catch (Exception e) {
                err = capitalize(e.getMessage());
            } finally {
                deleteAll(dir);
            }
            String e = err, w = where;
            main.post(() -> {
                progress.dismiss();
                if (a.isFinishing()) return;
                if (e != null) {
                    Toast.makeText(a, e, Toast.LENGTH_LONG).show();
                    return;
                }
                new AlertDialog.Builder(a)
                        .setTitle(L.t("Скачано", "Downloaded"))
                        .setMessage(L.t("Сохранено: ", "Saved: ") + w + "\n\n"
                                + L.t("Откройте его файловым менеджером (например, тем, которым ставили Hermes) и установите поверх.",
                                "Open it with a file manager (for example the one Hermes was installed with) and install it over this version."))
                        .setPositiveButton("OK", null)
                        .show();
            });
        }).start();
    }

    /** Copies apk into the shared Download folder; returns where it is, for the user. */
    private String save(File apk, String name) throws IOException {
        if (Build.VERSION.SDK_INT >= 29) {
            ContentResolver r = a.getContentResolver();
            ContentValues v = new ContentValues();
            v.put(MediaStore.Downloads.DISPLAY_NAME, name);
            v.put(MediaStore.Downloads.MIME_TYPE, "application/vnd.android.package-archive");
            v.put(MediaStore.Downloads.IS_PENDING, 1);
            Uri uri = r.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, v);
            if (uri == null) throw new IOException(L.t("нет доступа к папке Download", "no access to the Download folder"));
            try (InputStream in = new FileInputStream(apk); OutputStream out = r.openOutputStream(uri)) {
                if (out == null) throw new IOException(L.t("нет доступа к папке Download", "no access to the Download folder"));
                copy(in, out);
            } catch (IOException e) {
                r.delete(uri, null, null);
                throw e;
            }
            v.clear();
            v.put(MediaStore.Downloads.IS_PENDING, 0);
            r.update(uri, v, null, null);
            return "Download/" + name;
        }
        // Android 8 and 9: the app's own folder on the shared storage
        File dir = a.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS);
        if (dir == null) throw new IOException(L.t("нет общей памяти", "no shared storage"));
        File out = new File(dir, name);
        try (InputStream in = new FileInputStream(apk); OutputStream o = new FileOutputStream(out)) {
            copy(in, o);
        }
        return out.getPath();
    }

    private static void copy(InputStream in, OutputStream out) throws IOException {
        byte[] buf = new byte[1 << 16];
        for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
    }

    private static String capitalize(String s) {
        return s == null || s.isEmpty() ? s : Character.toUpperCase(s.charAt(0)) + s.substring(1);
    }

    private static void deleteAll(File dir) {
        File[] files = dir.listFiles();
        if (files == null) return;
        for (File f : files) {
            //noinspection ResultOfMethodCallIgnored
            f.delete();
        }
    }
}
