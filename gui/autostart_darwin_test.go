package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The plist is well formed with any path the app may sit at (spaces, &),
// and macOS's own checker takes it.
func TestLaunchAgentPlist(t *testing.T) {
	exe := "/Users/a & b/Applications/Encedo Bridge.app/Contents/MacOS/encedo-bridge-gui"
	b := launchAgentPlist(exe)
	if !strings.Contains(string(b), "/Users/a &amp; b/Applications/Encedo Bridge.app/") {
		t.Fatalf("path not escaped:\n%s", b)
	}
	p := filepath.Join(t.TempDir(), "x.plist")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("plutil", "-extract", "ProgramArguments.0", "raw", p).CombinedOutput()
	if err != nil {
		t.Fatalf("plutil: %v: %s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != exe {
		t.Errorf("ProgramArguments.0 = %q, want %q", got, exe)
	}
}

func TestSetAutostart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if autostartOn() {
		t.Fatal("on before set")
	}
	if err := setAutostart(true); err != nil {
		t.Fatal(err)
	}
	if !autostartOn() {
		t.Fatal("not on after set")
	}
	if err := setAutostart(false); err != nil || autostartOn() {
		t.Fatalf("still on, or %v", err)
	}
	if err := setAutostart(false); err != nil {
		t.Errorf("off twice: %v", err)
	}
}
