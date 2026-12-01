// genicon writes the app icon (the same one the tray uses) as a PNG for
// embedding into hermes.exe by build.ps1.
package main

import (
	"os"

	"hermes/internal/gui"
)

func main() {
	if err := os.WriteFile(os.Args[1], gui.AppIcon(256), 0o644); err != nil {
		panic(err)
	}
}
