package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// A bridge set up by an earlier version is found in the new place; an empty one is left alone, and
// one that is in the new place already is never replaced.
func TestConfigPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the place did not change")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	want := filepath.Join(home, ".config", "encedo-bridge", "bridge.json")
	oldDir, err := oldConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(oldDir, configName)
	check := func(moved bool, address string) {
		t.Helper()
		if p, err := ConfigPath(); err != nil || p != want {
			t.Fatalf("%s, %v; want %s", p, err, want)
		}
		if _, err := os.Stat(old); errors.Is(err, os.ErrNotExist) != moved {
			t.Fatalf("moved: want %v, old file: %v", moved, err)
		}
		if address != "" {
			if c, err := ReadConfig(want); err != nil || c.Address != address {
				t.Fatalf("%+v, %v; want address %s", c, err, address)
			}
		}
	}
	c := NewConfig()
	if err := c.Save(old); err != nil {
		t.Fatal(err)
	}
	check(false, "")
	c.Address = "10.255.0.16"
	if err := c.Save(old); err != nil {
		t.Fatal(err)
	}
	check(true, "10.255.0.16")
	c.Address = "10.255.0.99"
	if err := c.Save(old); err != nil {
		t.Fatal(err)
	}
	check(false, "10.255.0.16")

	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	if d, err := ConfigDir(); err != nil || d != filepath.Join(home, "xdg", "encedo-bridge") {
		t.Fatalf("with XDG_CONFIG_HOME: %s, %v", d, err)
	}
}

// The usual ports and keepalive are not written; others are, a keepalive of 0 too.
func TestSaveLeavesTheUsualOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bridge.json")
	c := NewConfig()
	c.Address = "10.255.0.16"
	for _, unusual := range []bool{false, true} {
		if unusual {
			c.Keepalive, c.Ports, c.GatewayAPI = 0, []int{80, 443}, "https://gw.example:8080"
		}
		if err := c.Save(path); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(path)
		for _, field := range []string{"keepalive", "ports", "gateway_api"} {
			if strings.Contains(string(raw), field) != unusual {
				t.Fatalf("%s, unusual %v, written: %s", field, unusual, raw)
			}
		}
		if back, err := ReadConfig(path); err != nil || !reflect.DeepEqual(back, c) {
			t.Fatalf("read back %+v, %v; want %+v", back, err, c)
		}
	}
}

// HTTPS alone unless HTTP is asked for; other ports of a file written by hand stay.
func TestForwardHTTP(t *testing.T) {
	c := NewConfig()
	if c.ForwardsHTTP() || !reflect.DeepEqual(c.Ports, []int{443}) {
		t.Fatalf("a new bridge passes on %v", c.Ports)
	}
	for _, x := range []struct {
		on          bool
		ports, want []int
	}{
		{true, []int{443}, []int{80, 443}},
		{true, []int{80, 443}, []int{80, 443}},
		{false, []int{80, 443, 8443}, []int{443, 8443}},
		{false, []int{80}, []int{443}},
	} {
		c.Ports = x.ports
		if c.ForwardHTTP(x.on); !reflect.DeepEqual(c.Ports, x.want) || c.ForwardsHTTP() != x.on {
			t.Errorf("%v, HTTP %v: %v, want %v", x.ports, x.on, c.Ports, x.want)
		}
	}
}
