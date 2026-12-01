package app.hermes.common;

import android.os.Handler;
import android.os.Looper;

/** Connection state shared by the service and the screen (one process). */
public final class State {
    public static final int DISCONNECTED = 0, CONNECTING = 1, CONNECTED = 2, FAILED = 3;

    public interface Listener {
        void onState(int state, String error);
    }

    private static int state = DISCONNECTED;
    private static String error;
    private static Listener listener;
    private static final Handler main = new Handler(Looper.getMainLooper());

    public static synchronized int get() {
        return state;
    }

    public static synchronized String error() {
        return error;
    }

    public static void set(int s, String err) {
        Listener l;
        synchronized (State.class) {
            state = s;
            error = err;
            l = listener;
        }
        if (l != null) main.post(() -> l.onState(s, err));
    }

    public static synchronized void listen(Listener l) {
        listener = l;
    }

    private State() {
    }
}
