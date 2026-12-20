package main

import (
	"context"
	"encoding/base64"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
	"github.com/encedo/encedo-bridge/ppa/ppatest"
)

// The test driver has no window goroutine: whatever touches the window takes this lock, the bridge's
// goroutines through ui.do and the test through on.
var windowLock sync.Mutex

func on(f func()) {
	windowLock.Lock()
	defer windowLock.Unlock()
	f()
}

func newTestUI(t *testing.T, variant variantChoice) *ui {
	t.Helper()
	var u *ui
	on(func() {
		a := test.NewApp()
		a.Settings().SetTheme(encedoTheme{variant: variant})
		u = &ui{app: a, cfgPath: filepath.Join(t.TempDir(), "cfg", configName), rows: map[string]*widget.Label{}, do: on}
		u.win = a.NewWindow(windowTitle)
		u.build()
		u.loadConfig()
		u.render()
	})
	t.Cleanup(func() {
		u.stop()
		u.work.Wait() // nothing of this window runs into the next test
	})
	return u
}

// snapshot writes what the window shows to $BRIDGE_SNAPSHOTS/<name>.png, for a person to look at.
func snapshot(t *testing.T, u *ui, name string) {
	t.Helper()
	on(func() { snapshotLocked(t, u, name) })
}

func snapshotLocked(t *testing.T, u *ui, name string) {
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
		var got bridge.State
		on(func() { got = u.state })
		if got == want {
			return
		}
	}
	t.Fatalf("the window did not reach state %v", want)
}

// seen is what a person reads off the window.
type seen struct {
	headline, button           string
	buttonOff, settingsOff, on bool
}

func look(u *ui) (s seen) {
	on(func() {
		s = seen{u.headline.Text, u.action.Text, u.action.Disabled(), u.settings.Disabled(), u.running()}
	})
	return s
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
	} else if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("the configuration is readable by others: %v", st.Mode())
	}
	if s := look(u); s.headline != "Not set up" || !s.buttonOff {
		t.Fatalf("without a tunnel address: %+v", s)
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
	on(func() {
		u.cfg.Name = "krzysztof.go.ence.do"
		u.cfg.Address = "10.255.0.2"
		u.cfg.Target = "127.0.0.1"
		u.cfg.Ports = []int{ppa.Addr().(*net.TCPAddr).Port}
		u.cfg.GatewayEndpoint = "127.0.0.1:9" // nothing there: the tunnel comes up and waits for the gateway
		u.render()
	})
	if s := look(u); s.headline != "Disconnected" || s.buttonOff || s.button != "Connect" {
		t.Fatalf("set up: %+v", s)
	}
	snapshot(t, u, "2-disconnected")

	on(u.connect)
	waitState(t, u, bridge.Connected)
	if s := look(u); s.headline != "Connected" || s.button != "Disconnect" || !s.settingsOff {
		t.Fatalf("connected: %+v", s)
	}
	on(u.renderLive)
	snapshot(t, u, "3-connected")

	on(u.disconnect)
	waitState(t, u, bridge.Stopped)
	if s := look(u); s.on || s.headline != "Disconnected" || s.button != "Connect" {
		t.Fatalf("after Disconnect: %+v", s)
	}

	// The PPA is gone: the bridge runs and waits.
	ppa.Close()
	on(u.connect)
	waitState(t, u, bridge.Waiting)
	if s := look(u); s.headline != "Waiting for the PPA" {
		t.Fatalf("PPA gone: %+v", s)
	}
	snapshot(t, u, "4-waiting")
	u.stop()
	if u.running() {
		t.Fatal("the bridge is still running after stop")
	}
}

func TestLightTheme(t *testing.T) {
	u := newTestUI(t, variantLight)
	on(func() {
		u.cfg.Address = "10.255.0.2"
		u.cfg.Name = "krzysztof.go.ence.do"
		u.render()
	})
	if s := look(u); s.headline != "Disconnected" || s.buttonOff {
		t.Fatalf("set up: %+v", s)
	}
	snapshot(t, u, "5-light-disconnected")
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		var done bool
		on(func() { done = ok() })
		if done {
			return
		}
	}
	t.Fatalf("did not happen: %s", what)
}

// The key sealed to the PPA: nothing private in the file, Connect asks for the password, and the
// bridge ends when the PPA restarts.
func TestSealedBridgeNeedsThePPA(t *testing.T) {
	u := newTestUI(t, variantDark)
	module := ppatest.New()
	module.SetStatus(map[string]interface{}{"uptime": 100.0, "ts": "2026-12-20T15:46:28Z"}, nil)
	password, asked := "pw", 0
	on(func() {
		u.dial = func(string, bool) ppa.Module { return module }
		u.askPassword = func(_ string, then func([]byte)) { asked++; then([]byte(password)) }
		u.post = func(_ context.Context, url string, _ []byte) (int, []byte, error) {
			if strings.HasSuffix(url, "/bridge/challenge") {
				return 200, []byte(`{"challenge":"` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `"}`), nil
			}
			return 200, []byte(`{"name":"krzysztof.go.ence.do","address":"10.255.0.16","state":"pending","gateway_public_key":"aMWpqlwj9M6zpnfIqqBP7Ff/pi8SsSpHUeyI/li8UEU=","gateway_endpoint":"127.0.0.1:9","gateway_address":"10.255.0.1"}`), nil
		}
		u.protect("https://krzysztof.ence.do", false, []byte("pw"))
	})
	waitFor(t, "the bridge is set up with the PPA", func() bool { return u.busy == "" && u.cfg.Sealed() })
	var name, keyRow string
	on(func() { name, keyRow = u.cfg.Name, u.rows["Key"].Text })
	var address string
	on(func() { address = u.cfg.Address })
	if name != "krzysztof.go.ence.do" || keyRow != "sealed to the PPA" || address != "10.255.0.16" {
		t.Fatalf("after the setup: name %q, key row %q, tunnel address from the gateway %q", name, keyRow, address)
	}
	raw, err := os.ReadFile(u.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private_key") {
		t.Fatalf("the file names a private key:\n%s", raw)
	}
	snapshot(t, u, "6-sealed")

	// A wrong password: asked, refused, nothing runs.
	password = "wrong"
	on(u.connect)
	waitFor(t, "the login was refused", func() bool { return u.busy == "" })
	if s := look(u); asked != 1 || s.on || s.headline != "Disconnected" {
		t.Fatalf("wrong password: asked %d, %+v", asked, s)
	}

	password = "pw"
	on(u.connect)
	waitState(t, u, bridge.Connected)
	if asked != 2 {
		t.Fatalf("the password was asked %d times", asked)
	}

	// The PPA restarts (its uptime goes back): the bridge ends by itself.
	module.SetStatus(map[string]interface{}{"uptime": 3.0, "ts": "2026-12-20T15:50:00Z"}, nil)
	waitFor(t, "the bridge ended after the PPA restarted", func() bool { return !u.running() && u.state == bridge.Stopped })
	var log string
	on(func() { log = strings.Join(u.lines, "\n") })
	if !strings.Contains(log, "the PPA restarted") {
		t.Fatalf("the log does not say why:\n%s", log)
	}
}
