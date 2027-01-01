package main

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/software"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
	"github.com/encedo/encedo-bridge/ppa/ppatest"
)

// The README's pictures: the window on made-up data, in the light theme, at twice the scale.
//
//	README_SHOTS=../docs/screenshots go test -run TestReadmeShots .
func TestReadmeShots(t *testing.T) {
	dir := os.Getenv("README_SHOTS")
	if dir == "" {
		t.Skip("README_SHOTS is not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	u := newTestUI(t, variantLight)
	on(func() { u.win.Canvas().(software.WindowlessCanvas).SetScale(2) })
	shot := func(name string) {
		t.Helper()
		u.win.Resize(fyne.NewSize(winW+1, winH)) // lays wrapped text out again, as in snapshot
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
	on(func() {
		f := ppatest.New()
		if err := ppa.Setup(context.Background(), f, ppa.Password(f, []byte("pw")), "https://myppa.ence.do", false, u.cfg); err != nil {
			t.Fatal(err)
		}
		u.cfg.Name, u.cfg.Address = "myppa.go.ence.do", "10.255.0.17"
		u.cfg.GatewayEndpoint, u.cfg.GatewayPublicKey, u.cfg.GatewayAddress = "wg2.ence.do:51821", gatewayKey, "10.255.0.1"

		// Only some addresses can reach the PPA: from the copy in the configuration.
		u.cfg.Access = &bridge.Access{
			Allow: []string{"203.0.113.7/32", "198.51.100.0/24"},
			Deny:  []string{"198.51.100.66/32"},
			AsOf:  time.Date(2027, 1, 1, 12, 0, 0, 0, time.Local),
		}
		u.openAccess()
		shot("access")
		u.go2(pageStatus)
	})
	var hide func()
	on(func() {
		hide = u.phoneDialog("My phone (Android)", func() {}, func() {})
		shot("phone")
	})
	on(hide)
	on(func() { // connected, without a tunnel
		u.mu.Lock()
		u.cancel, u.stats = func() {}, &bridge.Stats{}
		u.mu.Unlock()
		u.stats.Active.Store(2)
		u.stats.Total.Store(148)
		u.state, u.since = bridge.Connected, time.Now().Add(-185*time.Minute)
		u.render()
		shot("status")
		u.mu.Lock()
		u.cancel = nil
		u.mu.Unlock()
	})
}
