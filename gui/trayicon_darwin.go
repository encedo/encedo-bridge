package main

import (
	_ "embed"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

//go:embed tray-bridge.svg
var trayBridgeSVG []byte

//go:embed tray-off.svg
var trayOffSVG []byte

// A themed resource is what Fyne hands to macOS as a template image: the menu bar draws it white
// or black, as its other icons.
var (
	trayBridge = theme.NewThemedResource(fyne.NewStaticResource("tray-bridge.svg", trayBridgeSVG))
	trayOff    = theme.NewThemedResource(fyne.NewStaticResource("tray-off.svg", trayOffSVG))
)

// trayIcon: the bridge while the PPA is reachable through it, struck through otherwise.
func trayIcon(connected bool) fyne.Resource {
	if connected {
		return trayBridge
	}
	return trayOff
}
