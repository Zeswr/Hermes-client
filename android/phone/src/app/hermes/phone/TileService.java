package app.hermes.phone;

import android.content.Intent;
import android.net.VpnService;
import android.os.Handler;
import android.os.Looper;
import android.service.quicksettings.Tile;

import app.hermes.common.HermesVpnService;
import app.hermes.common.L;
import app.hermes.common.State;
import app.hermes.mobile.Mobile;

/** The quick settings tile: connect and disconnect from the shade. */
public class TileService extends android.service.quicksettings.TileService {
    private final Handler main = new Handler(Looper.getMainLooper());

    @Override
    public void onStartListening() {
        update();
    }

    @Override
    public void onClick() {
        try {
            Mobile.setup(getFilesDir().getAbsolutePath());
        } catch (Exception ignored) {
        }
        if (Mobile.running() || State.get() == State.CONNECTING) {
            startService(new Intent(this, HermesVpnService.class).setAction(HermesVpnService.ACTION_STOP));
        } else if (VpnService.prepare(this) != null) {
            // the VPN permission is asked for in the app
            Intent open = new Intent(this, PhoneActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            if (android.os.Build.VERSION.SDK_INT >= 34) {
                startActivityAndCollapse(android.app.PendingIntent.getActivity(this, 0, open,
                        android.app.PendingIntent.FLAG_IMMUTABLE));
            } else {
                startActivityAndCollapse(open);
            }
            return;
        } else {
            startForegroundService(new Intent(this, HermesVpnService.class).setAction(HermesVpnService.ACTION_START));
        }
        // the state settles in a moment
        for (int d : new int[]{300, 1500, 4000}) main.postDelayed(this::update, d);
    }

    private void update() {
        Tile t = getQsTile();
        if (t == null) return;
        L.en = "en".equals(Mobile.language());
        boolean on = Mobile.running();
        boolean busy = !on && State.get() == State.CONNECTING;
        t.setState(on || busy ? Tile.STATE_ACTIVE : Tile.STATE_INACTIVE);
        t.setLabel("Hermes");
        if (android.os.Build.VERSION.SDK_INT >= 29) {
            t.setSubtitle(busy ? L.t("Подключение…", "Connecting…") : on ? L.t("Подключено", "Connected") : L.t("Отключено", "Disconnected"));
        }
        t.updateTile();
    }
}
