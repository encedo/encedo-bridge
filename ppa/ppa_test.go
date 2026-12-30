package ppa

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	hem "github.com/encedo/hem-sdk-go"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa/ppatest"
)

func init() {
	LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.168.7.1")}, nil
	}
}

func setup(t *testing.T, f *ppatest.Fake) *bridge.Config {
	t.Helper()
	c := bridge.NewConfig()
	c.Address, c.GatewayAddress = "10.255.0.2", "10.255.0.1"
	c.GatewayPublicKey, c.GatewayEndpoint = "aMWpqlwj9M6zpnfIqqBP7Ff/pi8SsSpHUeyI/li8UEU=", "wg2.ence.do:51821"
	if err := Setup(context.Background(), f, Password(f, []byte("pw")), "https://krzysztof.ence.do/", false, c); err != nil {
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
	if c.Name != "krzysztof.go.ence.do" || c.Module.Device != f.Device || c.Module.URL != "https://krzysztof.ence.do" || c.ID != "" {
		t.Fatalf("configuration: %+v module %+v", c, c.Module)
	}
	if c.Target != "192.168.7.1" {
		t.Fatalf("target %q, not the address of the module's name", c.Target)
	}
	if d := f.Keys[c.Module.KID]; !strings.HasPrefix(d, "ENCBRIDGE:") || len(d) != len("ENCBRIDGE:")+16 {
		t.Fatalf("the key in the module is not marked as a bridge's: %v", f.Keys)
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

	private, err := Unlock(context.Background(), f, Password(f, []byte("pw")), loaded)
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

func TestPhone(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	c := setup(t, f)
	f.Logins, f.ClockSet = nil, false // as after a power-up

	private, err := Unlock(ctx, f, Phone(f, "a note"), c)
	if err != nil {
		t.Fatalf("Unlock: %v", err)
	}
	if pub, err := bridge.PublicKey(private); err != nil || pub != c.PublicKey {
		t.Fatalf("the opened key does not match the public key: %v", err)
	}
	// One approval, for the bridge's key only, and no password.
	if got := strings.Join(f.Logins, ","); got != "phone keymgmt:use:"+c.Module.KID {
		t.Fatalf("logins: %s", got)
	}
	if f.LastRemote.Note != "a note" || f.LastRemote.PollTimeout != PhoneTimeout {
		t.Fatalf("request to the phone: %+v", f.LastRemote)
	}

	for code, want := range map[string]string{"denied": "refused on the phone", "timeout": "no answer from the phone"} {
		f.Phone = &hem.HemError{Message: "x", Code: code}
		if private, err := Unlock(ctx, f, Phone(f, ""), c); private != "" || err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", code, err, want)
		}
	}

	// The checks of the module stay the same as with the password.
	other := clone(f)
	other.Device = "ffffffffffffffffffffffffffffffffffffffff"
	if _, err := Unlock(ctx, other, Phone(other, ""), c); err == nil || !strings.Contains(err.Error(), "not the PPA") {
		t.Errorf("another PPA: %v", err)
	}
}

// One approval on the phone serves everything that needs the same scope; a token about to end does not.
func TestPhoneKeepsTheToken(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	c := bridge.NewConfig()
	login := Phone(f, "")
	if err := Setup(ctx, f, login, "https://krzysztof.ence.do", false, c); err != nil {
		t.Fatal(err)
	}
	if _, err := Unlock(ctx, f, login, c); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(f.Logins, ","), "phone keymgmt:gen,phone keymgmt:use:"+c.Module.KID; got != want {
		t.Fatalf("logins: %s, want %s", got, want)
	}
	jwt := func(exp time.Time) string {
		return "h." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp.Unix()))) + ".s"
	}
	if expiring(jwt(time.Now().Add(time.Minute))) || !expiring(jwt(time.Now().Add(10*time.Second))) {
		t.Fatal("expiring reads exp wrong")
	}
}

func TestBridgeKeysAndPhones(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	if p, err := PairedPhones(ctx, f); err != nil || len(p) != 0 {
		t.Fatalf("no phone: %v %v", p, err)
	}
	f.Phones = []string{"My phone"}
	if p, err := PairedPhones(ctx, f); err != nil || len(p) != 1 || p[0] != "My phone" {
		t.Fatalf("a phone: %v %v", p, err)
	}
	c := setup(t, f)
	keys, err := BridgeKeys(ctx, f)
	if err != nil || len(keys) != 1 || keys[0].KID != c.Module.KID {
		t.Fatalf("bridge keys: %v %v", keys, err)
	}
	if err := DeleteBridgeKey(ctx, f, Password(f, []byte("pw")), keys[0].KID); err != nil {
		t.Fatal(err)
	}
	if keys, _ := BridgeKeys(ctx, f); len(keys) != 0 {
		t.Fatalf("not deleted: %v", keys)
	}
	f.NoSearch = true
	if _, err := PairedPhones(ctx, f); err == nil {
		t.Fatal("a refused search is not \"no phone\"")
	}
}

func TestUnlockRefuses(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	c := setup(t, f)
	fails := func(name, want string, c *bridge.Config, f *ppatest.Fake, password string) {
		t.Helper()
		_, err := Unlock(ctx, f, Password(f, []byte(password)), c)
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

	// An identifier added: the same.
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
	err := Setup(context.Background(), f, Password(f, []byte("pw")), "https://krzysztof.ence.do", false, c)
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
		// As the SDK gives it: a json.Number, not a float64.
		f.Status = map[string]interface{}{"uptime": json.Number(strconv.FormatFloat(uptime, 'f', -1, 64))}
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

func TestRegister(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	c := setup(t, f)
	c.Address = ""
	var sent map[string]string
	var sentURL string
	answer := `{"name":"krzysztof.go.ence.do","address":"10.255.0.16","state":"pending","gateway_public_key":"GWKEY","gateway_endpoint":"wg2.ence.do:51821","gateway_address":"10.255.0.1"}`
	status := 200
	challenge := bytes.Repeat([]byte{0xC5}, 32)
	challengeStatus, asked := 200, ""
	post := func(_ context.Context, url string, body []byte) (int, []byte, error) {
		if strings.HasSuffix(url, "/bridge/challenge") {
			asked = string(body)
			return challengeStatus, []byte(`{"challenge":"` + base64.StdEncoding.EncodeToString(challenge) + `","expires":300}`), nil
		}
		sentURL, sent = url, nil
		json.Unmarshal(body, &sent)
		return status, []byte(answer), nil
	}
	reg, err := Register(ctx, f, Password(f, []byte("pw")), c, post)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if sentURL != "https://wg2.ence.do:8080/bridge/register" || sent["public_key"] != c.PublicKey || sent["attestation"] == "" || sent["crt"] == "" {
		t.Fatalf("sent to %s: %v", sentURL, sent)
	}
	// The attestation is for this gateway, binds this WireGuard key and attests the bridge's key in the module.
	pub, _ := base64.StdEncoding.DecodeString(c.PublicKey)
	want := sha256.Sum256(pub)
	// The nonce is the gateway's challenge followed by the hash of the key the challenge was asked for.
	if !strings.Contains(asked, c.PublicKey) {
		t.Fatalf("the challenge was not asked for this key: %s", asked)
	}
	if a := f.LastAttest; a.Aud != "wg2.ence.do" || !bytes.Equal(a.Nonce, append(append([]byte(nil), challenge...), want[:]...)) || a.KID != c.Module.KID || strings.Join(a.Scope, ",") != "host,device,key" {
		t.Fatalf("attestation request: %+v", a)
	}
	if reg.State != "pending" || c.Address != "10.255.0.16" || c.GatewayPublicKey != "GWKEY" {
		t.Fatalf("after the registration: %+v, config address %q key %q", reg, c.Address, c.GatewayPublicKey)
	}

	// Refused: the gateway's reason is passed on and the configuration is left alone.
	status, answer = 403, `{"error":"bridge mode is off in the module"}`
	if _, err := Register(ctx, f, Password(f, []byte("pw")), c, post); err == nil || !strings.Contains(err.Error(), "bridge mode is off") {
		t.Fatalf("refused: %v", err)
	}
	// An answer for another name is not taken.
	status, answer = 200, `{"name":"other.go.ence.do","address":"10.255.0.99","state":"pending","gateway_public_key":"K","gateway_endpoint":"e:1","gateway_address":"10.255.0.1"}`
	if _, err := Register(ctx, f, Password(f, []byte("pw")), c, post); err == nil || c.Address != "10.255.0.16" {
		t.Fatalf("an answer for another bridge: err %v, address %q", err, c.Address)
	}
	// No challenge from the gateway: nothing is asked of the module's attestation.
	challengeStatus, f.LastAttest = 429, hem.AttestOpts{}
	if _, err := Register(ctx, f, Password(f, []byte("pw")), c, post); err == nil || !strings.Contains(err.Error(), "no challenge") || f.LastAttest.Aud != "" {
		t.Fatalf("without a challenge: err %v, attestation asked %+v", err, f.LastAttest)
	}
	challengeStatus = 200
	if _, err := Register(ctx, f, Password(f, []byte("bad")), c, post); err == nil {
		t.Fatal("registered with a wrong password")
	}
}

// With the service's challenge the gateway passes on, the module is asked for exactly that request and
// for the proof that it holds the sealing key; the challenge's id goes back with the registration.
func TestRegisterServiceChallenge(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	c := setup(t, f)
	nonce, enc, id := bytes.Repeat([]byte{0xA7}, 32), []byte("hpke enc"), strings.Repeat("ab", 16)
	aud, kid := "wg2.ence.do", c.Module.KID
	var asked, sent map[string]string
	post := func(_ context.Context, url string, body []byte) (int, []byte, error) {
		if strings.HasSuffix(url, "/bridge/challenge") {
			asked = nil
			json.Unmarshal(body, &asked)
			return 200, []byte(fmt.Sprintf(`{"mode":"attest","challenge":%q,"expires":300,"request":{"nonce":%q,"aud":%q,"kid":%q,"pop_args":{"enc":%q}}}`,
				id, base64.StdEncoding.EncodeToString(nonce), aud, kid, base64.StdEncoding.EncodeToString(enc))), nil
		}
		sent = nil
		json.Unmarshal(body, &sent)
		return 200, []byte(`{"name":"krzysztof.go.ence.do","address":"10.255.0.16","state":"pending","gateway_public_key":"GWKEY","gateway_endpoint":"wg2.ence.do:51821","gateway_address":"10.255.0.1"}`), nil
	}
	if reg, err := Register(ctx, f, Password(f, []byte("pw")), c, post); err != nil || !reg.Proof {
		t.Fatalf("Register: %v, proof %v", err, reg.Proof)
	}
	if asked["public_key"] != c.PublicKey || asked["kid"] != kid || asked["key_type"] != "MLKEM768" || asked["pubkey"] == "" {
		t.Fatalf("challenge asked with: %v", asked)
	}
	a := f.LastAttest
	if !bytes.Equal(a.Nonce, nonce) || a.Aud != "wg2.ence.do" || a.KID != kid || a.Pop == nil || !bytes.Equal(a.Pop.Enc, enc) || strings.Join(a.Scope, ",") != "host,device,key" {
		t.Fatalf("attestation request: %+v", a)
	}
	if sent["challenge"] != id || sent["attestation"] == "" || sent["public_key"] != c.PublicKey {
		t.Fatalf("registration sent: %v", sent)
	}

	// A request for another verifier or another key is not passed to the module.
	for _, bad := range []*string{&aud, &kid} {
		keep := *bad
		*bad = strings.Repeat("0", 32)
		f.LastAttest = hem.AttestOpts{}
		if _, err := Register(ctx, f, Password(f, []byte("pw")), c, post); err == nil || f.LastAttest.Aud != "" {
			t.Fatalf("a request that is not for this bridge: err %v, asked %+v", err, f.LastAttest)
		}
		*bad = keep
	}

	// A module that does not give the key's public part: the gateway is asked for its own challenge.
	f.NoPubKey = true
	Register(ctx, f, Password(f, []byte("pw")), c, post)
	if _, has := asked["kid"]; has || asked["public_key"] != c.PublicKey {
		t.Fatalf("without the public part: %v", asked)
	}
}

// A file made before 0.9.0 has an identifier, bound to the sealed key: it still opens.
func TestUnlockOpensAnEarlierFile(t *testing.T) {
	ctx := context.Background()
	f := ppatest.New()
	c := setup(t, f)
	private, err := Unlock(ctx, f, Password(f, []byte("pw")), c)
	if err != nil {
		t.Fatal(err)
	}
	c.ID = "4f1c09d2a7b35e88"
	if want := "encedo-bridge:v1\n4f1c09d2a7b35e88\nkrzysztof.go.ence.do\n" + f.Device; string(c.Binding()) != want {
		t.Fatalf("binding %q, want %q", c.Binding(), want)
	}
	raw, _ := base64.StdEncoding.DecodeString(private)
	sealed, err := f.HpkeSeal(ctx, "token:keymgmt:use:"+c.Module.KID, c.Module.KID, raw, hem.HpkeOpts{Info: []byte(bridge.KeyInfo), AAD: c.Binding()})
	if err != nil {
		t.Fatal(err)
	}
	c.Module.Ct = base64.StdEncoding.EncodeToString(sealed.Ct)
	path := filepath.Join(t.TempDir(), "bridge.json")
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := bridge.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Unlock(ctx, f, Password(f, []byte("pw")), loaded); err != nil || got != private {
		t.Fatalf("an earlier file does not open: %v", err)
	}
}
