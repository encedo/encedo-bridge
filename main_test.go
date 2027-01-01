package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	hem "github.com/encedo/hem-sdk-go"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
	"github.com/encedo/encedo-bridge/ppa/ppatest"
	"github.com/encedo/encedo-bridge/version"
)

func init() {
	ppa.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.168.7.1")}, nil
	}
}

// silent is a PPA whose phone is never answered.
type silent struct{ *ppatest.Fake }

func (silent) AuthRemote(ctx context.Context, _ string, _ hem.RemoteOpts) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

type bench struct {
	*testing.T
	f    *ppatest.Fake
	m    ppa.Module
	path string
	out  bytes.Buffer
	ran  *bridge.Config // what the last bridge was started with
	// hidden counts the password prompts.
	hidden  int
	refused bool // the gateway refuses to register
	lists   ppatest.Gateway
}

func newBench(t *testing.T) *bench {
	t.Setenv(passwordEnv, "")
	f := ppatest.New()
	return &bench{T: t, f: f, m: f, path: filepath.Join(t.TempDir(), "bridge.json")}
}

// do runs a command line; typed is what the person types, line by line ("" with tty: nothing at all).
func (b *bench) do(tty bool, typed string, args ...string) error {
	b.Helper()
	b.out.Reset()
	b.ran = nil
	b.f.Logins = nil
	var in io.Reader = strings.NewReader(typed)
	if tty { // a terminal does not end after the last line
		r, w := io.Pipe()
		go io.WriteString(w, typed)
		b.Cleanup(func() { w.Close() })
		in = r
	}
	x := &cli{
		con: &console{out: &b.out, tty: tty, in: bufio.NewReader(in), hidden: func(context.Context) ([]byte, error) {
			b.hidden++
			return []byte("pw"), nil
		}},
		dial: func(string, bool) ppa.Module { return b.m },
		post: func(ctx context.Context, url string, body []byte) (int, []byte, error) {
			if strings.Contains(url, "/bridge/acl") {
				return b.lists.Post(ctx, url, body)
			}
			if strings.HasSuffix(url, "/challenge") {
				reply, _ := json.Marshal(map[string][]byte{"challenge": make([]byte, 32)})
				return 200, reply, nil
			}
			if b.refused {
				return 403, []byte(`{"error":"not now"}`), nil
			}
			return 200, []byte(`{"name":"krzysztof.go.ence.do","address":"10.255.0.16","state":"pending","gateway_public_key":"` +
				"aMWpqlwj9M6zpnfIqqBP7Ff/pi8SsSpHUeyI/li8UEU=" + `","gateway_endpoint":"wg2.ence.do:51821","gateway_address":"10.255.0.1"}`), nil
		},
		run: func(_ context.Context, c *bridge.Config, _ bridge.Options) error { cp := *c; b.ran = &cp; return nil },
	}
	return x.command(context.Background(), append(args, "-config", b.path))
}

func (b *bench) ok(err error) {
	b.Helper()
	if err != nil {
		b.Fatalf("%v\n%s", err, b.out.String())
	}
}

func (b *bench) connected() {
	b.Helper()
	if b.ran == nil {
		b.Fatalf("the bridge was not started\n%s", b.out.String())
	}
	if pub, err := bridge.PublicKey(b.ran.PrivateKey); err != nil || pub != b.ran.PublicKey {
		b.Fatal("the bridge was started without its key")
	}
	if raw, err := os.ReadFile(b.path); err != nil || strings.Contains(string(raw), b.ran.PrivateKey) {
		b.Fatalf("the key is on the disk in the clear, or no file: %v", err)
	}
}

func (b *bench) logins(want string) {
	b.Helper()
	if got := strings.Join(b.f.Logins, ","); got != want {
		b.Fatalf("logins: %q, want %q", got, want)
	}
}

const kid1 = "00000000000000000000000000000001"

// The bare program sets up, registers and connects; the next time it only connects.
func TestStartWithPhone(t *testing.T) {
	b := newBench(t)
	b.f.Phones = []string{"My phone"}
	b.ok(b.do(true, "krzysztof.ence.do\n"))
	b.connected()
	b.logins("phone keymgmt:gen,phone keymgmt:use:" + kid1) // two approvals for all of it
	b.ok(b.do(true, ""))
	b.connected()
	b.logins("phone keymgmt:use:" + kid1)
	if b.hidden != 0 {
		t.Fatal("asked for the password")
	}
}

func TestStartWithPassword(t *testing.T) {
	b := newBench(t)
	b.ok(b.do(true, "https://krzysztof.ence.do\n"))
	b.connected()
	if b.hidden != 1 {
		t.Fatalf("%d password prompts, want 1", b.hidden)
	}
	b.f.NoSearch = true // the module does not tell about its phones
	b.ok(b.do(false, "pw\n"))
	b.connected()
	b.f.NoSearch, b.f.Phones = false, []string{"My phone"}
	t.Setenv(passwordEnv, "pw") // given on purpose: nobody may be there to pick up the phone
	b.ok(b.do(false, ""))
	b.logins("keymgmt:use:" + kid1)
}

func TestChoiceOfLogin(t *testing.T) {
	b := newBench(t)
	b.ok(b.do(true, "krzysztof.ence.do\n"))
	b.hidden = 0
	if err := b.do(true, "", "run", "-phone"); err == nil || !strings.Contains(err.Error(), "no phone is paired") {
		t.Fatalf("-phone without a phone: %v", err)
	}
	b.f.Phones = []string{"My phone"}
	b.ok(b.do(true, "", "run", "-password"))
	b.logins("keymgmt:use:" + kid1)

	b.m = silent{b.f} // Enter instead of an answer on the phone
	b.ok(b.do(true, "\n"))
	b.connected()
	b.logins("keymgmt:use:" + kid1)

	b.m, b.hidden = b.f, 0
	b.f.Phone = &hem.HemError{Code: "timeout"}
	b.ok(b.do(true, "\n"))
	b.connected()
	if b.hidden != 1 {
		t.Fatal("no answer on the phone: the password was not asked for")
	}
	if err := b.do(true, "\n", "run", "-phone"); !errors.Is(err, ppa.ErrNoAnswer) || b.hidden != 1 {
		t.Fatalf("-phone fell back to the password: %v", err)
	}
	b.f.Phone = &hem.HemError{Code: "denied"}
	if err := b.do(true, "\n"); !errors.Is(err, ppa.ErrRefused) || b.ran != nil || b.hidden != 1 {
		t.Fatalf("refused on the phone: %v", err)
	}
}

// The PPA has a bridge's key but this computer has no configuration: say so, ask, and delete the
// old key only when told to.
func TestAnotherBridge(t *testing.T) {
	b := newBench(t)
	b.ok(b.do(true, "krzysztof.ence.do\n"))
	b.path = filepath.Join(t.TempDir(), "new.json")
	if err := b.do(true, "krzysztof.ence.do\n\n"); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("Enter is not yes: %v", err)
	}
	if _, err := os.Stat(b.path); err == nil || len(b.f.Keys) != 1 || len(b.f.Logins) != 0 {
		t.Fatal("something was changed")
	}
	b.ok(b.do(true, "krzysztof.ence.do\ny\n\n"))
	b.connected()
	if len(b.f.Keys) != 2 || !strings.Contains(b.out.String(), "already has a bridge") {
		t.Fatalf("the old key was deleted without a yes, or not mentioned\n%s", b.out.String())
	}

	b.f.Keys = map[string]string{kid1: b.f.Keys[kid1]}
	b.path = filepath.Join(t.TempDir(), "third.json")
	b.ok(b.do(true, "krzysztof.ence.do\ny\ny\n"))
	b.connected()
	if _, old := b.f.Keys[kid1]; old || len(b.f.Keys) != 1 {
		t.Fatalf("keys: %v", b.f.Keys)
	}
}

// A refused registration is taken up again by the next start.
func TestStartRegistersWhatIsNot(t *testing.T) {
	b := newBench(t)
	b.refused = true
	if err := b.do(true, "krzysztof.ence.do\n"); err == nil || b.ran != nil {
		t.Fatalf("refused: %v", err)
	}
	if err := b.do(true, "", "run"); err == nil {
		t.Fatal("run started a bridge that is not registered")
	}
	b.refused = false
	b.ok(b.do(true, ""))
	b.connected()
	if len(b.f.Keys) != 1 {
		t.Fatal("set up twice")
	}
}

func TestCommandLine(t *testing.T) {
	b := newBench(t)
	for want, args := range map[string][]string{
		"unknown command": {"status"},
		"choose one":      {"run", "-phone", "-password"},
		"bridge.json: ":   {"run"},
		"give the PPA's":  {"setup"},
		"not expected":    {"run", "extra"},
	} {
		if err := b.do(false, "", args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", args, err, want)
		}
	}
	b.ok(b.do(true, "", "setup", "-module", "https://krzysztof.ence.do"))
	if b.ran != nil {
		t.Error("setup started the bridge")
	}
	if err := b.do(true, "", "-module", "https://other.ence.do"); err == nil || !strings.Contains(err.Error(), "already set up") {
		t.Errorf("-module with a bridge that is set up: %v", err)
	}
}

// The first look asks the gateway, the next ones the configuration; a list not given stays.
func TestAccess(t *testing.T) {
	b := newBench(t)
	if err := b.do(true, "", "access"); err == nil {
		t.Fatal("access without a bridge")
	}
	b.ok(b.do(true, "", "setup", "-module", "krzysztof.ence.do"))
	b.lists = ppatest.Gateway{Name: "krzysztof.go.ence.do", Deny: []string{"192.0.2.15/32"}}
	says := func(asked string, words ...string) {
		t.Helper()
		if got := strings.Join(b.lists.Asked, ","); got != asked {
			t.Fatalf("asked the gateway: %q, want %q", got, asked)
		}
		for _, w := range words {
			if !strings.Contains(b.out.String(), w) {
				t.Fatalf("no %q in:\n%s", w, b.out.String())
			}
		}
		b.lists.Asked = nil
	}
	b.ok(b.do(true, "", "access"))
	says("get", "  everyone\n", "  192.0.2.15\n")
	b.logins("keymgmt:use:" + kid1)
	b.ok(b.do(true, "", "access"))
	says("", "  everyone\n", "  192.0.2.15\n")
	b.logins("")
	b.ok(b.do(true, "", "access", "-allow", "203.0.113.7, 198.51.100.0/24"))
	says("get,set", "  203.0.113.7\n  198.51.100.0/24\n", "  192.0.2.15\n")
	b.ok(b.do(true, "", "access", "-allow", "everyone", "-deny", "none"))
	says("set", "  everyone\n", "  none\n")
	b.lists.Deny = []string{"192.0.2.99/32"} // by the administrator
	b.ok(b.do(true, "", "access", "-reload"))
	says("get", "  192.0.2.99\n")
	for _, bad := range []string{"", " , ", "none", "10.0.0.300"} { // none of these may let everyone in
		if err := b.do(true, "", "access", "-allow", bad); err == nil || len(b.f.Logins) != 0 {
			t.Errorf("-allow %q: %v", bad, err)
		}
	}
	says("")
	b.ok(b.do(true, "", "run")) // the file with the copy still works
	b.connected()
}

// Only version -check asks for the newest version.
func TestVersionCheck(t *testing.T) {
	var out bytes.Buffer
	asked, answer := 0, "99.0.0"
	x := &cli{con: &console{out: &out}, latest: func(context.Context) (string, error) { asked++; return answer, nil }}
	for _, c := range []struct {
		args   []string
		answer string
		want   string
		asked  int
	}{
		{[]string{"version"}, "99.0.0", "encedo-bridge " + version.Number, 0},
		{[]string{"version", "-check"}, "99.0.0", "99.0.0 is available: https://github.com/encedo/encedo-bridge/releases/tag/v99.0.0", 1},
		{[]string{"version", "-check"}, version.Number, "no newer version", 2},
	} {
		out.Reset()
		answer = c.answer
		if err := x.command(context.Background(), c.args); err != nil || !strings.Contains(out.String(), c.want) || asked != c.asked {
			t.Errorf("%v: %q, %v, asked %d", c.args, out.String(), err, asked)
		}
	}
}
