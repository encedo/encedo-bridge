// Package ppa ties a bridge to one PPA: the bridge's WireGuard key is sealed to a key that never
// leaves the module, and only a login to that module opens it.
//
//	Setup     makes the key in the module, seals a new WireGuard key to it and fills the configuration
//	Register  registers the bridge at the gateway with the module's attestation
//	GetAccess, SetAccess  who can reach the PPA's name: kept and enforced by the gateway (access.go)
//	Unlock    logs in, checks that it is the same module and name, and opens the WireGuard key
//	Probe     watches the module while the bridge runs: gone or restarted ends the bridge
package ppa

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	hem "github.com/encedo/hem-sdk-go"

	"github.com/encedo/encedo-bridge/bridge"
)

// Module is what the bridge asks of a PPA. *hem.Client is one.
type Module interface {
	Checkin(ctx context.Context) error
	AuthPassword(ctx context.Context, password []byte, scope string, expSeconds int) (string, error)
	CreateKey(ctx context.Context, token, label, keyType string, descr []byte, mode string) (string, error)
	HpkeSeal(ctx context.Context, token, kid string, msg []byte, opts hem.HpkeOpts) (*hem.HpkeSealed, error)
	HpkeOpen(ctx context.Context, token, kid string, enc, ct []byte, opts hem.HpkeOpts) ([]byte, error)
	GetPubKey(ctx context.Context, token, kid string) (hem.PubKeyInfo, error)
	Attest(ctx context.Context, token string, opts hem.AttestOpts) (string, error)
	GetAttestation(ctx context.Context, token string, nonce []byte) (hem.DeviceAttestation, error)
	GetStatus(ctx context.Context) (map[string]interface{}, error)
	AuthRemote(ctx context.Context, scope string, opts hem.RemoteOpts) (string, error)
	SearchKeysAll(ctx context.Context, token string, pattern []byte, opts hem.SearchOpts) ([]hem.KeyEntry, error)
	DeleteKey(ctx context.Context, token, kid string) error
}

// Login gets a token of the module for one scope: with the password (Password), or approved on
// the phone (Phone).
type Login func(ctx context.Context, scope string) (string, error)

// Password logs in with the module's user password. The caller wipes it when it is done.
func Password(m Module, password []byte) Login {
	return func(ctx context.Context, scope string) (string, error) { return login(ctx, m, password, scope) }
}

var (
	// ErrRefused: the person said no on the phone.
	ErrRefused = errors.New("refused on the phone")
	// ErrNoAnswer: nobody answered on the phone in PhoneTimeout.
	ErrNoAnswer = errors.New("no answer from the phone")
)

// Phone logs in with an approval in the Encedo authenticator on a phone paired with the module.
// note is shown with the request. A token is kept for as long as the Login is and the person allowed,
// so that setting up, registering and starting the bridge do not ask for the same thing three times.
func Phone(m Module, note string) Login {
	return Keep(func(ctx context.Context, scope string) (string, error) { return phoneLogin(ctx, m, scope, note) },
		map[string]string{})
}

// Keep is a login that asks only for what tokens, by scope, does not have yet, and puts there what it
// gets. A token is used until it ends.
func Keep(login Login, tokens map[string]string) Login {
	return func(ctx context.Context, scope string) (string, error) {
		if t, ok := tokens[scope]; ok && !expiring(t) {
			return t, nil
		}
		t, err := login(ctx, scope)
		if err == nil {
			tokens[scope] = t
		}
		return t, err
	}
}

// expiring says whether a token ends within half a minute, by its own exp.
func expiring(jwt string) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return false
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(raw, &claims) != nil || claims.Exp <= 0 {
		return false
	}
	return time.Until(time.Unix(claims.Exp, 0)) < 30*time.Second
}

// PairedPhones names the phones paired with the module. It needs no login. A module that does not
// let its keys be searched without one (allow_keysearch off) gives an error.
func PairedPhones(ctx context.Context, m Module) ([]string, error) {
	keys, err := m.SearchKeysAll(ctx, "", []byte("EXTAID"), hem.SearchOpts{})
	if err != nil {
		return nil, err
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.Label
	}
	return names, nil
}

// BridgeKey is a key a bridge made in the module.
type BridgeKey struct {
	KID, Label string
	Created    time.Time
}

// BridgeKeys lists the keys bridges made in the module, on this computer or another. It needs no
// login, on the same terms as PairedPhones.
func BridgeKeys(ctx context.Context, m Module) ([]BridgeKey, error) {
	found, err := m.SearchKeysAll(ctx, "", bridge.KeyDescr(""), hem.SearchOpts{})
	if err != nil {
		return nil, err
	}
	keys := make([]BridgeKey, len(found))
	for i, k := range found {
		keys[i] = BridgeKey{KID: k.KID, Label: k.Label, Created: time.Unix(k.Created, 0)}
	}
	return keys, nil
}

// DeleteBridgeKey deletes a bridge's key from the module: the configuration sealed to it never
// opens again.
func DeleteBridgeKey(ctx context.Context, m Module, login Login, kid string) error {
	token, err := login(ctx, "keymgmt:del")
	if err != nil {
		return fmt.Errorf("login to the module: %w", err)
	}
	return m.DeleteKey(ctx, token, kid)
}

// PhoneTimeout is how long a login waits for the answer on the phone.
const PhoneTimeout = 90 * time.Second

const (
	// KeyType is the key made in the module: ML-KEM-768 with mode HPKE, so that what is on the
	// disk stays closed to a quantum computer too. Only hpke/open of that module opens it.
	KeyType = "MLKEM768"
	keyMode = "HPKE"
	// Audience of the attestation the bridge reads for itself (it is not a verifier: the token
	// tells it which module this is, the gateway is the one that checks tokens).
	audience = "encedo-bridge"
	tokenTTL = 300 // seconds: from the setup to the first Connect
)

// Dial is the client for the module at url (https://<name>.ence.do).
func Dial(url string, insecureTLS bool) *hem.Client {
	return hem.NewClient(strings.TrimRight(url, "/"), hem.Config{
		Timeout:            10 * time.Second,
		InsecureSkipVerify: insecureTLS,
		DisableTokenCache:  true, // nothing of a login is kept
		DisableKeyCache:    true,
	})
}

// login gets a token for one scope. A module that has just been powered up refuses a login until
// its clock is set, which a check-in does: it is tried once.
func login(ctx context.Context, m Module, password []byte, scope string) (string, error) {
	token, err := m.AuthPassword(ctx, password, scope, tokenTTL)
	var he *hem.HemError
	if errors.As(err, &he) && he.Status == 403 {
		if cerr := m.Checkin(ctx); cerr != nil {
			return "", fmt.Errorf("the module's clock is not set and the check-in failed: %w", cerr)
		}
		token, err = m.AuthPassword(ctx, password, scope, tokenTTL)
	}
	return token, err
}

// Identity is what a module says about itself in an attestation.
type Identity struct {
	Device      string // SKID of the device key, hex
	Hostname    string
	AllowBridge bool
	Bridge      string // the name through the bridge
}

// identify asks the module who it is. The token is not verified here: a module that lies about
// itself gains nothing, because the sealed key opens only in the module that holds its key.
func identify(ctx context.Context, m Module, token string, nonce []byte) (Identity, string, error) {
	jwt, err := m.Attest(ctx, token, hem.AttestOpts{Nonce: nonce, Aud: audience, Scope: []string{"host", "device"}})
	if err != nil {
		return Identity{}, "", fmt.Errorf("the module gave no attestation (firmware 1.4.0 or later is needed): %w", err)
	}
	claims, ok := hem.ParseAttestation(jwt)
	if !ok || claims.Host == nil {
		return Identity{}, "", errors.New("the module's attestation does not name it (firmware 1.4.0 or later is needed)")
	}
	var header struct {
		KID string `json:"kid"`
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.SplitN(jwt, ".", 2)[0])
	if err != nil || json.Unmarshal(raw, &header) != nil || header.KID == "" {
		return Identity{}, "", errors.New("the module's attestation does not say which device signed it")
	}
	h := claims.Host
	return Identity{Device: strings.ToLower(header.KID), Hostname: h.Hostname, AllowBridge: h.AllowBridge, Bridge: h.Bridge}, jwt, nil
}

// LookupIP finds the IPv4 addresses of a name. A variable for the tests.
var LookupIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
}

// lookup is the IP address of the module at address (https://<name>.ence.do): where the bridge
// passes the traffic on.
func lookup(ctx context.Context, address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return "", errors.New("the module's address is not https://<name>.ence.do")
	}
	ips, err := LookupIP(ctx, u.Hostname())
	if err != nil {
		return "", fmt.Errorf("looking up the module's address: %w", err)
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("looking up the module's address: %s has none", u.Hostname())
	}
	return ips[0].Unmap().String(), nil
}

// Setup binds the configuration to the module: a new WireGuard key, sealed to a new key in the
// module. The configuration then holds no private key.
//
// ID, Name, PublicKey, Module and Target (the module's IP address, from its name) are replaced; the
// gateway's settings and the tunnel address stay as they are. Nothing is saved here.
func Setup(ctx context.Context, m Module, login Login, url string, insecureTLS bool, c *bridge.Config) error {
	target, err := lookup(ctx, url) // first: nothing is made in a module that cannot be found
	if err != nil {
		return err
	}
	idRaw := make([]byte, 8)
	if _, err := rand.Read(idRaw); err != nil {
		return err
	}
	id := hex.EncodeToString(idRaw)
	private, public, err := bridge.GenerateKey()
	if err != nil {
		return err
	}
	privRaw, _ := base64.StdEncoding.DecodeString(private)
	pubRaw, _ := base64.StdEncoding.DecodeString(public)

	token, err := login(ctx, "keymgmt:gen")
	if err != nil {
		return fmt.Errorf("login to the module: %w", err)
	}
	kid, err := m.CreateKey(ctx, token, "Encedo Bridge "+id, KeyType, bridge.KeyDescr(id), keyMode)
	if err != nil {
		return fmt.Errorf("making the bridge's key in the module: %w", err)
	}
	token, err = login(ctx, "keymgmt:use:"+kid)
	if err != nil {
		return fmt.Errorf("login to the module: %w", err)
	}
	// The nonce is the hash of the WireGuard public key: the same request the gateway will ask for.
	nonce := sha256.Sum256(pubRaw)
	who, _, err := identify(ctx, m, token, nonce[:])
	if err != nil {
		return err
	}
	if !who.AllowBridge || who.Bridge == "" {
		return fmt.Errorf("bridge mode is off in this module (%s): turn it on in the Manager first", who.Hostname)
	}

	next := *c
	next.ID, next.Name, next.PublicKey, next.PrivateKey = "", who.Bridge, public, ""
	next.Target = target
	next.Access = nil // of the name before
	next.Module = &bridge.Module{URL: strings.TrimRight(url, "/"), Device: who.Device, KID: kid, InsecureTLS: insecureTLS}
	sealed, err := m.HpkeSeal(ctx, token, kid, privRaw, hem.HpkeOpts{Info: []byte(bridge.KeyInfo), AAD: next.Binding()})
	wipe(privRaw)
	if err != nil {
		return fmt.Errorf("sealing the bridge's key: %w", err)
	}
	next.Module.Enc = base64.StdEncoding.EncodeToString(sealed.Enc)
	next.Module.Ct = base64.StdEncoding.EncodeToString(sealed.Ct)
	*c = next
	return nil
}

// Unlock logs in to the module, checks that it is the module and the name the configuration was
// made for, and returns the WireGuard private key (base64). The key is not put in the
// configuration: the caller gives it to the bridge and keeps it nowhere else.
func Unlock(ctx context.Context, m Module, login Login, c *bridge.Config) (string, error) {
	mod := c.Module
	if mod == nil {
		return "", errors.New("this configuration is not bound to a PPA")
	}
	enc, err1 := base64.StdEncoding.DecodeString(mod.Enc)
	ct, err2 := base64.StdEncoding.DecodeString(mod.Ct)
	if err1 != nil || err2 != nil {
		return "", errors.New("the sealed key in the configuration is damaged")
	}
	token, err := login(ctx, "keymgmt:use:"+mod.KID)
	if err != nil {
		return "", fmt.Errorf("login to the module: %w", err)
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	who, _, err := identify(ctx, m, token, nonce)
	if err != nil {
		return "", err
	}
	if who.Device != strings.ToLower(mod.Device) {
		return "", errors.New("this is not the PPA the bridge was set up with")
	}
	if !who.AllowBridge {
		return "", errors.New("bridge mode has been turned off in the module")
	}
	if who.Bridge != c.Name {
		return "", fmt.Errorf("the module's name changed (%s, the bridge was set up for %s): set the bridge up again", who.Bridge, c.Name)
	}
	raw, err := m.HpkeOpen(ctx, token, mod.KID, enc, ct, hem.HpkeOpts{Info: []byte(bridge.KeyInfo), AAD: c.Binding()})
	if err != nil {
		return "", fmt.Errorf("the module did not open the bridge's key: %w", err)
	}
	private := base64.StdEncoding.EncodeToString(raw)
	wipe(raw)
	if public, err := bridge.PublicKey(private); err != nil || public != c.PublicKey {
		return "", errors.New("the opened key is not the one the gateway knows this bridge by")
	}
	return private, nil
}

// phoneLogin gets a token for one scope, approved on the phone. The check-in comes first: a module
// that has just been powered up takes no request until its clock is set, and the phone is reached
// through the same service anyway.
func phoneLogin(ctx context.Context, m Module, scope, note string) (string, error) {
	if err := m.Checkin(ctx); err != nil {
		return "", fmt.Errorf("the check-in failed: %w", err)
	}
	token, err := m.AuthRemote(ctx, scope, hem.RemoteOpts{PollTimeout: PhoneTimeout, Note: note})
	var he *hem.HemError
	if errors.As(err, &he) {
		switch he.Code {
		case "denied":
			return "", ErrRefused
		case "timeout":
			return "", ErrNoAnswer
		}
	}
	return token, err
}

// ErrRestarted: the module was powered up again since the bridge was unlocked.
var ErrRestarted = errors.New("the PPA restarted")

// ErrGone: the module stopped answering.
var ErrGone = errors.New("the PPA does not answer")

// Probe returns the check a running bridge makes every few seconds (bridge.Options.Probe): the
// module's status. A restart - the clock lost, or an uptime that went back - ends the bridge at
// once; silence ends it at the second miss in a row, so that one slow answer does not.
func Probe(m Module) func(ctx context.Context) error {
	var last float64 = -1
	misses := 0
	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		status, err := m.GetStatus(ctx)
		if err != nil {
			if misses++; misses >= 2 {
				return ErrGone
			}
			return nil
		}
		misses = 0
		uptime, ok := number(status["uptime"])
		if !ok {
			return nil
		}
		// No "ts": the module has no clock, which it has only until the first check-in after a power-up.
		if _, clock := status["ts"]; uptime < last || (last >= 0 && !clock) {
			return ErrRestarted
		}
		last = uptime
		return nil
	}
}

// number reads a JSON number: the SDK decodes with UseNumber, so it is a json.Number there and a
// float64 from a plain decoder.
func number(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	}
	return 0, false
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// sealKeyType picks the key type out of what the module says of a key: a list such as
// "ATT,PKEY,PQC,HPKE,MLKEM768". The key the bridge makes is KeyType.
func sealKeyType(listed string) string {
	for _, t := range strings.Split(listed, ",") {
		switch t = strings.ToUpper(strings.TrimSpace(t)); t {
		case "SECP256R1", "SECP384R1", "SECP521R1", "CURVE25519", "CURVE448", "MLKEM512", "MLKEM768", "MLKEM1024":
			return t
		}
	}
	return KeyType
}

var challengeID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Registration is what the gateway answers to a bridge that registered.
type Registration struct {
	Name             string `json:"name"`
	Address          string `json:"address"` // this bridge's address in the tunnel
	State            string `json:"state"`   // "pending" until the gateway has seen the module through the tunnel, then "active"
	GatewayPublicKey string `json:"gateway_public_key"`
	GatewayEndpoint  string `json:"gateway_endpoint"`
	GatewayAddress   string `json:"gateway_address"`
	// Proof: the registration answered a challenge of the attestation service, with the module's
	// proof that it holds the key sealing the bridge's key; false: the gateway's own challenge.
	Proof bool `json:"-"`
}

// Post sends a request to the gateway. HTTPPost is the real one.
type Post func(ctx context.Context, url string, body []byte) (status int, reply []byte, err error)

// HTTPPost posts JSON over HTTPS with the system's trust: the gateway's own certificate says who it is.
func HTTPPost(ctx context.Context, url string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode, reply, err
}

// gatewayError is a refusal of the gateway: its HTTP status and its reason.
type gatewayError struct {
	status int
	reason string
}

func (e *gatewayError) Error() string {
	if e.reason == "" {
		return fmt.Sprintf("HTTP %d", e.status)
	}
	return e.reason
}

// ask sends one request to the gateway and reads its answer into out.
func ask(ctx context.Context, post Post, url string, request map[string]any, out any) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	status, reply, err := post(ctx, url, body)
	if err != nil {
		return fmt.Errorf("the gateway did not answer: %w", err)
	}
	if status != http.StatusOK || json.Unmarshal(reply, out) != nil {
		var said struct {
			Error string `json:"error"`
		}
		json.Unmarshal(reply, &said)
		return &gatewayError{status, said.Error}
	}
	return nil
}

// prove makes a request the gateway takes from the owner of the module only: say, with the module's
// attestation that answers the challenge at path. proven: the challenge was the attestation
// service's, and the module proved that it holds the key sealing the bridge's key.
//
// bound is what the attestation binds when the gateway makes the challenge itself; nil: what the
// gateway says, which then stands for all of say.
func prove(ctx context.Context, m Module, login Login, c *bridge.Config, post Post, path string, say map[string]any, bound []byte) (request map[string]any, proven bool, err error) {
	mod := c.Module
	if mod == nil {
		return nil, false, errors.New("this configuration is not bound to a PPA: set the bridge up first")
	}
	api, err := url.Parse(c.GatewayAPI)
	if err != nil || api.Scheme != "https" || api.Hostname() == "" {
		return nil, false, errors.New("gateway_api: not an https address")
	}
	token, err := login(ctx, "keymgmt:use:"+mod.KID)
	if err != nil {
		return nil, false, fmt.Errorf("login to the module: %w", err)
	}
	// A challenge first: the attestation then answers this one request, so it cannot have been made
	// beforehand or be used again. Told which key seals the bridge's key, the gateway takes the
	// challenge from the attestation service, which then also checks that the module holds that key;
	// otherwise, or when the service gives none, the gateway makes the challenge itself.
	want := map[string]any{"public_key": c.PublicKey}
	request = map[string]any{"public_key": c.PublicKey}
	for k, v := range say {
		want[k], request[k] = v, v
	}
	if key, err := m.GetPubKey(ctx, token, mod.KID); err == nil && len(key.PubKey) > 0 {
		want["kid"], want["key_type"], want["pubkey"] = mod.KID, sealKeyType(key.Type), base64.StdEncoding.EncodeToString(key.PubKey)
	}
	var given struct {
		Challenge string `json:"challenge"`
		Bind      string `json:"bind"`
		Request   *struct {
			Nonce   string `json:"nonce"`
			Aud     string `json:"aud"`
			KID     string `json:"kid"`
			PopArgs struct {
				Enc string `json:"enc"`
			} `json:"pop_args"`
		} `json:"request"`
	}
	if err := ask(ctx, post, gatewayURL(c, path), want, &given); err != nil {
		var refused *gatewayError
		if errors.As(err, &refused) {
			err = fmt.Errorf("the gateway gave no challenge: %w", err)
		}
		return nil, false, err
	}
	opts := hem.AttestOpts{Aud: api.Hostname(), Scope: []string{"host", "device", "key"}, KID: mod.KID}
	if r := given.Request; r != nil {
		// The service's challenge: its nonce binds the request, and the module proves it holds
		// the sealing key. Nothing but the request for this key and this gateway is passed on.
		nonce, nerr := base64.StdEncoding.DecodeString(r.Nonce)
		enc, eerr := base64.StdEncoding.DecodeString(r.PopArgs.Enc)
		if nerr != nil || eerr != nil || len(nonce) < 32 || len(nonce) > 64 || len(enc) == 0 || r.Aud != opts.Aud || !strings.EqualFold(r.KID, mod.KID) || !challengeID.MatchString(given.Challenge) {
			return nil, false, errors.New("the gateway gave no challenge: not a request for this bridge")
		}
		opts.Nonce, opts.Pop = nonce, &hem.AttestPop{Enc: enc}
		request["challenge"] = given.Challenge
		proven = true
	} else {
		challenge, cerr := base64.StdEncoding.DecodeString(given.Challenge)
		if bound == nil {
			bound, _ = base64.StdEncoding.DecodeString(given.Bind)
		}
		if cerr != nil || len(challenge) != 32 || len(bound) != 32 {
			return nil, false, errors.New("the gateway gave no challenge: not a challenge")
		}
		opts.Nonce = append(challenge, bound...)
	}
	jwt, err := m.Attest(ctx, token, opts)
	if err != nil {
		return nil, false, fmt.Errorf("the module gave no attestation: %w", err)
	}
	request["attestation"] = jwt
	// The device certificate lets the verifier check a module it has no record of yet.
	if dev, err := m.GetAttestation(ctx, token, nil); err == nil && len(dev.Crt) > 0 {
		request["crt"] = base64.StdEncoding.EncodeToString(dev.Crt)
	}
	return request, proven, nil
}

func gatewayURL(c *bridge.Config, path string) string {
	return strings.TrimRight(c.GatewayAPI, "/") + path
}

// Register registers the bridge at the gateway with the module's attestation, and puts the tunnel
// address and the gateway's own settings the gateway answers with in the configuration.
//
// The attestation is signed by the module's device key and says: this is a genuine module, this is
// its name and bridge mode is on, this is the certificate it serves, and - through the nonce, which
// answers a challenge bound to the key - this is the WireGuard key its owner, logged in, asked to
// register just now. The gateway needs nothing else, and
// nobody without a login to the module can register a bridge for its name.
//
// The name starts to work once the bridge is connected and the gateway has seen the module through
// the tunnel (within about a minute).
func Register(ctx context.Context, m Module, login Login, c *bridge.Config, post Post) (Registration, error) {
	var reg Registration
	pubRaw, err := base64.StdEncoding.DecodeString(c.PublicKey)
	if err != nil || len(pubRaw) != 32 {
		return reg, errors.New("public_key: not a WireGuard key")
	}
	key := sha256.Sum256(pubRaw)
	request, proven, err := prove(ctx, m, login, c, post, "/bridge/challenge", nil, key[:])
	if err != nil {
		return reg, err
	}
	if err := ask(ctx, post, gatewayURL(c, "/bridge/register"), request, &reg); err != nil {
		var refused *gatewayError
		if errors.As(err, &refused) {
			err = fmt.Errorf("the gateway refused the registration: %w", err)
		}
		return reg, err
	}
	reg.Proof = proven
	if reg.Name != c.Name || reg.Address == "" || reg.GatewayPublicKey == "" || reg.GatewayEndpoint == "" || reg.GatewayAddress == "" {
		return reg, errors.New("the gateway's answer is not for this bridge")
	}
	c.Address, c.GatewayPublicKey, c.GatewayEndpoint, c.GatewayAddress = reg.Address, reg.GatewayPublicKey, reg.GatewayEndpoint, reg.GatewayAddress
	return reg, nil
}
