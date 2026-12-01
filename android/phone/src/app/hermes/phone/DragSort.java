package app.hermes.phone;

import android.os.Handler;
import android.os.Looper;
import android.view.HapticFeedbackConstants;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewConfiguration;
import android.view.ViewGroup;

import java.util.ArrayList;
import java.util.IdentityHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;

/**
 * Reorders the children of a vertical layout with a finger: hold an item,
 * then drag it; let go without moving and its long-press action runs instead
 * (the menu). A tap stays a tap. Only the items added here move; other
 * children (a header, the "Auto" row) stay where they are.
 */
final class DragSort {
    /** Set while any item is dragged: the list must not be redrawn under the finger. */
    static boolean active;

    private final ViewGroup box;
    private final Consumer<List<String>> onDrop;
    private final Map<View, String> ids = new IdentityHashMap<>();
    private final Handler main = new Handler(Looper.getMainLooper());

    DragSort(ViewGroup box, Consumer<List<String>> onDrop) {
        this.box = box;
        this.onDrop = onDrop;
    }

    /**
     * item moves when its handle is held (the item itself for a row, the
     * header for a group); longPress runs on a hold released in place.
     */
    void add(View item, View handle, String id, Runnable longPress) {
        ids.put(item, id);
        int slop = ViewConfiguration.get(item.getContext()).getScaledTouchSlop();
        int hold = ViewConfiguration.getLongPressTimeout();
        handle.setLongClickable(false);
        handle.setOnTouchListener(new View.OnTouchListener() {
            float downY, lastY;
            boolean armed, moved, cancelled;
            List<String> before;
            final Runnable arm = () -> {
                armed = true;
                handle.setPressed(false);
                handle.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
                item.animate().scaleX(1.02f).scaleY(1.02f).alpha(0.9f).setDuration(120).start();
                item.setElevation(item.getResources().getDisplayMetrics().density * 8);
                handle.getParent().requestDisallowInterceptTouchEvent(true);
            };

            @Override
            public boolean onTouch(View v, MotionEvent e) {
                switch (e.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        downY = lastY = e.getRawY();
                        armed = moved = cancelled = false;
                        before = order();
                        handle.setPressed(true);
                        main.postDelayed(arm, hold);
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        float y = e.getRawY();
                        if (!armed) {
                            if (Math.abs(y - downY) > slop) { // a scroll: let the list have it
                                main.removeCallbacks(arm);
                                handle.setPressed(false);
                                cancelled = true;
                                return false;
                            }
                            return true;
                        }
                        if (!moved && Math.abs(y - downY) > slop) {
                            moved = true;
                            active = true;
                        }
                        if (moved) drag(item, y - lastY);
                        lastY = y;
                        return true;
                    case MotionEvent.ACTION_UP:
                    case MotionEvent.ACTION_CANCEL:
                        main.removeCallbacks(arm);
                        handle.setPressed(false);
                        boolean up = e.getActionMasked() == MotionEvent.ACTION_UP;
                        if (armed) {
                            drop(item);
                            if (moved) {
                                active = false;
                                List<String> after = order();
                                if (!after.equals(before)) onDrop.accept(after);
                            } else if (up && longPress != null) {
                                longPress.run();
                            }
                        } else if (up && !cancelled) {
                            handle.performClick();
                        }
                        armed = moved = false;
                        return true;
                }
                return false;
            }
        });
    }

    /** The item follows the finger and changes places with a neighbour it passes halfway. */
    private void drag(View item, float dy) {
        item.setTranslationY(item.getTranslationY() + dy);
        if (box.isLayoutRequested()) return; // places from the last swap aren't laid out yet
        int i = box.indexOfChild(item);
        float mid = item.getTop() + item.getTranslationY() + item.getHeight() / 2f;
        View prev = i > 0 ? box.getChildAt(i - 1) : null;
        View next = i < box.getChildCount() - 1 ? box.getChildAt(i + 1) : null;
        if (next != null && ids.containsKey(next) && mid > next.getTop() + next.getHeight() / 2f) {
            swap(item, i, i + 1, next);
        } else if (prev != null && ids.containsKey(prev) && mid < prev.getTop() + prev.getHeight() / 2f) {
            swap(item, i, i - 1, prev);
        }
    }

    private void swap(View item, int from, int to, View other) {
        // where the item is on screen stays; the layout under it changes
        float shift = to > from ? other.getHeight() + gap(item, other) : -(other.getHeight() + gap(item, other));
        ViewGroup.LayoutParams lp = item.getLayoutParams(), olp = other.getLayoutParams();
        // the neighbour moves to the other side, not the held item: a view taken
        // out of its parent loses the touch (the drag would end after one place)
        box.removeView(other);
        box.addView(other, from, olp); // before the item when it was below, after it when above
        // the margins go with the places, not the views: the first item has none above
        item.setLayoutParams(olp);
        other.setLayoutParams(lp);
        item.setTranslationY(item.getTranslationY() - shift);
    }

    private static float gap(View a, View b) {
        return Math.abs(a.getTop() < b.getTop() ? b.getTop() - a.getBottom() : a.getTop() - b.getBottom());
    }

    private void drop(View item) {
        item.animate().translationY(0).scaleX(1f).scaleY(1f).alpha(1f).setDuration(120).start();
        item.setElevation(0);
    }

    private List<String> order() {
        List<String> out = new ArrayList<>();
        for (int i = 0; i < box.getChildCount(); i++) {
            String id = ids.get(box.getChildAt(i));
            if (id != null) out.add(id);
        }
        return out;
    }
}
