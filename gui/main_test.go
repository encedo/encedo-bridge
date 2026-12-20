package main

import (
	"image/png"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/encedo/encedo-bridge/bridge"
)

func newTestUI(t *testing.T, variant variantChoice) *ui {
	t.Helper()
	a := test.NewApp()
	t.Cleanup(a.Quit)
	a.Settings().SetTheme(encedoTheme{variant: variant})
	u := &ui{app: a, cfgPath: filepath.Join(t.TempDir(), "cfg", configName), rows: map[string]*widget.Label{}}
	u.win = a.NewWindow(windowTitle)
	u.build()
	u.loadConfig()
	u.render()
	return u
}

// snapshot writes what the window shows to $BRIDGE_SNAPSHOTS/<name>.png, for a person to look at.
func snapshot(t *testing.T, u *ui, name string) {
	dir := os.Getenv("BRIDGE_SNAPSHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, u.win.Canvas().Capture()); err != nil {
		t.Fatal(err)
	}
}

func waitState(t *testing.T, u *ui, want bridge.State) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if u.state == want {
			return
		}
	}
	t.Fatalf("state %v, want %v", u.state, want)
}

// A first start makes a key and a configuration, and says what is still missing; with the tunnel
// address entered the window connects when the PPA answers, waits when it does not, and stops.
func TestWindowFollowsTheBridge(t *testing.T) {
	u := newTestUI(t, variantDark)

	if _, err := bridge.PublicKey(u.cfg.PrivateKey); err != nil {
		t.Fatalf("no key was made at the first start: %v", err)
	}
	if st, err := os.Stat(u.cfgPath); err != nil {
		t.Fatal(err)
	} else if st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("the configuration is readable by others: %v", st.Mode())
	}
	if u.headline.Text != "Not set up" || !u.action.Disabled() {
		t.Fatalf("without a tunnel address: headline %q, Connect disabled %v", u.headline.Text, u.action.Disabled())
	}
	snapshot(t, u, "1-not-set-up")

	// A stand-in PPA: something that takes a TCP connection.
	ppa, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ppa.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	u.cfg.Name = "krzysztof.go.ence.do"
	u.cfg.Address = "10.255.0.2"
	u.cfg.Target = "127.0.0.1"
	u.cfg.Ports = []int{ppa.Addr().(*net.TCPAddr).Port}
	u.cfg.GatewayEndpoint = "127.0.0.1:9" // nothing there: the tunnel comes up and waits for the gateway
	u.render()
	if u.headline.Text != "Disconnected" || u.action.Disabled() || u.action.Text != "Connect" {
		t.Fatalf("set up: headline %q, button %q disabled %v", u.headline.Text, u.action.Text, u.action.Disabled())
	}
	snapshot(t, u, "2-disconnected")

	u.connect()
	waitState(t, u, bridge.Connected)
	if u.headline.Text != "Connected" || u.action.Text != "Disconnect" || !u.settings.Disabled() {
		t.Fatalf("connected: headline %q, button %q, settings disabled %v", u.headline.Text, u.action.Text, u.settings.Disabled())
	}
	u.renderLive()
	snapshot(t, u, "3-connected")

	u.disconnect()
	waitState(t, u, bridge.Stopped)
	if u.running() || u.headline.Text != "Disconnected" || u.action.Text != "Connect" {
		t.Fatalf("after Disconnect: running %v, headline %q, button %q", u.running(), u.headline.Text, u.action.Text)
	}

	// The PPA is gone: the bridge runs and waits.
	ppa.Close()
	u.connect()
	waitState(t, u, bridge.Waiting)
	if u.headline.Text != "Waiting for the PPA" {
		t.Fatalf("PPA gone: headline %q", u.headline.Text)
	}
	snapshot(t, u, "4-waiting")
	u.stop()
	if u.running() {
		t.Fatal("the bridge is still running after stop")
	}
}

func TestLightTheme(t *testing.T) {
	u := newTestUI(t, variantLight)
	u.cfg.Address = "10.255.0.2"
	u.cfg.Name = "krzysztof.go.ence.do"
	u.render()
	snapshot(t, u, "5-light-disconnected")
}
