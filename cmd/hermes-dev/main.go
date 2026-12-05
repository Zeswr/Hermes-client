// Command hermes-dev is the GUI for development: no admin manifest, no TUN
// (only the local mixed inbound), its own data dir, ports and instance lock,
// so it never interferes with a real VPN running on the machine.
package main

import (
	"flag"
	"os"
	"path/filepath"

	"hermes/internal/app"
	"hermes/internal/gui"
)

func main() {
	bin := flag.String("bin", filepath.Join("bin", "sing-box.exe"), "sing-box executable")
	devtools := flag.Int("devtools-port", 0, "WebView2 remote debugging port")
	flag.Parse()
	binPath, _ := filepath.Abs(*bin)

	dataDir, err := os.UserConfigDir()
	if err != nil {
		gui.ErrorBox("Hermes dev", err.Error())
		os.Exit(1)
	}
	app.OpenLog(filepath.Join(dataDir, "Hermes-dev"))
	app.Logf("start: Hermes dev, args %q", os.Args[1:])
	err = gui.Run(gui.Options{
		App: app.Options{
			DataDir:    filepath.Join(dataDir, "Hermes-dev"),
			Binary:     binPath,
			DisableTUN: true,
			MixedPort:  65088,
			ClashPort:  65098,
			PingPort:   65087,
		},
		InstanceID:   "hermes.client.dev",
		Title:        "Hermes (dev, no TUN)",
		DevToolsPort: *devtools,
	})
	if err != nil {
		gui.ErrorBox("Hermes dev", err.Error())
		os.Exit(1)
	}
}
