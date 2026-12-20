package ppa

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa/ppatest"
)

func setup(t *testing.T, f *ppatest.Fake) *bridge.Config {
	t.Helper()
	c := bridge.NewConfig()
	c.Address = "10.255.0.2"
	if err := Setup(context.Background(), f, "https://krzysztof.ence.do/", false, []byte("pw"), c); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	return c
}

func TestSetupSealsTheKeyAndUnlockOpensIt(t *testing.T) {
	f := ppatest.New()
	c := setup(t, f)

	if c.PrivateKey != "" {
		t.Fatal("the private key stayed in the configuration")
	}
	if c.Name != "krzysztof.go.ence.do" || c.Module.Device != f.Device || c.Module.URL != "https://krzysztof.ence.do" || len(c.ID) != 16 {
		t.Fatalf("configuration: %+v module %+v", c, c.Module)
	}
	if f.Keys[c.Module.KID] != "ENCBRIDGE:"+c.ID {
		t.Fatalf("the key in the module is not found by the bridge's id: %v", f.Keys)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("a sealed configuration without its key must pass: %v", err)
	}

	// What goes to the disk has no private key, and the sealed message is not the key.
	path := filepath.Join(t.TempDir(), "bridge.json")
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("private_key")) {
		t.Fatalf("the file names a private key:\n%s", raw)
	}
	loaded, err := bridge.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}

	private, err := Unlock(context.Background(), f, []byte("pw"), loaded)
	if err != nil {
		t.Fatalf("Unlock: %v", err)
	}
	if pub, err := bridge.PublicKey(private); err != nil || pub != loaded.PublicKey {
		t.Fatalf("the opened key does not match the public key: %v", err)
	}
	if bytes.Contains(raw, []byte(private)) {
		t.Fatal("the private key is in the file")
	}
	if loaded.PrivateKey != "" {
		t.Fatal("Unlock put the key in the configuration")
	}
	// Each login is for one scope, and only the key's own scope at Connect.
	if got := strings.Join(f.Logins, " "); got != "keymgmt:gen keymgmt:use:"+c.Module.KID+" keymgmt:use:"+c.Module.KID {
		t.Fatalf("logins: %s", got)
	}
}

func TestUnlockRefuses(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	c := setup(t, f)
	fails := func(name, want string, c *bridge.Config, f *ppatest.Fake, password string) {
		t.Helper()
		_, err := Unlock(ctx, f, []byte(password), c)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", name, err, want)
		}
	}
	fails("wrong password", "login", c, f, "nope")

	other := clone(f)
	other.Device = "ffffffffffffffffffffffffffffffffffffffff"
	fails("another PPA", "not the PPA", c, other, "pw")

	off := clone(f)
	off.AllowBridge = false
	fails("bridge mode off", "turned off", c, off, "pw")

	renamed := clone(f)
	renamed.Hostname = "other.ence.do"
	fails("module renamed", "name changed", c, renamed, "pw")

	// The file edited to another name, with a module that agrees: the key was sealed for the old name.
	edited := *c
	edited.Name = "other.go.ence.do"
	fails("name edited in the file", "did not open", &edited, renamed, "pw")

	// The bridge's identifier edited: the same.
	edited = *c
	edited.ID = "0000000000000000"
	fails("id edited in the file", "did not open", &edited, f, "pw")

	// Another bridge's public key put in the file: the key opens but is not that one.
	edited = *c
	_, edited.PublicKey, _ = bridge.GenerateKey()
	fails("public key edited in the file", "not the one the gateway knows", &edited, f, "pw")

	plain := bridge.NewConfig()
	fails("not bound", "not bound", plain, f, "pw")
}

func TestSetupNeedsBridgeMode(t *testing.T) {
	f := ppatest.New()
	f.AllowBridge = false
	c := bridge.NewConfig()
	err := Setup(context.Background(), f, "https://krzysztof.ence.do", false, []byte("pw"), c)
	if err == nil || !strings.Contains(err.Error(), "bridge mode is off") {
		t.Fatalf("err = %v", err)
	}
	if c.Module != nil || c.ID != "" {
		t.Fatal("a failed setup changed the configuration")
	}
}

// A module that was just powered up refuses a login until its clock is set: one check-in, then again.
func TestLoginChecksInWhenTheClockIsNotSet(t *testing.T) {
	f := ppatest.New()
	f.ClockSet = false
	setup(t, f)
	if f.Checkins != 1 {
		t.Fatalf("check-ins: %d", f.Checkins)
	}
}

func TestProbe(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	probe := Probe(f)
	up := func(uptime float64, clock bool) {
		f.StatusErr = nil
		f.Status = map[string]interface{}{"uptime": uptime}
		if clock {
			f.Status["ts"] = "2026-12-20T15:46:28Z"
		}
	}
	up(100, true)
	if err := probe(ctx); err != nil {
		t.Fatal(err)
	}
	up(105, true)
	if err := probe(ctx); err != nil {
		t.Fatal(err)
	}
	// One slow answer is not the end; two in a row are.
	f.StatusErr = errors.New("timeout")
	if err := probe(ctx); err != nil {
		t.Fatalf("first miss: %v", err)
	}
	up(110, true)
	if err := probe(ctx); err != nil {
		t.Fatal(err)
	}
	f.StatusErr = errors.New("timeout")
	probe(ctx)
	if err := probe(ctx); !errors.Is(err, ErrGone) {
		t.Fatalf("second miss in a row: %v", err)
	}

	probe = Probe(f)
	up(100, true)
	probe(ctx)
	up(7, true)
	if err := probe(ctx); !errors.Is(err, ErrRestarted) {
		t.Fatalf("uptime went back: %v", err)
	}
	probe = Probe(f)
	up(100, true)
	probe(ctx)
	up(101, false)
	if err := probe(ctx); !errors.Is(err, ErrRestarted) {
		t.Fatalf("the clock is gone: %v", err)
	}
}

// clone is the same module with what it holds shared: a second view of it that a test then changes.
func clone(f *ppatest.Fake) *ppatest.Fake {
	return f.Clone()
}
