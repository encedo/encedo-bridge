package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The desktop's answers come from stand-ins for xrdb and xrandr.
func TestScaleFollowsTheDesktop(t *testing.T) {
	const vm = "Virtual-1 connected primary 3420x2146+0+0 (normal left inverted right x axis y axis) 0mm x 0mm"
	const laptop = "eDP-1 connected primary 2560x1600+0+0 (normal left inverted right x axis y axis) 301mm x 188mm"
	for _, c := range []struct{ name, dpi, monitor, platform, set, want string }{
		{"a virtual monitor without a size, the desktop at 2x", "192", vm, "", "", "2.00"},
		{"the same at 1.5x", "144", vm, "", "", "1.50"},
		{"the same, not scaled", "96", vm, "", "", ""},
		{"a real monitor Fyne reads right", "173", laptop, "", "", ""},
		{"set by the person", "192", vm, "", "1.5", "1.5"},
		{"native Wayland, by choice", "192", vm, "wayland", "", ""},
		{"no answer from the desktop", "", "", "", "", ""},
	} {
		dir := t.TempDir()
		for name, out := range map[string]string{"xrdb": "*color:\tx\nXft.dpi:\t" + c.dpi, "xrandr": "Screen 0: current\n" + c.monitor} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho '"+out+"'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", dir)
		t.Setenv("DISPLAY", ":0")
		t.Setenv("FYNE_PLATFORM", c.platform)
		t.Setenv("FYNE_SCALE", c.set)
		alignScaleWithDesktop()
		if got := os.Getenv("FYNE_SCALE"); got != c.want {
			t.Errorf("%s: scale %q, want %q", c.name, got, c.want)
		}
		if got := os.Getenv("FYNE_PLATFORM"); c.platform == "" && got != "x11" {
			t.Errorf("%s: platform %q, want x11", c.name, got)
		}
	}
}
