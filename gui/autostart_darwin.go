package main

// Start at login on macOS: a LaunchAgent
// (~/Library/LaunchAgents/com.encedo.bridge.plist), as hem-ssh-agent does it. It
// starts this program in the menu bar, without its window: nothing connects
// before somebody logs in to the PPA.

import (
	"bytes"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
)

const autostartSupported = true

const launchLabel = "com.encedo.bridge"

func autostartPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchLabel+".plist"), nil
}

func autostartOn() bool {
	p, err := autostartPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// setAutostart writes or removes the LaunchAgent. launchd reads it at the
// next login: written now, it does not start a second window; removed, it
// does not stop this one (launchctl bootout would, when launchd started it).
func setAutostart(on bool) error {
	p, err := autostartPath()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, launchAgentPlist(exe), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// launchAgentPlist: this program at load, without its window, in the
// graphical session only.
func launchAgentPlist(exe string) []byte {
	var path bytes.Buffer
	_ = xml.EscapeText(&path, []byte(exe))
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + launchLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + path.String() + `</string>
		<string>-background</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`)
}
