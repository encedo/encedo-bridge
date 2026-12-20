// Package ppa ties a bridge to one PPA: the bridge's WireGuard key is sealed to a key that never
// leaves the module, and only a login to that module opens it.
//
//	Setup   makes the key in the module, seals a new WireGuard key to it and fills the configuration
//	Unlock  logs in, checks that it is the same module and name, and opens the WireGuard key
//	Probe   watches the module while the bridge runs: gone or restarted ends the bridge
package ppa

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	Attest(ctx context.Context, token string, opts hem.AttestOpts) (string, error)
	GetStatus(ctx context.Context) (map[string]interface{}, error)
}

const (
	// KeyType is the key made in the module: ML-KEM-768 with mode HPKE, so that what is on the
	// disk stays closed to a quantum computer too. Only hpke/open of that module opens it.
	KeyType = "MLKEM768"
	keyMode = "HPKE"
	// Audience of the attestation the bridge reads for itself (it is not a verifier: the token
	// tells it which module this is, the gateway is the one that checks tokens).
	audience = "encedo-bridge"
	tokenTTL = 60 // seconds: each token is used at once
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

// Setup binds the configuration to the module: a new WireGuard key, sealed to a new key in the
// module. The configuration then holds no private key. password is the module's user password.
//
// The gateway's settings, the tunnel address and the target stay as they are; ID, Name, PublicKey
// and Module are replaced. Nothing is saved here.
func Setup(ctx context.Context, m Module, url string, insecureTLS bool, password []byte, c *bridge.Config) error {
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

	token, err := login(ctx, m, password, "keymgmt:gen")
	if err != nil {
		return fmt.Errorf("login to the module: %w", err)
	}
	kid, err := m.CreateKey(ctx, token, "Encedo Bridge "+id, KeyType, bridge.KeyDescr(id), keyMode)
	if err != nil {
		return fmt.Errorf("making the bridge's key in the module: %w", err)
	}
	token, err = login(ctx, m, password, "keymgmt:use:"+kid)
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
	next.ID, next.Name, next.PublicKey, next.PrivateKey = id, who.Bridge, public, ""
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
func Unlock(ctx context.Context, m Module, password []byte, c *bridge.Config) (string, error) {
	mod := c.Module
	if mod == nil {
		return "", errors.New("this configuration is not bound to a PPA")
	}
	enc, err1 := base64.StdEncoding.DecodeString(mod.Enc)
	ct, err2 := base64.StdEncoding.DecodeString(mod.Ct)
	if err1 != nil || err2 != nil {
		return "", errors.New("the sealed key in the configuration is damaged")
	}
	token, err := login(ctx, m, password, "keymgmt:use:"+mod.KID)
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
		uptime, ok := status["uptime"].(float64)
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

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
