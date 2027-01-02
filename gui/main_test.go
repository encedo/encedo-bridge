package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/fyne-io/oksvg"
	"github.com/srwiley/rasterx"

	hem "github.com/encedo/hem-sdk-go"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
	"github.com/encedo/encedo-bridge/ppa/ppatest"
)

// The test driver has no window goroutine: whatever touches the window takes this lock, the bridge's
// goroutines through ui.do and the test through on.
var windowLock sync.Mutex

// gatewayKey stands for the key a gateway answers a registration with.
const gatewayKey = "aMWpqlwj9M6zpnfIqqBP7Ff/pi8SsSpHUeyI/li8UEU="

func init() {
	ppa.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
}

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
		u = &ui{app: a, cfgPath: filepath.Join(t.TempDir(), "cfg", "bridge.json"), do: on, tokens: map[string]string{}}
		u.loadConfig()
		u.build()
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
	// The real driver lays out again once wrapped text knows its height; here a resize does it.
	u.win.Resize(fyne.NewSize(winW+1, winH))
	u.win.Resize(fyne.NewSize(winW, winH))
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

// seen is what a person reads off the window and the tray menu.
type seen struct {
	headline, action string
	on               bool
}

func look(u *ui) (s seen) {
	on(func() {
		v := u.view()
		s = seen{v.headline, v.action, u.running()}
		if items := u.menuItems(); items[0].Label != v.headline || (v.action != "" && items[2].Label != v.action) {
			panic("the tray menu says something else than the window")
		}
	})
	return s
}

// A first start makes a key and a configuration, and says what is still missing; with the tunnel
// address entered the window connects when the PPA answers, waits when it does not, and stops.
func TestWindowFollowsTheBridge(t *testing.T) {
	u := newTestUI(t, variantDark)

	if _, err := os.Stat(u.cfgPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file was made before the setup: %v", err)
	}
	if s := look(u); s.headline != "Not set up" || s.action != "Set up..." {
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
		u.cfg.PrivateKey, _, _ = bridge.GenerateKey()
		u.cfg.GatewayPublicKey, u.cfg.GatewayAddress = gatewayKey, "10.255.0.1"
		u.cfg.Target = "127.0.0.1"
		u.cfg.Ports = []int{ppa.Addr().(*net.TCPAddr).Port}
		u.cfg.GatewayEndpoint = "127.0.0.1:9" // nothing there: the tunnel comes up and waits for the gateway
		u.render()
	})
	if s := look(u); s.headline != "Disconnected" || s.action != "Connect" {
		t.Fatalf("set up: %+v", s)
	}
	snapshot(t, u, "2-disconnected")

	on(u.connect)
	waitState(t, u, bridge.Connected)
	if s := look(u); s.headline != "Connected" || s.action != "Disconnect" {
		t.Fatalf("connected: %+v", s)
	}
	snapshot(t, u, "3-connected")
	on(u.quit) // asks first: the PPA goes off the internet
	snapshot(t, u, "quit")
	on(func() {
		if u.win.Canvas().Overlays().Top() == nil {
			t.Error("quit without a question")
		}
		for _, o := range test.LaidOutObjects(u.win.Canvas().Overlays().Top()) {
			if b, ok := o.(*widget.Button); ok && b.Text == "Cancel" {
				b.OnTapped()
			}
		}
		if u.win.Canvas().Overlays().Top() != nil || !u.running() {
			t.Error("Cancel does not go back to the running bridge")
		}
	})

	on(u.disconnect)
	waitState(t, u, bridge.Stopped)
	if s := look(u); s.on || s.headline != "Disconnected" || s.action != "Connect" {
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
		u.cfg.PrivateKey, _, _ = bridge.GenerateKey()
		u.cfg.GatewayPublicKey, u.cfg.GatewayAddress, u.cfg.GatewayEndpoint = gatewayKey, "10.255.0.1", "127.0.0.1:9"
		u.cfg.Target = "127.0.0.1"
		u.render()
	})
	if s := look(u); s.headline != "Disconnected" || s.action != "Connect" {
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
		u.askPassword = func(_ string, then func([]byte), _ func()) { asked++; then([]byte(password)) }
		u.post = func(_ context.Context, url string, _ []byte) (int, []byte, error) {
			if strings.HasSuffix(url, "/bridge/challenge") {
				return 200, []byte(`{"challenge":"` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `"}`), nil
			}
			return 200, []byte(`{"name":"krzysztof.go.ence.do","address":"10.255.0.16","state":"pending","gateway_public_key":"aMWpqlwj9M6zpnfIqqBP7Ff/pi8SsSpHUeyI/li8UEU=","gateway_endpoint":"127.0.0.1:9","gateway_address":"10.255.0.1"}`), nil
		}
		u.protect("https://krzysztof.ence.do", false)
	})
	waitFor(t, "the bridge is set up with the PPA", func() bool { return u.busy == "" && u.cfg.Sealed() })
	var name string
	on(func() { name = u.cfg.Name })
	var address string
	on(func() { address = u.cfg.Address })
	if name != "krzysztof.go.ence.do" || address != "10.255.0.16" {
		t.Fatalf("after the setup: name %q, tunnel address from the gateway %q", name, address)
	}
	raw, err := os.ReadFile(u.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private_key") {
		t.Fatalf("the file names a private key:\n%s", raw)
	}
	snapshot(t, u, "6-sealed")

	if asked != 1 {
		t.Fatalf("the setup asked for the password %d times", asked)
	}
	on(func() { asked = 0; clear(u.tokens) }) // later, when the setup's login has ended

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

// silent is a PPA whose phone is not answered.
type silent struct{ *ppatest.Fake }

func (silent) AuthRemote(ctx context.Context, _ string, _ hem.RemoteOpts) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

// hem-ssh-agent's rule: a paired phone is asked; Use password there, or no phone, asks for the
// password; Cancel and a refusal end it.
func TestLoginWithPhone(t *testing.T) {
	u := newTestUI(t, variantDark)
	f := ppatest.New()
	f.Phones = []string{"My phone"}
	f.SetStatus(map[string]interface{}{"uptime": 100.0, "ts": "2026-12-30T00:00:00Z"}, nil)
	var m ppa.Module = f
	asked, waits := 0, 0
	press := ""
	on(func() {
		u.dial = func(string, bool) ppa.Module { return m }
		u.askPassword = func(_ string, then func([]byte), _ func()) { asked++; then([]byte("pw")) }
		u.waitPhone = func(_ string, cancel, usePassword func()) func() {
			waits++
			switch press {
			case "cancel":
				cancel()
			case "password":
				usePassword()
			}
			return func() {}
		}
		if err := ppa.Setup(context.Background(), f, ppa.Password(f, []byte("pw")), "https://krzysztof.ence.do", false, u.cfg); err != nil {
			t.Fatal(err)
		}
		u.cfg.Address = "10.255.0.16"
		u.cfg.GatewayEndpoint, u.cfg.GatewayPublicKey, u.cfg.GatewayAddress = "127.0.0.1:9", gatewayKey, "10.255.0.1"
		u.render()
	})
	try := func(name string, runs bool, wantAsked, wantWaits int) {
		t.Helper()
		on(func() { asked, waits = 0, 0; u.connect() })
		waitFor(t, name, func() bool { return u.busy == "" })
		if s := look(u); s.on != runs || asked != wantAsked || waits != wantWaits {
			t.Fatalf("%s: running %v, password asked %d, waits %d", name, s.on, asked, waits)
		}
		on(u.disconnect)
		waitFor(t, name+": stopped", func() bool { return !u.running() && u.state == bridge.Stopped })
	}
	try("approved", true, 0, 0)
	f.Phone = &hem.HemError{Code: "denied"}
	try("refused", false, 0, 0)
	m, press = silent{f}, "password"
	try("Use password", true, 1, 1)
	press = "cancel"
	try("Cancel", false, 0, 1)
	m, f.Phones = f, nil
	try("no phone", true, 1, 0)
	on(func() {
		if log := strings.Join(u.lines, "\n"); !strings.Contains(log, "configuration: ") && !strings.Contains(log, "not set up yet") || !strings.Contains(log, "asked the phone: My phone") {
			t.Errorf("the log misses the start or the phone:\n%s", log)
		}
	})
}

func TestPhoneDialog(t *testing.T) {
	u := newTestUI(t, variantDark)
	var hide func()
	on(func() { hide = u.phoneDialog("My phone (Android)", func() {}, func() {}) })
	snapshot(t, u, "7-phone")
	on(hide)
}

func TestAbout(t *testing.T) {
	u := newTestUI(t, variantLight)
	on(u.about)
	snapshot(t, u, "about")
}

// The tray says at a glance whether the PPA is reachable.
func TestTrayIcon(t *testing.T) {
	if runtime.GOOS == "darwin" && trayIcon(true) == trayIcon(false) {
		t.Fatal("connected and disconnected look the same")
	}
}

// TestIconPNG writes the icon, 1024 px, to $BRIDGE_ICON_PNG: BRIDGE_ICON_PNG=icon.png go test -run IconPNG .
func TestIconPNG(t *testing.T) {
	path := os.Getenv("BRIDGE_ICON_PNG")
	if path == "" {
		t.Skip("BRIDGE_ICON_PNG is not set")
	}
	const n = 1024
	icon, err := oksvg.ReadIconStream(bytes.NewReader(iconSVG))
	if err != nil {
		t.Fatal(err)
	}
	icon.SetTarget(0, 0, n, n)
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	icon.Draw(rasterx.NewDasher(n, n, rasterx.NewScannerGV(n, n, img, img.Bounds())), 1)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// Setting up: a bad address and a PPA that has a bridge already are caught before anything is made;
// a gateway that refuses leaves a bridge that can be registered later.
func TestSetupPages(t *testing.T) {
	u := newTestUI(t, variantLight)
	f := ppatest.New()
	refuse := true
	on(func() {
		u.dial = func(string, bool) ppa.Module { return f }
		u.askPassword = func(_ string, then func([]byte), _ func()) { then([]byte("pw")) }
		u.post = func(_ context.Context, url string, _ []byte) (int, []byte, error) {
			if strings.HasSuffix(url, "/bridge/challenge") {
				return 200, []byte(`{"challenge":"` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `"}`), nil
			}
			if refuse {
				return 403, []byte(`{"error":"not now"}`), nil
			}
			return 200, []byte(`{"name":"krzysztof.go.ence.do","address":"10.255.0.16","state":"pending","gateway_public_key":"aMWpqlwj9M6zpnfIqqBP7Ff/pi8SsSpHUeyI/li8UEU=","gateway_endpoint":"127.0.0.1:9","gateway_address":"10.255.0.1"}`), nil
		}
		u.view().act()
	})
	snapshot(t, u, "setup")
	on(func() { u.addr.SetText("http://x.ence.do"); u.onSetup() })
	if u.problem == "" || u.busy != "" {
		t.Fatal("a bad address was taken")
	}
	if u.gateway.Text != "wg2.ence.do:8080" {
		t.Fatalf("the gateway is not filled in: %q", u.gateway.Text)
	}
	on(func() { u.addr.SetText("krzysztof.ence.do"); u.gateway.SetText("http://x"); u.onSetup() })
	if u.problem == "" || u.busy != "" {
		t.Fatal("a bad gateway was taken")
	}
	on(func() { u.gateway.SetText("gw.example.com:8080"); u.onSetup() })
	waitFor(t, "set up, not registered", func() bool { return u.busy == "" && u.cfg.Sealed() })
	if s := look(u); s.headline != "Not registered" || s.action != "Register" || !strings.Contains(u.problem, "not now") {
		t.Fatalf("a gateway that refuses: %+v, %q", s, u.problem)
	}
	if u.cfg.GatewayAPI != "https://gw.example.com:8080" || u.cfg.Target != "127.0.0.1" {
		t.Fatalf("gateway %q, target %q", u.cfg.GatewayAPI, u.cfg.Target)
	}
	snapshot(t, u, "status-not-registered")
	refuse = false
	on(func() { u.view().act() })
	waitFor(t, "registered", func() bool { return u.busy == "" && u.cfg.Address != "" })
	if s := look(u); s.action != "Connect" || u.problem != "" {
		t.Fatalf("registered: %+v, %q", s, u.problem)
	}

	// One login for the key does for the setup, the registration and the first Connect; the next
	// Connect asks again. A kept token the PPA no longer takes is not the end of it either.
	f.SetStatus(map[string]interface{}{"uptime": 100.0, "ts": "2026-12-30T00:00:00Z"}, nil)
	scope := "keymgmt:use:" + u.cfg.Module.KID
	for i, name := range []string{"first Connect", "second Connect", "stale token"} {
		if name == "stale token" {
			on(func() { u.tokens[scope] = "token:gone" })
		}
		on(u.connect)
		waitFor(t, name, func() bool { return u.busy == "" })
		if s := look(u); !s.on || len(u.tokens) != 0 {
			t.Fatalf("%s: %+v, %q, tokens kept %d", name, s, u.problem, len(u.tokens))
		}
		n := 0
		for _, l := range f.Logins {
			if l == scope {
				n++
			}
		}
		if n != i+1 {
			t.Fatalf("%s: %d logins for the key, want %d", name, n, i+1)
		}
		on(u.disconnect)
		waitFor(t, name+": stopped", func() bool { return !u.running() && u.state == bridge.Stopped })
	}

	// Again: the PPA has a key by now, so nothing happens before Replace.
	on(func() { u.go2(pageSetup); u.onSetup() })
	waitFor(t, "asked about the old bridge", func() bool { return u.page == pageReplace })
	snapshot(t, u, "replace")
	if len(f.Keys) != 1 {
		t.Fatal("a key was made before the person agreed")
	}
}

func TestPages(t *testing.T) {
	for name, variant := range map[string]variantChoice{"light": variantLight, "dark": variantDark} {
		u := newTestUI(t, variant)
		f := ppatest.New()
		on(func() {
			if err := ppa.Setup(context.Background(), f, ppa.Password(f, []byte("pw")), "https://krzysztof.ence.do", false, u.cfg); err != nil {
				t.Fatal(err)
			}
			u.cfg.Address = "10.255.0.16"
		})
		for page, file := range map[page]string{pageStatus: "status", pageSettings: "settings", pageAdvanced: "advanced", pageErase: "erase", pageLog: "log"} {
			on(func() { u.go2(page) })
			snapshot(t, u, file+"-"+name)
		}
		on(func() {
			u.go2(pageStatus)
			u.failed("not connected", &hem.HemError{Status: 401, Message: "HTTP 401"})
		})
		if !strings.HasPrefix(u.problem, "Wrong password") {
			t.Fatalf("problem: %q", u.problem)
		}
		snapshot(t, u, "status-problem-"+name)
		on(func() { u.passwordDialog("To unlock the bridge.", func([]byte) {}, func() {}) })
		snapshot(t, u, "password-"+name)
	}
}

func TestUpFor(t *testing.T) {
	for d, want := range map[time.Duration]string{45 * time.Second: "45s", 12 * time.Minute: "12m", 185 * time.Minute: "3h 5m", 52 * time.Hour: "2d 4h"} {
		if got := upFor(d); got != want {
			t.Errorf("%v: %s, want %s", d, got, want)
		}
	}
}

// Save confirms a changed Appearance, which is kept as soon as it is chosen.
func TestSaveConfirmsTheAppearance(t *testing.T) {
	u := newTestUI(t, variantDark)
	on(func() {
		u.go2(pageSettings)
		for _, want := range []string{"Nothing changed.", "Saved.", "Nothing changed."} {
			if want == "Saved." {
				u.look.SetSelected("Light")
			}
			u.onSaveSettings()
			if u.message != want {
				t.Errorf("Save says %q, want %q", u.message, want)
			}
		}
		if got := u.app.Preferences().String(prefTheme); got != "light" {
			t.Errorf("kept appearance %q", got)
		}
	})
}

// HTTP is off, cannot be chosen before the setup, and is kept in the bridge's file once it is turned on.
func TestForwardHTTP(t *testing.T) {
	u := newTestUI(t, variantDark)
	on(func() {
		u.go2(pageSettings)
		if u.http.Checked || !u.http.Disabled() {
			t.Error("before the setup: HTTP is on, or can be chosen")
		}
		u.cfg.Address = "10.255.0.16"
		for _, want := range []bool{true, false} {
			u.go2(pageSettings)
			u.http.SetChecked(want)
			u.onSaveSettings()
			saved, err := bridge.ReadConfig(u.cfgPath)
			if err != nil || u.message != "Saved." || saved.ForwardsHTTP() != want || u.cfg.ForwardsHTTP() != want {
				t.Errorf("HTTP %v: %q, %v, %v", want, u.message, saved, err)
			}
		}
	})
}

// Erase deletes the bridge's key from the PPA and starts as new; when that fails nothing changes.
func TestErase(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // the LaunchAgent
	u := newTestUI(t, variantDark)
	f := ppatest.New()
	f.SetStatus(map[string]interface{}{"uptime": 100.0, "ts": "2026-12-30T00:00:00Z"}, nil)
	f.Keys["other"] = string(bridge.KeyDescr("other-bridge"))
	password := "wrong"
	on(func() {
		u.dial = func(string, bool) ppa.Module { return f }
		u.askPassword = func(_ string, then func([]byte), _ func()) { then([]byte(password)) }
		if err := ppa.Setup(context.Background(), f, ppa.Password(f, []byte("pw")), "https://krzysztof.ence.do", false, u.cfg); err != nil {
			t.Fatal(err)
		}
		u.cfg.Address, u.cfg.GatewayEndpoint, u.cfg.GatewayPublicKey, u.cfg.GatewayAddress = "10.255.0.16", "127.0.0.1:9", gatewayKey, "10.255.0.1"
		if err := u.cfg.Save(u.cfgPath); err != nil {
			t.Fatal(err)
		}
		u.look.SetSelected("Light")
		u.erase()
	})
	waitFor(t, "refused", func() bool { return u.busy == "" })
	if saved, err := bridge.ReadConfig(u.cfgPath); err != nil || !saved.Sealed() || !u.cfg.Sealed() || len(f.Keys) != 2 || u.problem == "" {
		t.Fatalf("a refused Erase changed something: %v, keys %v, %q", err, f.Keys, u.problem)
	}

	password = "pw"
	on(u.connect)
	waitFor(t, "running", func() bool { return u.busy == "" && u.running() })
	on(u.erase)
	waitFor(t, "erased", func() bool { return u.busy == "" && !u.running() && u.state == bridge.Stopped })
	if _, err := os.Stat(u.cfgPath); !errors.Is(err, os.ErrNotExist) || u.cfg.Sealed() || u.cfg.Name != "" || u.cfg.GatewayPublicKey != "" {
		t.Fatalf("something is left: %v %+v", err, u.cfg)
	}
	if _, ok := f.Keys["other"]; !ok || len(f.Keys) != 1 {
		t.Fatalf("keys in the PPA: %v", f.Keys)
	}
	if s := look(u); s.headline != "Not set up" || s.action != "Set up..." || u.look.Selected != "System" || u.app.Preferences().String(prefTheme) != "auto" {
		t.Fatalf("after Erase: %+v, appearance %s, kept %s", s, u.look.Selected, u.app.Preferences().String(prefTheme))
	}
	on(func() { u.go2(pageAdvanced) })
	snapshot(t, u, "advanced-not-set-up")
}
