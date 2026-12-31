// Package ppatest is a stand-in PPA for tests of the bridge and its window.
package ppatest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	hem "github.com/encedo/hem-sdk-go"
)

// Fake stands in for a PPA in tests: it keeps what was sealed and opens it only for the same key,
// info and additional data, as HPKE does.
type Fake struct {
	Password    string
	Device      string
	Hostname    string
	AllowBridge bool
	ClockSet    bool
	Status      map[string]interface{}
	StatusErr   error

	Keys   map[string]string // kid -> descr
	sealed map[string][]byte // kid|info|aad|ct -> message
	mu     sync.Mutex
	// LastAttest is the last attestation request, for a test to look at.
	LastAttest hem.AttestOpts
	Checkins   int
	Logins     []string
	NoPubKey   bool
	// Phones are the labels of the paired phones; NoSearch refuses a search without a login.
	Phones   []string
	NoSearch bool
	// Phone is what the paired phone answers: nil approves the request.
	Phone error
	// LastRemote is the last request sent to the phone.
	LastRemote hem.RemoteOpts
}

// New is a module with the password "pw", named krzysztof.ence.do, with bridge mode on and its clock set.
func New() *Fake {
	return &Fake{Password: "pw", Device: "16019ba7c75d920e498f12a5b77ea950d1ca2904", Hostname: "krzysztof.ence.do",
		AllowBridge: true, ClockSet: true, Keys: map[string]string{}, sealed: map[string][]byte{}}
}

func (f *Fake) Checkin(context.Context) error { f.Checkins++; f.ClockSet = true; return nil }

func (f *Fake) AuthPassword(_ context.Context, password []byte, scope string, _ int) (string, error) {
	if !f.ClockSet {
		return "", &hem.HemError{Message: "HTTP 403", Status: 403}
	}
	if string(password) != f.Password {
		return "", &hem.HemError{Message: "HTTP 401", Status: 401}
	}
	f.Logins = append(f.Logins, scope)
	return "token:" + scope, nil
}

// AuthRemote is a login approved on the phone; as in the module, it needs the clock.
func (f *Fake) AuthRemote(_ context.Context, scope string, o hem.RemoteOpts) (string, error) {
	if !f.ClockSet {
		return "", &hem.HemError{Message: "HTTP 403", Status: 403}
	}
	f.LastRemote = o
	if f.Phone != nil {
		return "", f.Phone
	}
	f.Logins = append(f.Logins, "phone "+scope)
	return "token:" + scope, nil
}

// SearchKeysAll finds the paired phones and the keys by the start of their descr, without a login.
func (f *Fake) SearchKeysAll(_ context.Context, _ string, pattern []byte, _ hem.SearchOpts) ([]hem.KeyEntry, error) {
	if f.NoSearch {
		return nil, &hem.HemError{Message: "HTTP 401", Status: 401}
	}
	var found []hem.KeyEntry
	if string(pattern) == "EXTAID" {
		for _, label := range f.Phones {
			found = append(found, hem.KeyEntry{Label: label})
		}
	}
	for kid, descr := range f.Keys {
		if strings.HasPrefix(descr, string(pattern)) {
			found = append(found, hem.KeyEntry{KID: kid, Label: "Encedo Bridge " + kid, Descr: []byte(descr), Created: 1798483879})
		}
	}
	return found, nil
}

func (f *Fake) DeleteKey(_ context.Context, token, kid string) error {
	if _, ok := f.Keys[kid]; !ok || token != "token:keymgmt:del" {
		return fmt.Errorf("delete refused: %s %s", token, kid)
	}
	delete(f.Keys, kid)
	return nil
}

func (f *Fake) CreateKey(_ context.Context, token, _, keyType string, descr []byte, mode string) (string, error) {
	if token != "token:keymgmt:gen" || keyType != "MLKEM768" || mode != "HPKE" {
		return "", fmt.Errorf("create refused: %s %s %s", token, keyType, mode)
	}
	kid := fmt.Sprintf("%032x", len(f.Keys)+1)
	f.Keys[kid] = string(descr)
	return kid, nil
}

func (f *Fake) HpkeSeal(_ context.Context, token, kid string, msg []byte, o hem.HpkeOpts) (*hem.HpkeSealed, error) {
	if token != "token:keymgmt:use:"+kid {
		return nil, &hem.HemError{Message: "HTTP 403", Status: 403}
	}
	ct := []byte(fmt.Sprintf("ct-%d", len(f.sealed)))
	f.sealed[kid+"|"+string(o.Info)+"|"+string(o.AAD)+"|"+string(ct)] = append([]byte(nil), msg...)
	return &hem.HpkeSealed{Enc: []byte("enc"), Ct: ct}, nil
}

func (f *Fake) HpkeOpen(_ context.Context, token, kid string, _, ct []byte, o hem.HpkeOpts) ([]byte, error) {
	if token != "token:keymgmt:use:"+kid {
		return nil, &hem.HemError{Message: "HTTP 403", Status: 403}
	}
	msg, ok := f.sealed[kid+"|"+string(o.Info)+"|"+string(o.AAD)+"|"+string(ct)]
	if !ok {
		return nil, &hem.HemError{Message: "HTTP 406", Status: 406}
	}
	return append([]byte(nil), msg...), nil
}

// GetPubKey gives a stand-in public key for a key the module holds; NoPubKey makes it fail.
func (f *Fake) GetPubKey(_ context.Context, _, kid string) (hem.PubKeyInfo, error) {
	if _, ok := f.Keys[kid]; !ok || f.NoPubKey {
		return hem.PubKeyInfo{}, &hem.HemError{Message: "HTTP 406", Status: 406}
	}
	return hem.PubKeyInfo{PubKey: []byte("public key of " + kid), Type: "ATT,PKEY,PQC,HPKE,MLKEM768"}, nil
}

func (f *Fake) Attest(_ context.Context, _ string, o hem.AttestOpts) (string, error) {
	if scope := strings.Join(o.Scope, ","); len(o.Nonce) < 32 || len(o.Nonce) > 64 || (scope != "host,device" && scope != "host,device,key") {
		return "", fmt.Errorf("attest refused: %+v", o)
	}
	f.LastAttest = o
	bridgeName := ""
	if f.AllowBridge {
		bridgeName = `,"bridge":"` + strings.Replace(f.Hostname, ".ence.do", ".go.ence.do", 1) + `"`
	}
	e := base64.RawURLEncoding.EncodeToString
	return e([]byte(`{"alg":"ES256","kid":"`+f.Device+`"}`)) + "." +
		e([]byte(fmt.Sprintf(`{"aud":%q,"host":{"hostname":%q,"allow_bridge":%v%s}}`, o.Aud, f.Hostname, f.AllowBridge, bridgeName))) + ".sig", nil
}

func (f *Fake) GetAttestation(_ context.Context, _ string, _ []byte) (hem.DeviceAttestation, error) {
	return hem.DeviceAttestation{Crt: []byte("device certificate"), Genuine: "s.t.sig"}, nil
}

func (f *Fake) GetStatus(context.Context) (map[string]interface{}, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Status, f.StatusErr
}

// SetStatus changes what the module answers to a status request; safe while a bridge is watching it.
func (f *Fake) SetStatus(status map[string]interface{}, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Status, f.StatusErr = status, err
}

// Clone is a second module holding the same keys and sealed messages, for a test that then
// changes who it says it is.
func (f *Fake) Clone() *Fake {
	return &Fake{Password: f.Password, Device: f.Device, Hostname: f.Hostname, AllowBridge: f.AllowBridge, ClockSet: f.ClockSet,
		Status: f.Status, StatusErr: f.StatusErr, Keys: f.Keys, sealed: f.sealed}
}

// Gateway stands in for the gateway's lists of who can reach a name. Post is a ppa.Post.
type Gateway struct {
	Name        string
	Allow, Deny []string
	Asked       []string // the actions answered: get, set
	// Status and Reason, when set, refuse every request.
	Status int
	Reason string

	mu     sync.Mutex
	asking string // what the challenge was given for
}

// Post answers /bridge/acl/challenge with a challenge of the gateway's own, and /bridge/acl when it
// asks for just what the challenge was given for.
func (g *Gateway) Post(_ context.Context, url string, body []byte) (int, []byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.Status != 0 {
		return g.Status, []byte(fmt.Sprintf(`{"error":%q}`, g.Reason)), nil
	}
	var r struct {
		Action      string    `json:"action"`
		Allow       *[]string `json:"allow"`
		Deny        *[]string `json:"deny"`
		PublicKey   string    `json:"public_key"`
		Attestation string    `json:"attestation"`
	}
	bad := func(why string) (int, []byte, error) { return 400, []byte(`{"error":"` + why + `"}`), nil }
	if err := json.Unmarshal(body, &r); err != nil {
		return bad("not JSON")
	}
	set := r.Action == "set"
	if (!set && r.Action != "get") || r.PublicKey == "" || (r.Allow != nil) != set || (r.Deny != nil) != set {
		return bad("action and lists")
	}
	what := r.Action
	if set {
		what = fmt.Sprint(*r.Allow, *r.Deny)
	}
	if strings.HasSuffix(url, "/bridge/acl/challenge") {
		g.asking = what
		b := base64.StdEncoding.EncodeToString(make([]byte, 32))
		return 200, []byte(fmt.Sprintf(`{"challenge":%q,"expires":300,"bind":%q}`, b, b)), nil
	}
	if !strings.HasSuffix(url, "/bridge/acl") || r.Attestation == "" || g.asking != what {
		return bad("not what the challenge was given for")
	}
	g.asking = ""
	g.Asked = append(g.Asked, r.Action)
	if set {
		g.Allow, g.Deny = *r.Allow, *r.Deny
	}
	reply, _ := json.Marshal(map[string]any{"name": g.Name, "allow": append([]string{}, g.Allow...), "deny": append([]string{}, g.Deny...)})
	return 200, reply, nil
}
