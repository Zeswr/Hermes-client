package app.hermes.common;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.net.VpnService;

import app.hermes.mobile.Mobile;

/** Turns the VPN back on when the box starts, if it was on before. */
public class BootReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent intent) {
        if (!Intent.ACTION_BOOT_COMPLETED.equals(intent.getAction())) return;
        PendingResult pending = goAsync();
        new Thread(() -> {
            try {
                Mobile.setup(c.getFilesDir().getAbsolutePath());
                if (Mobile.wasConnected() && VpnService.prepare(c) == null) {
                    c.startForegroundService(new Intent(c, HermesVpnService.class)
                            .setAction(HermesVpnService.ACTION_START));
                }
            } catch (Exception ignored) {
            } finally {
                pending.finish();
            }
        }).start();
    }
}
