package app.hermes.common;

/** The screen's language: English (default) or Russian, set from Go's state. */
public final class L {
    public static volatile boolean en = true;

    public static String t(String ru, String en) {
        return L.en ? en : ru;
    }

    private L() {
    }
}
