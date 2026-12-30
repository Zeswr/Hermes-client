package app.hermes.common;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.BitmapShader;
import android.graphics.Canvas;
import android.graphics.ColorFilter;
import android.graphics.Paint;
import android.graphics.PixelFormat;
import android.graphics.Rect;
import android.graphics.RectF;
import android.graphics.Shader;
import android.graphics.drawable.Drawable;
import android.text.SpannableStringBuilder;
import android.text.Spanned;
import android.text.style.ImageSpan;
import android.util.TypedValue;

import java.io.IOException;
import java.io.InputStream;
import java.util.HashMap;
import java.util.Map;

/**
 * Country flags as the PC shows them: the same pictures (assets/flags, drawn
 * from the PC's SVGs by tools/flags), corners rounded by a sixth of the
 * height and a faint light edge, set in a line of text. T1 is the Tor network.
 */
public final class Flags {
    private static final Map<String, Bitmap> cache = new HashMap<>();

    private Flags() {
    }

    private static Bitmap bitmap(Context c, String code) {
        if (code == null || !code.matches("[A-Z]{2}|T1")) return null;
        synchronized (cache) {
            if (cache.containsKey(code)) return cache.get(code);
            Bitmap b = null;
            try (InputStream in = c.getAssets().open("flags/" + code + ".png")) {
                b = BitmapFactory.decodeStream(in);
            } catch (IOException ignored) {
            }
            cache.put(code, b);
            return b;
        }
    }

    /**
     * Appends the flag of code to b, sized for text of sp, and two spaces;
     * the code itself when there's no picture for it.
     */
    public static void append(Context c, SpannableStringBuilder b, String code, float sp) {
        if (code == null || code.isEmpty()) return;
        Bitmap bmp = bitmap(c, code);
        if (bmp == null) {
            b.append(code).append("  ");
            return;
        }
        float px = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_SP, sp * 0.8f, c.getResources().getDisplayMetrics());
        int h = Math.round(px);
        Drawable d = new Rounded(bmp, c.getResources().getDisplayMetrics().density);
        d.setBounds(0, 0, h * 3 / 2, h);
        int at = b.length();
        b.append('￼'); // the object replacement character, under the image
        b.setSpan(new Centered(d), at, at + 1, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        b.append("  ");
    }

    /** text with the flag of code before it. */
    public static CharSequence with(Context c, String code, CharSequence text, float sp) {
        SpannableStringBuilder b = new SpannableStringBuilder();
        append(c, b, code, sp);
        return b.append(text);
    }

    /** The picture with rounded corners and a 1dp edge of 8% white, as on the PC. */
    private static final class Rounded extends Drawable {
        private final Paint fill = new Paint(Paint.ANTI_ALIAS_FLAG | Paint.FILTER_BITMAP_FLAG);
        private final Paint edge = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Bitmap bmp;
        private final float density;

        Rounded(Bitmap bmp, float density) {
            this.bmp = bmp;
            this.density = density;
            fill.setShader(new BitmapShader(bmp, Shader.TileMode.CLAMP, Shader.TileMode.CLAMP));
            edge.setStyle(Paint.Style.STROKE);
            edge.setStrokeWidth(density);
            edge.setColor(0x14FFFFFF);
        }

        @Override
        protected void onBoundsChange(Rect r) {
            android.graphics.Matrix m = new android.graphics.Matrix();
            m.setScale((float) r.width() / bmp.getWidth(), (float) r.height() / bmp.getHeight());
            m.postTranslate(r.left, r.top);
            fill.getShader().setLocalMatrix(m);
        }

        @Override
        public void draw(Canvas canvas) {
            RectF r = new RectF(getBounds());
            float radius = r.height() / 6;
            canvas.drawRoundRect(r, radius, radius, fill);
            r.inset(-density / 2, -density / 2); // the edge just outside, like box-shadow 0 0 0 1px
            canvas.drawRoundRect(r, radius + density / 2, radius + density / 2, edge);
        }

        @Override
        public void setAlpha(int alpha) {
            fill.setAlpha(alpha);
        }

        @Override
        public void setColorFilter(ColorFilter cf) {
            fill.setColorFilter(cf);
        }

        @Override
        public int getOpacity() {
            return PixelFormat.TRANSLUCENT;
        }
    }

    /** An image in a line of text, centred on the letters. */
    private static final class Centered extends ImageSpan {
        Centered(Drawable d) {
            super(d);
        }

        @Override
        public void draw(Canvas canvas, CharSequence text, int start, int end, float x,
                         int top, int y, int bottom, Paint paint) {
            Drawable d = getDrawable();
            Paint.FontMetricsInt fm = paint.getFontMetricsInt();
            int dy = y + (fm.ascent + fm.descent) / 2 - d.getBounds().height() / 2;
            canvas.save();
            canvas.translate(x, dy);
            d.draw(canvas);
            canvas.restore();
        }
    }
}
