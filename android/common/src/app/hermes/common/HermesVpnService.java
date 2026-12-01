package app.hermes.common;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.net.ConnectivityManager;
import android.net.IpPrefix;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.RouteInfo;
import android.net.VpnService;
import android.os.Build;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.ParcelFileDescriptor;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONObject;

import java.net.InetAddress;
import java.net.NetworkInterface;

import app.hermes.mobile.Host;
import app.hermes.mobile.Mobile;

/**
 * The VPN: runs sing-box (Go, in this process) and gives it what only
 * Android can: the TUN interface, sockets kept outside it, the network.
 */
public class HermesVpnService extends VpnService implements Host {
    public static final String ACTION_START = "app.hermes.START";
    public static final String ACTION_STOP = "app.hermes.STOP";
    private static final String TAG = "Hermes";
    private static final String CHANNEL = "vpn";

    private ParcelFileDescriptor tun;
    private ConnectivityManager cm;
    private ConnectivityManager.NetworkCallback netCallback;
    private HandlerThread netThread;
    private volatile Network defaultNet; // the real network, not the VPN

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && ACTION_STOP.equals(intent.getAction())) {
            new Thread(() -> shutdown(true)).start();
            return START_NOT_STICKY;
        }
        // ACTION_START, or Android's own start for "always-on VPN"
        foreground();
        State.set(State.CONNECTING, null);
        new Thread(this::run).start();
        return START_NOT_STICKY;
    }

    private void run() {
        try {
            Mobile.setup(getFilesDir().getAbsolutePath());
            L.en = "en".equals(Mobile.language());
            watchNetwork();
            Mobile.start(this);
            State.set(State.CONNECTED, null);
        } catch (Throwable e) {
            Log.e(TAG, "start", e);
            State.set(State.FAILED, e.getMessage());
            shutdown(false);
        }
    }

    /** user: the user disconnected, so no reconnect when the box starts. */
    private synchronized void shutdown(boolean user) {
        try {
            Mobile.stop(user);
        } catch (Throwable e) {
            Log.e(TAG, "stop", e);
        }
        unwatchNetwork();
        if (tun != null) {
            try {
                tun.close();
            } catch (Exception ignored) {
            }
            tun = null;
        }
        if (State.get() != State.FAILED) State.set(State.DISCONNECTED, null);
        ui.removeCallbacks(tick);
        shown = "";
        stopForeground(STOP_FOREGROUND_REMOVE);
        stopSelf();
    }

    @Override
    public void onRevoke() { // another VPN took over or the user revoked it
        new Thread(() -> shutdown(true)).start();
    }

    @Override
    public void onDestroy() {
        if (Mobile.running()) shutdown(false);
        super.onDestroy();
    }

    private void foreground() {
        NotificationManager nm = getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new NotificationChannel(CHANNEL, "VPN", NotificationManager.IMPORTANCE_LOW));
        Notification n = notification(L.t("Подключение…", "Connecting…"), "");
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(1, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SYSTEM_EXEMPTED);
        } else {
            startForeground(1, n);
        }
        ui.removeCallbacks(tick);
        ui.postDelayed(tick, 1000);
    }

    // ---- the notification: server, profile and speeds, as the Windows tray ----

    // its own thread: Mobile.status() may wait up to a second for the core
    private static final HandlerThread notifyThread = new HandlerThread("hermes-notify");
    static {
        notifyThread.start();
    }
    private final Handler ui = new Handler(notifyThread.getLooper());
    private String shown = "";
    private final Runnable tick = new Runnable() {
        @Override
        public void run() {
            if (!Mobile.running() && State.get() != State.CONNECTING) return;
            try {
                JSONObject st = new JSONObject(Mobile.status());
                String title, text;
                if (st.optBoolean("running")) {
                    String node = st.optString("sel_node"), now = st.optString("auto_now");
                    if (node.equals("auto")) node = L.t("Авто", "Auto") + (now.isEmpty() ? "" : " → " + now);
                    title = L.t("Подключено", "Connected") + (node.isEmpty() ? "" : " · " + node);
                    text = "↓ " + speed(st.optLong("down")) + "  ·  ↑ " + speed(st.optLong("up")) + profile();
                } else {
                    title = L.t("Подключение…", "Connecting…");
                    text = "";
                }
                String key = title + "|" + text;
                if (!key.equals(shown)) {
                    shown = key;
                    getSystemService(NotificationManager.class).notify(1, notification(title, text));
                }
            } catch (Exception ignored) {
            }
            ui.postDelayed(this, 2000);
        }
    };

    private static String profile() {
        try {
            JSONObject r = new JSONObject(Mobile.routing());
            String active = r.optString("active");
            JSONArray ps = r.optJSONArray("profiles");
            for (int i = 0; ps != null && i < ps.length(); i++) {
                if (ps.optJSONObject(i).optString("id").equals(active)) return "  ·  " + ps.optJSONObject(i).optString("name");
            }
        } catch (Exception ignored) {
        }
        return "";
    }

    private Notification notification(String title, String text) {
        Intent launch = getPackageManager().getLaunchIntentForPackage(getPackageName());
        PendingIntent open = PendingIntent.getActivity(this, 0,
                launch != null ? launch : new Intent(), PendingIntent.FLAG_IMMUTABLE);
        PendingIntent stop = PendingIntent.getService(this, 1,
                new Intent(this, HermesVpnService.class).setAction(ACTION_STOP), PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this, CHANNEL)
                .setContentTitle(title)
                .setContentText(text)
                .setSmallIcon(markIcon())
                .setContentIntent(open)
                .addAction(new Notification.Action.Builder(null, L.t("Отключить", "Disconnect"), stop).build())
                .setOngoing(true)
                .setOnlyAlertOnce(true)
                .setShowWhen(false)
                .build();
    }

    /** The notification's icon: set by the app (its R.drawable.ic_mark). */
    public static int smallIcon;

    private int markIcon() {
        if (smallIcon != 0) return smallIcon;
        int id = getResources().getIdentifier("ic_mark", "drawable", getPackageName());
        return id != 0 ? id : android.R.drawable.ic_lock_lock;
    }

    private static String speed(long n) {
        String[] u = L.en ? new String[]{"B", "KB", "MB", "GB"} : new String[]{"Б", "КБ", "МБ", "ГБ"};
        double v = n;
        int i = 0;
        while (v >= 1024 && i < u.length - 1) {
            v /= 1024;
            i++;
        }
        return (i == 0 ? String.valueOf(n) : String.format(java.util.Locale.ROOT, v < 10 ? "%.1f" : "%.0f", v))
                + " " + u[i] + L.t("/с", "/s");
    }

    // ---- Host: called by Go ----

    @Override
    public int openTun(String options) throws Exception {
        if (prepare(this) != null) throw new Exception(L.t("нет разрешения на VPN", "no VPN permission"));
        JSONObject o = new JSONObject(options);
        Builder b = new Builder().setSession("Hermes").setMtu(o.getInt("mtu"));
        if (Build.VERSION.SDK_INT >= 29) b.setMetered(false);
        for (String a : strings(o.getJSONArray("addresses"))) {
            String[] p = a.split("/");
            b.addAddress(p[0], Integer.parseInt(p[1]));
        }
        if (o.getBoolean("auto_route")) {
            for (String d : strings(o.getJSONArray("dns"))) b.addDnsServer(d);
            if (Build.VERSION.SDK_INT >= 33) {
                for (String r : strings(o.getJSONArray("routes"))) b.addRoute(prefix(r));
                for (String r : strings(o.getJSONArray("exclude_routes"))) b.excludeRoute(prefix(r));
            } else {
                for (String r : strings(o.getJSONArray("ranges"))) {
                    String[] p = r.split("/");
                    b.addRoute(p[0], Integer.parseInt(p[1]));
                }
            }
            for (String pkg : strings(o.getJSONArray("include_packages"))) {
                try {
                    b.addAllowedApplication(pkg);
                } catch (PackageManager.NameNotFoundException ignored) {
                }
            }
            for (String pkg : strings(o.getJSONArray("exclude_packages"))) {
                try {
                    b.addDisallowedApplication(pkg);
                } catch (PackageManager.NameNotFoundException ignored) {
                }
            }
        }
        ParcelFileDescriptor pfd = b.establish();
        if (pfd == null) throw new Exception(L.t("Android не создал VPN-интерфейс", "Android did not create the VPN interface"));
        synchronized (this) {
            if (tun != null) tun.close();
            tun = pfd;
        }
        return pfd.getFd();
    }

    @Override
    public void protectSocket(int fd) throws Exception {
        if (!protect(fd)) throw new Exception("protect failed");
    }

    @Override
    public String interfaces() throws Exception {
        JSONArray out = new JSONArray();
        for (Network net : cm().getAllNetworks()) {
            LinkProperties lp = cm().getLinkProperties(net);
            NetworkCapabilities caps = cm().getNetworkCapabilities(net);
            if (lp == null || caps == null || lp.getInterfaceName() == null) continue;
            NetworkInterface ni = NetworkInterface.getByName(lp.getInterfaceName());
            if (ni == null) continue;
            JSONObject i = new JSONObject();
            i.put("name", ni.getName());
            i.put("index", ni.getIndex());
            try {
                i.put("mtu", ni.getMTU());
            } catch (Exception e) {
                i.put("mtu", 1500);
            }
            JSONArray addrs = new JSONArray();
            for (LinkAddress la : lp.getLinkAddresses()) {
                addrs.put(la.getAddress().getHostAddress().replaceAll("%.*$", "") + "/" + la.getPrefixLength());
            }
            i.put("addresses", addrs);
            JSONArray dns = new JSONArray();
            for (InetAddress d : lp.getDnsServers()) dns.put(d.getHostAddress());
            i.put("dns", dns);
            JSONArray gws = new JSONArray();
            for (RouteInfo r : lp.getRoutes()) {
                if (r.getDestination().getPrefixLength() == 0 && r.getGateway() != null
                        && !r.getGateway().isAnyLocalAddress()) {
                    gws.put(r.getGateway().getHostAddress());
                }
            }
            i.put("gateways", gws);
            String type = "other";
            if (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) type = "wifi";
            else if (caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)) type = "ethernet";
            else if (caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)) type = "cellular";
            i.put("type", type);
            i.put("up", ni.isUp());
            i.put("loopback", ni.isLoopback());
            i.put("p2p", ni.isPointToPoint());
            i.put("multicast", ni.supportsMulticast());
            i.put("metered", !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED));
            out.put(i);
        }
        return out.toString();
    }

    /** The system resolver of the real network; a DNS query in wire format. */
    @Override
    public byte[] dnsExchange(byte[] query) throws Exception {
        Network net = defaultNet;
        if (net == null) throw new Exception(L.t("нет сети", "no network"));
        if (Build.VERSION.SDK_INT >= 29) {
            java.util.concurrent.CompletableFuture<byte[]> f = new java.util.concurrent.CompletableFuture<>();
            android.os.CancellationSignal cancel = new android.os.CancellationSignal();
            android.net.DnsResolver.getInstance().rawQuery(net, query, android.net.DnsResolver.FLAG_EMPTY,
                    Runnable::run, cancel, new android.net.DnsResolver.Callback<byte[]>() {
                        @Override
                        public void onAnswer(byte[] answer, int rcode) {
                            f.complete(answer);
                        }

                        @Override
                        public void onError(android.net.DnsResolver.DnsException e) {
                            f.completeExceptionally(e);
                        }
                    });
            try {
                return f.get(10, java.util.concurrent.TimeUnit.SECONDS);
            } catch (java.util.concurrent.TimeoutException e) {
                cancel.cancel();
                throw new Exception("DNS timeout");
            }
        }
        // before Android 10: plain UDP to the network's DNS server
        LinkProperties lp = cm().getLinkProperties(net);
        if (lp == null || lp.getDnsServers().isEmpty()) throw new Exception(L.t("нет DNS-сервера сети", "the network has no DNS server"));
        try (java.net.DatagramSocket sock = new java.net.DatagramSocket()) {
            net.bindSocket(sock);
            sock.setSoTimeout(5000);
            sock.send(new java.net.DatagramPacket(query, query.length, lp.getDnsServers().get(0), 53));
            byte[] buf = new byte[4096];
            java.net.DatagramPacket resp = new java.net.DatagramPacket(buf, buf.length);
            sock.receive(resp);
            return java.util.Arrays.copyOf(buf, resp.getLength());
        }
    }

    // ---- default network ----

    private ConnectivityManager cm() {
        if (cm == null) cm = getSystemService(ConnectivityManager.class);
        return cm;
    }

    /** Tells Go which network is the real default one (not the VPN). */
    private void watchNetwork() {
        report(cm().getActiveNetwork());
        netThread = new HandlerThread("hermes-network");
        netThread.start();
        Handler h = new Handler(netThread.getLooper());
        netCallback = new ConnectivityManager.NetworkCallback() {
            @Override
            public void onAvailable(Network network) {
                report(network);
            }

            @Override
            public void onLinkPropertiesChanged(Network network, LinkProperties lp) {
                report(network);
            }

            @Override
            public void onLost(Network network) {
                if (network.equals(defaultNet)) defaultNet = null;
                Mobile.updateDefaultInterface("", -1);
            }
        };
        NetworkRequest req = new NetworkRequest.Builder()
                .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_RESTRICTED)
                .build();
        if (Build.VERSION.SDK_INT >= 31) {
            cm().registerBestMatchingNetworkCallback(req, netCallback, h);
        } else if (Build.VERSION.SDK_INT >= 28) {
            cm().requestNetwork(req, netCallback, h);
        } else {
            cm().registerDefaultNetworkCallback(netCallback, h);
        }
    }

    private void unwatchNetwork() {
        if (netCallback != null) {
            try {
                cm().unregisterNetworkCallback(netCallback);
            } catch (Exception ignored) {
            }
            netCallback = null;
        }
        if (netThread != null) {
            netThread.quitSafely();
            netThread = null;
        }
    }

    private void report(Network net) {
        if (net == null) return;
        LinkProperties lp = cm().getLinkProperties(net);
        NetworkCapabilities caps = cm().getNetworkCapabilities(net);
        if (lp == null || lp.getInterfaceName() == null) return;
        if (caps != null && caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) return;
        defaultNet = net;
        try {
            NetworkInterface ni = NetworkInterface.getByName(lp.getInterfaceName());
            if (ni != null) Mobile.updateDefaultInterface(ni.getName(), ni.getIndex());
        } catch (Exception e) {
            Log.w(TAG, "default interface", e);
        }
    }

    // ---- helpers ----

    private static IpPrefix prefix(String s) throws Exception {
        String[] p = s.split("/");
        return new IpPrefix(InetAddress.getByName(p[0]), Integer.parseInt(p[1]));
    }

    private static String[] strings(JSONArray a) throws Exception {
        String[] out = new String[a.length()];
        for (int i = 0; i < a.length(); i++) out[i] = a.getString(i);
        return out;
    }
}
