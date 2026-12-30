//go:build !darwin

package main

import "errors"

// Start at login from the window: macOS only so far (autostart_darwin.go);
// elsewhere Settings does not show it.
const autostartSupported = false

func autostartOn() bool { return false }

func setAutostart(bool) error { return errors.New("start at login: not on this system yet") }
