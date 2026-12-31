package ppa

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa/ppatest"
)

func TestParseAddresses(t *testing.T) {
	list, err := ParseAddresses([]string{" 203.0.113.7 ", "", "198.51.100.9/24", "203.0.113.7/32"})
	if got := strings.Join(Addresses(list), " "); err != nil || got != "203.0.113.7 198.51.100.0/24" {
		t.Fatalf("%q, %v", got, err)
	}
	if list, err := ParseAddresses(nil); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("nothing: %v, %v", list, err)
	}
	for _, bad := range []string{"10.0.0.300", "2001:db8::1", "2001:db8::/32", "10.0.0.0/33", "::ffff:10.0.0.1", "example.com", "10.0.0.1 10.0.0.2"} {
		var at *AddressError
		if _, err := ParseAddresses([]string{"10.0.0.1", bad}); !errors.As(err, &at) || at.Entry != 2 || at.Text != bad {
			t.Errorf("%s: %v", bad, err)
		}
	}
	many := make([]string, accessMax+1)
	for i := range many {
		many[i] = fmt.Sprintf("10.0.%d.%d", i/256, i%256)
	}
	if _, err := ParseAddresses(many); err == nil {
		t.Error("more than the gateway takes")
	}
}

func TestAccess(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	c := setup(t, f)
	login := Password(f, []byte("pw"))
	g := &ppatest.Gateway{Name: c.Name, Deny: []string{"192.0.2.15/32"}}

	if _, _, ok := KnownAccess(c); ok {
		t.Fatal("known before the gateway was asked")
	}
	a, err := GetAccess(ctx, f, login, c, g.Post)
	if err != nil || len(a.Allow) != 0 || strings.Join(Addresses(a.Deny), " ") != "192.0.2.15" {
		t.Fatalf("get: %+v, %v", a, err)
	}
	// The nonce is the gateway's challenge followed by what it binds; the attestation is for this gateway.
	if at := f.LastAttest; len(at.Nonce) != 64 || at.Aud != "wg2.ence.do" || at.KID != c.Module.KID {
		t.Fatalf("attestation: %+v", at)
	}
	a.Allow, _ = ParseAddresses([]string{"203.0.113.7", "198.51.100.0/24"})
	if a, err = SetAccess(ctx, f, login, c, g.Post, a); err != nil || !slices.Equal(g.Allow, []string{"203.0.113.7/32", "198.51.100.0/24"}) || len(a.Allow) != 2 {
		t.Fatalf("set: %+v, gateway %v, %v", a, g.Allow, err)
	}

	// The copy survives the file, and a new setup forgets it.
	path := filepath.Join(t.TempDir(), "bridge.json")
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	c, err = bridge.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if known, at, ok := KnownAccess(c); !ok || !known.Equal(a) || at.IsZero() {
		t.Fatalf("kept: %+v %v %v", known, at, ok)
	}
	if _, err := Unlock(ctx, f, login, c); err != nil {
		t.Fatalf("the copy keeps the key from opening: %v", err)
	}
	again := *c
	if err := Setup(ctx, f, login, "https://krzysztof.ence.do", false, &again); err != nil || again.Access != nil {
		t.Fatalf("after a new setup: %v, %v", again.Access, err)
	}

	for want, refuse := range map[string]*ppatest.Gateway{
		"register it again":   {Status: 403, Reason: "this module has no bridge registered with this public_key"},
		"attestation expired": {Status: 403, Reason: "attestation expired"},
		"another PPA":         {Status: 409, Reason: "the name is still held by another module's bridge"},
		"in a minute":         {Status: 429},
	} {
		if _, err := GetAccess(ctx, f, login, c, refuse.Post); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: %v, want %q", refuse.Status, err, want)
		}
	}
	// An answer that is not understood is not "everyone", and leaves the copy alone.
	for _, reply := range []string{`{"name":"other.go.ence.do","allow":[],"deny":[]}`, `{"name":"krzysztof.go.ence.do"}`, `{"name":"krzysztof.go.ence.do","allow":["2001:db8::/32"],"deny":[]}`} {
		post := func(ctx context.Context, url string, body []byte) (int, []byte, error) {
			if strings.HasSuffix(url, "/challenge") {
				return g.Post(ctx, url, body)
			}
			return 200, []byte(reply), nil
		}
		if _, err := GetAccess(ctx, f, login, c, post); err == nil || len(c.Access.Allow) != 2 {
			t.Errorf("%s: %v, copy %+v", reply, err, c.Access)
		}
	}
}

// With the attestation service's challenge the lists go with both requests, and its id with the second.
func TestAccessServiceChallenge(t *testing.T) {
	f := ppatest.New()
	c := setup(t, f)
	nonce, id := bytes.Repeat([]byte{0xA7}, 32), strings.Repeat("ab", 16)
	var sent []map[string]any
	post := func(_ context.Context, url string, body []byte) (int, []byte, error) {
		var r map[string]any
		json.Unmarshal(body, &r)
		sent = append(sent, r)
		if strings.HasSuffix(url, "/bridge/acl/challenge") {
			return 200, []byte(fmt.Sprintf(`{"mode":"attest","challenge":%q,"expires":300,"request":{"nonce":%q,"aud":"wg2.ence.do","kid":%q,"pop_args":{"enc":"ZW5j"}}}`,
				id, base64.StdEncoding.EncodeToString(nonce), c.Module.KID)), nil
		}
		return 200, []byte(`{"name":"krzysztof.go.ence.do","allow":[],"deny":["192.0.2.15/32"]}`), nil
	}
	deny, _ := ParseAddresses([]string{"192.0.2.15"})
	if _, err := SetAccess(context.Background(), f, Password(f, []byte("pw")), c, post, Access{Deny: deny}); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[0]["kid"] != c.Module.KID || sent[1]["challenge"] != id || sent[1]["attestation"] == "" || !bytes.Equal(f.LastAttest.Nonce, nonce) || f.LastAttest.Pop == nil {
		t.Fatalf("sent %v, attestation %+v", sent, f.LastAttest)
	}
	for _, r := range sent {
		if r["action"] != "set" || fmt.Sprint(r["allow"]) != "[]" || fmt.Sprint(r["deny"]) != "[192.0.2.15/32]" {
			t.Fatalf("lists sent: %v", r)
		}
	}
}
