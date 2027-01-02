//go:build !darwin

package main

import (
	_ "embed"

	"fyne.io/fyne/v2"
)

//go:embed icon-off.svg
var iconOffSVG []byte

var trayOff = fyne.NewStaticResource("icon-off.svg", iconOffSVG)

// trayIcon: the application's own icon while the PPA is reachable through the bridge, struck through
// otherwise.
func trayIcon(connected bool) fyne.Resource {
	if connected {
		return appIcon
	}
	return trayOff
}
