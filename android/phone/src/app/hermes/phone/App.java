package app.hermes.phone;

import android.app.Application;

import app.hermes.common.HermesVpnService;

/** Runs first in every start (the screen, the tile, boot): the VPN's icon. */
public class App extends Application {
    @Override
    public void onCreate() {
        super.onCreate();
        HermesVpnService.smallIcon = R.drawable.ic_mark;
    }
}
