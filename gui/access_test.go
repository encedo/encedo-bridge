package main

import (
	"context"
	"image/color"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
	"github.com/encedo/encedo-bridge/ppa/ppatest"
)

func TestAccessPage(t *testing.T) {
	u := newTestUI(t, variantLight)
	f := ppatest.New()
	g := &ppatest.Gateway{Name: "krzysztof.go.ence.do", Deny: []string{"192.0.2.15/32"}}
	prompts := 0
	on(func() {
		u.dial = func(string, bool) ppa.Module { return f }
		u.post = g.Post
		u.askPassword = func(_ string, then func([]byte), _ func()) { prompts++; then([]byte("pw")) }
		if err := ppa.Setup(context.Background(), f, ppa.Password(f, []byte("pw")), "https://krzysztof.ence.do", false, u.cfg); err != nil {
			t.Fatal(err)
		}
		u.cfg.Address = "10.255.0.16"
		u.go2(pageSettings)
	})
	idle := func(what string) {
		t.Helper()
		waitFor(t, what, func() bool { return u.busy == "" })
	}
	asked := func(want string) {
		t.Helper()
		if got := strings.Join(g.Asked, ","); got != want {
			t.Fatalf("asked the gateway: %q, want %q (%s)", got, want, u.problem)
		}
		g.Asked = nil
	}

	// The first time from the gateway, with a login; Save does with the same login.
	on(u.openAccess)
	idle("read")
	asked("get")
	if u.page != pageAccess || u.who.Selected != everyone || u.deny.Text != "192.0.2.15" {
		t.Fatalf("page %v: %s, %q (%s)", u.page, u.who.Selected, u.deny.Text, u.problem)
	}
	snapshot(t, u, "access-everyone")
	on(u.onSaveAccess)
	if u.message != "Nothing changed." {
		t.Fatalf("message %q", u.message)
	}

	// Only these, and none: never sent, because the gateway takes it as everyone.
	on(func() { u.who.SetSelected(onlyThese); u.onSaveAccess() })
	if !u.invalid || !u.accessSave.Disabled() || u.busy != "" {
		t.Fatalf("an empty list was taken: %q", u.problem)
	}
	on(func() { u.allow.SetText("203.0.113.7\n198.51.100.0/24\n10.0.0.300") })
	if !strings.HasPrefix(u.problem, `Allowed, line 3: "10.0.0.300"`) {
		t.Fatalf("problem %q", u.problem)
	}
	snapshot(t, u, "access-mistake")
	on(func() { u.allow.SetText("203.0.113.7\n198.51.100.0/24") })
	if u.invalid || u.problem != "" || u.accessSave.Disabled() {
		t.Fatalf("put right: %q", u.problem)
	}
	asked("")
	on(u.onSaveAccess)
	idle("saved")
	asked("get,set")
	if u.message != "Saved." || len(g.Allow) != 2 || prompts != 1 {
		t.Fatalf("%q, gateway %v, %d prompts", u.message, g.Allow, prompts)
	}
	snapshot(t, u, "access-only")

	// Opened again: from the file, nobody is asked.
	saved, err := bridge.ReadConfig(u.cfgPath)
	if err != nil || saved.Access == nil || len(saved.Access.Allow) != 2 {
		t.Fatalf("not kept: %+v, %v", saved, err)
	}
	on(func() { u.go2(pageSettings); clear(u.tokens); u.openAccess() })
	asked("")
	if u.page != pageAccess || u.busy != "" || u.who.Selected != onlyThese || u.allow.Text != "203.0.113.7\n198.51.100.0/24" || prompts != 1 {
		t.Fatalf("from the file: %q, %d prompts", u.allow.Text, prompts)
	}

	// Changed at the gateway meanwhile: said, and nothing overwritten until the person decides.
	g.Deny = []string{"192.0.2.99/32"}
	on(func() { u.who.SetSelected(everyone); u.onSaveAccess() })
	idle("conflict")
	asked("get")
	if u.theirs == nil || u.who.Selected != everyone || len(g.Allow) != 2 {
		t.Fatalf("no conflict: %q %q", u.message, u.problem)
	}
	snapshot(t, u, "access-conflict")
	on(u.onSaveAccess)
	idle("mine")
	asked("get,set")
	if u.theirs != nil || len(g.Allow) != 0 || g.Deny[0] != "192.0.2.15/32" {
		t.Fatalf("mine not saved: %+v", g)
	}

	// Refused: said in words, what was typed stays.
	g.Status = 409
	on(func() { u.deny.SetText("192.0.2.77"); u.onSaveAccess() })
	idle("refused")
	if !strings.HasPrefix(u.problem, "Another PPA") || u.deny.Text != "192.0.2.77" || u.accessSave.Disabled() {
		t.Fatalf("refused: %q", u.problem)
	}

	// Without the bridge connected the login is kept, and does for Reload too.
	g.Status = 0
	n := prompts
	on(func() { u.go2(pageSettings) })
	if len(u.tokens) == 0 {
		t.Fatal("not connected: the login should do for the Connect")
	}
	on(func() { u.openAccess(); u.loadAccess() })
	idle("reloaded")
	if prompts != n || u.deny.Text != "192.0.2.15" {
		t.Fatalf("reload: %d prompts, %q", prompts-n, u.deny.Text)
	}
}

// While the bridge works no login is kept once the page is left.
func TestAccessForgetsTheLogin(t *testing.T) {
	u := newTestUI(t, variantDark)
	on(func() {
		u.page = pageAccess
		u.tokens["scope"] = "token"
		u.mu.Lock()
		u.cancel = func() {}
		u.mu.Unlock()
		u.go2(pageStatus)
		u.mu.Lock()
		u.cancel = nil
		u.mu.Unlock()
	})
	if len(u.tokens) != 0 {
		t.Fatal("the login is still kept")
	}
}

// A choice that was clicked does not keep the ring of the keyboard's focus: the page is made anew after
// each one, and the rings of both stayed.
func TestNoRingAfterAChoice(t *testing.T) {
	u := newTestUI(t, variantLight)
	on(func() {
		u.cfg.Name = "myppa.go.ence.do"
		u.page = pageAccess
		u.render()
	})
	choices := func() []fyne.CanvasObject { return test.WidgetRenderer(u.who).Objects() }
	rings := func() (n int) {
		for _, c := range choices() {
			for _, o := range test.WidgetRenderer(c.(fyne.Widget)).Objects() {
				if ring, ok := o.(*canvas.Circle); ok && ring.FillColor != color.Transparent {
					n++
				}
			}
		}
		return n
	}
	choose := func(i int) { choices()[i].(fyne.Tappable).Tapped(&fyne.PointEvent{}) }
	on(func() {
		for _, i := range []int{1, 0, 1} {
			if choose(i); rings() != 0 {
				t.Errorf("choice %d: %d rings", i, rings())
			}
		}
		choose(1) // the same again: nothing changes, until the page is left
		u.go2(pageSettings)
		u.page = pageAccess
		if u.render(); rings() != 0 {
			t.Errorf("back on the page: %d rings", rings())
		}
	})
	snapshot(t, u, "access-chosen")
}
