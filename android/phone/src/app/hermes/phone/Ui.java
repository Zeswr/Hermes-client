package app.hermes.phone;

import android.content.Context;
import android.content.res.ColorStateList;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.text.InputType;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;

import java.util.Locale;

import app.hermes.common.L;

/** Building blocks in the Windows app's look (internal/gui/frontend/style.css). */
final class Ui {
    static final int BG = 0xFF070707, SURFACE = 0xFF0C0C0C, SURFACE2 = 0xFF131313, BORDER = 0xFF1F1F1F,
            TEXT = 0xFFE7E5E1, MUTED = 0xFF8A8782, DIM = 0xFF55524E,
            ACCENT = 0xFFF7931A, ACCENT_SOFT = 0xFF1A1208, ACCENT_LINE = 0xFF8C5711, ON_ACCENT = 0xFF120A00,
            GOOD = 0xFF8FBF7A, BAD = 0xFFE5604D;

    private final Context c;
    private final float density;

    Ui(Context c) {
        this.c = c;
        this.density = c.getResources().getDisplayMetrics().density;
    }

    int dp(int v) {
        return Math.round(v * density);
    }

    TextView text(String s, int sp, int color) {
        TextView t = new TextView(c);
        t.setText(s);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setTextColor(color);
        return t;
    }

    TextView bold(String s, int sp, int color) {
        TextView t = text(s, sp, color);
        t.setTypeface(Typeface.DEFAULT_BOLD);
        return t;
    }

    TextView mono(String s, int sp, int color) {
        TextView t = text(s, sp, color);
        t.setTypeface(Typeface.MONOSPACE);
        return t;
    }

    /** The small caps labels: ПОДКЛЮЧЕНИЕ, СКАЧИВАНИЕ… */
    TextView label(String s) {
        TextView t = mono(s.toUpperCase(Locale.ROOT), 11, MUTED);
        t.setLetterSpacing(0.16f);
        return t;
    }

    GradientDrawable box(int fill, int stroke, int strokeDp, int radiusDp) {
        GradientDrawable d = new GradientDrawable();
        d.setColor(fill);
        d.setCornerRadius(dp(radiusDp));
        if (strokeDp > 0) d.setStroke(dp(strokeDp), stroke);
        return d;
    }

    /** A touch ripple over a background. */
    RippleDrawable pressable(GradientDrawable bg) {
        return new RippleDrawable(ColorStateList.valueOf(0x33F7931A), bg, null);
    }

    GradientDrawable circle(int color) {
        GradientDrawable d = new GradientDrawable();
        d.setShape(GradientDrawable.OVAL);
        d.setColor(color);
        return d;
    }

    LinearLayout vertical() {
        LinearLayout l = new LinearLayout(c);
        l.setOrientation(LinearLayout.VERTICAL);
        return l;
    }

    LinearLayout horizontal() {
        LinearLayout l = new LinearLayout(c);
        l.setOrientation(LinearLayout.HORIZONTAL);
        l.setGravity(Gravity.CENTER_VERTICAL);
        return l;
    }

    LinearLayout card() {
        LinearLayout l = vertical();
        l.setBackground(box(SURFACE, BORDER, 1, 12));
        l.setPadding(dp(16), dp(14), dp(16), dp(14));
        return l;
    }

    /** Full width, below the previous view. */
    LinearLayout.LayoutParams below(int top) {
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        p.topMargin = top;
        return p;
    }

    /** Its own width, right of the previous view. */
    LinearLayout.LayoutParams beside(int left) {
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        p.leftMargin = left;
        return p;
    }

    LinearLayout.LayoutParams fill() {
        return new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1);
    }

    private Button base(String label, int sp) {
        Button b = new Button(c);
        b.setText(label.toUpperCase(Locale.ROOT));
        b.setAllCaps(false);
        b.setTypeface(Typeface.MONOSPACE);
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        b.setLetterSpacing(0.12f);
        b.setMinHeight(0);
        b.setMinimumHeight(0);
        b.setMinWidth(0);
        b.setMinimumWidth(0);
        b.setStateListAnimator(null);
        return b;
    }

    /** The main button: filled orange. */
    Button primary(String label, View.OnClickListener onClick) {
        Button b = base(label, 14);
        b.setTypeface(Typeface.create(Typeface.MONOSPACE, Typeface.BOLD));
        b.setTextColor(ON_ACCENT);
        b.setBackground(pressable(box(ACCENT, ACCENT, 1, 10)));
        b.setPadding(dp(18), dp(14), dp(18), dp(14));
        b.setOnClickListener(onClick);
        return b;
    }

    /** Secondary: the surface colour, light text. */
    Button secondary(String label, View.OnClickListener onClick) {
        Button b = base(label, 12);
        b.setTextColor(TEXT);
        b.setBackground(pressable(box(SURFACE2, BORDER, 1, 8)));
        b.setPadding(dp(14), dp(10), dp(14), dp(10));
        b.setOnClickListener(onClick);
        return b;
    }

    /** ОБНОВИТЬ, ДОБАВИТЬ: orange mono links. */
    Button link(String label, View.OnClickListener onClick) {
        Button b = base(label, 12);
        b.setTextColor(ACCENT);
        b.setBackground(pressable(box(0, 0, 0, 8)));
        b.setPadding(dp(10), dp(8), dp(10), dp(8));
        b.setOnClickListener(onClick);
        return b;
    }

    /** A row of buttons, one picked (see mark). */
    LinearLayout choices(String[] values, String[] labels, View.OnClickListener onClick) {
        LinearLayout row = horizontal();
        for (int i = 0; i < values.length; i++) {
            Button b = base(labels[i], 12);
            b.setPadding(dp(12), dp(10), dp(12), dp(10));
            b.setTag(values[i]);
            b.setOnClickListener(onClick);
            row.addView(b, i == 0 ? beside(0) : beside(dp(8)));
        }
        return row;
    }

    void mark(LinearLayout row, String value) {
        for (int i = 0; i < row.getChildCount(); i++) {
            Button b = (Button) row.getChildAt(i);
            boolean on = b.getTag().equals(value);
            b.setTextColor(on ? ON_ACCENT : TEXT);
            b.setBackground(pressable(box(on ? ACCENT : SURFACE2, on ? ACCENT : BORDER, 1, 8)));
        }
    }

    EditText input(String hint, boolean multiline) {
        EditText e = new EditText(c);
        e.setHint(hint);
        e.setHintTextColor(DIM);
        e.setTextColor(TEXT);
        e.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14);
        e.setBackground(box(SURFACE2, BORDER, 1, 8));
        e.setPadding(dp(12), dp(10), dp(12), dp(10));
        if (multiline) {
            e.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE
                    | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
            e.setMinLines(3);
            e.setGravity(Gravity.TOP | Gravity.START);
            e.setTypeface(Typeface.MONOSPACE);
        } else {
            e.setSingleLine(true);
        }
        return e;
    }

    /** The country's flag emoji from its code ("DE" -> regional indicators). */
    /** Appends the flag of code (the PC's picture) to b, sized for text of sp. */
    void flag(android.text.SpannableStringBuilder b, String code, int sp) {
        app.hermes.common.Flags.append(c, b, code, sp);
    }

    /** text with the flag of code before it. */
    CharSequence withFlag(String code, String text, int sp) {
        return app.hermes.common.Flags.with(c, code, text, sp);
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

    static String speed(long bps) {
        return bytes(bps) + L.t("/с", "/s");
    }
}
