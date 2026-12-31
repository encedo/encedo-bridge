// Package bridge keeps a WireGuard tunnel to the Encedo bridge gateway and passes the TCP connections
// that arrive through it on to a PPA on its USB network address.
//
// WireGuard runs in user space with its own network stack: no driver, no network interface, no
// administrator rights. TLS ends in the PPA: the gateway and this program see ciphertext only.
package bridge

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// How often the PPA is checked. A variable so that the test does not wait.
var probeEvery = 5 * time.Second

const (
	probeTimeout = 3 * time.Second
	dialTimeout  = 5 * time.Second
	mtu          = 1420
)

// DefaultGatewayAPI is where a bridge registers itself, and the only address built in: the gateway
// answers a registration with its key, its endpoint and the tunnel addresses, and the PPA's own
// address comes from its name.
const DefaultGatewayAPI = "https://wg2.ence.do:8080"

const defaultKeepalive = 25

// HTTPS alone: plain HTTP is readable on its way to the gateway, so it is passed on only when asked for.
var defaultPorts = []int{443}

// Config is the bridge configuration file (JSON).
type Config struct {
	ID   string `json:"id,omitempty"`   // only in a file made before 0.9.0, see Binding
	Name string `json:"name,omitempty"` // the name the PPA answers at through the bridge
	// This bridge's WireGuard key, base64. With Module set it is never written to the file: the file
	// holds it sealed to a key in the PPA, and it is here only while the bridge runs.
	PrivateKey       string  `json:"private_key,omitempty"`
	PublicKey        string  `json:"public_key,omitempty"`         // the public half; what the gateway knows this bridge by
	Module           *Module `json:"module,omitempty"`             // the PPA this configuration belongs to
	Address          string  `json:"address,omitempty"`            // this bridge's address in the tunnel, given by the gateway
	GatewayPublicKey string  `json:"gateway_public_key,omitempty"` // base64
	GatewayEndpoint  string  `json:"gateway_endpoint,omitempty"`   // host:port (UDP)
	GatewayAddress   string  `json:"gateway_address,omitempty"`    // the gateway's address in the tunnel: the only peer allowed in
	GatewayAPI       string  `json:"gateway_api,omitempty"`        // where a bridge registers itself, https://host:port
	Keepalive        int     `json:"keepalive"`                    // seconds; keeps the NAT mapping open
	Target           string  `json:"target,omitempty"`             // the PPA's IP address on its USB network, looked up at the setup
	Ports            []int   `json:"ports"`                        // TCP ports passed on, same number on both sides
	Access           *Access `json:"access,omitempty"`             // a copy of what the gateway keeps
}

// Access is who can reach the bridge's name, as the gateway last said. The gateway keeps the lists and
// enforces them; the copy is there to be looked at without a login and a request.
type Access struct {
	Allow []string  `json:"allow"` // IPv4 addresses and subnets; empty: everyone
	Deny  []string  `json:"deny"`
	AsOf  time.Time `json:"as_of"`
}

// Module binds a configuration to one PPA: the WireGuard key is sealed (HPKE) to a key that never
// leaves that module, with the bridge's name and the module's identity bound in.
type Module struct {
	URL         string `json:"url"`                    // where the module answers on this computer, https://<name>.ence.do
	Device      string `json:"device"`                 // identity of the module: the SKID of its device key, hex
	KID         string `json:"kid"`                    // the key in the module that opens Enc / Ct
	Enc         string `json:"enc"`                    // HPKE encapsulated key, base64
	Ct          string `json:"ct"`                     // the sealed WireGuard key, base64
	InsecureTLS bool   `json:"insecure_tls,omitempty"` // do not verify the module's certificate; for a test module only
}

// Sealed says whether the WireGuard key is kept sealed to a PPA rather than in the file.
func (c *Config) Sealed() bool { return c.Module != nil }

// Binding is what the sealed key is bound to (the HPKE additional data): change the bridge's name or
// the module in the file and the key no longer opens. A file made before 0.9.0 has an identifier, which
// is bound in too.
func (c *Config) Binding() []byte {
	device := ""
	if c.Module != nil {
		device = c.Module.Device
	}
	if c.ID != "" {
		return []byte("encedo-bridge:v1\n" + c.ID + "\n" + c.Name + "\n" + device)
	}
	return []byte("encedo-bridge:v2\n" + c.Name + "\n" + device)
}

// KeyInfo is the HPKE info of the sealed key: what the message is for.
const KeyInfo = "encedo-bridge wireguard key v1"

// KeyDescr is the descr of a bridge's key in the PPA, with a random id that tells one from another.
// Its beginning is how the keys of bridges are found.
func KeyDescr(id string) []byte { return []byte("ENCBRIDGE:" + id) }

// NewConfig is the configuration before the setup: where to register, and how to pass traffic on.
// The setup and the registration fill in the rest.
func NewConfig() *Config {
	return &Config{GatewayAPI: DefaultGatewayAPI, Keepalive: defaultKeepalive, Ports: slices.Clone(defaultPorts)}
}

const portHTTP = 80

// ForwardsHTTP says whether plain HTTP is passed on too.
func (c *Config) ForwardsHTTP() bool { return slices.Contains(c.Ports, portHTTP) }

// ForwardHTTP turns plain HTTP on or off; the other ports stay.
func (c *Config) ForwardHTTP(on bool) {
	ports := slices.DeleteFunc(slices.Clone(c.Ports), func(p int) bool { return p == portHTTP })
	if on {
		ports = append([]int{portHTTP}, ports...)
	}
	if len(ports) == 0 {
		ports = slices.Clone(defaultPorts)
	}
	c.Ports = ports
}

const configName = "bridge.json"

// ConfigDir is where the person's configuration is: ~/.config/encedo-bridge ($XDG_CONFIG_HOME) on
// macOS and Linux, the application data on Windows.
func ConfigDir() (string, error) {
	if runtime.GOOS == "windows" {
		return oldConfigDir()
	}
	if base := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(base) {
		return filepath.Join(base, "encedo-bridge"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "encedo-bridge"), nil
}

// oldConfigDir is where the window kept the configuration before ConfigDir.
func oldConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "com.encedo.bridge"), nil
}

// ConfigPath is the configuration file used when none is named. One of an earlier version is moved
// there, when it holds a bridge and there is none in the new place.
func ConfigPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, configName)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	oldDir, err := oldConfigDir()
	if err != nil || oldDir == dir {
		return path, nil
	}
	old := filepath.Join(oldDir, configName)
	if c, err := ReadConfig(old); err != nil || (!c.Sealed() && c.Address == "") {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(old, path); err != nil {
		return "", fmt.Errorf("moving %s: %w", old, err)
	}
	return path, nil
}

// LoadConfig reads and checks a configuration file. gateway_api, ports and keepalive may be left out.
func LoadConfig(path string) (*Config, error) {
	c, err := ReadConfig(path)
	if err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// ReadConfig reads a configuration file without checking that it is complete.
func ReadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := NewConfig()
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Save writes the configuration for its owner only: it holds the private key.
func (c *Config) Save(path string) error {
	out := *c
	if out.Sealed() {
		out.PrivateKey = "" // sealed to the PPA: never on the disk in the clear
	}
	// What is as usual is left out: the file says what is this bridge's own.
	file := struct {
		*Config
		GatewayAPI string `json:"gateway_api,omitempty"`
		Keepalive  *int   `json:"keepalive,omitempty"`
		Ports      []int  `json:"ports,omitempty"`
	}{Config: &out}
	if out.GatewayAPI != DefaultGatewayAPI {
		file.GatewayAPI = out.GatewayAPI
	}
	if out.Keepalive != defaultKeepalive {
		file.Keepalive = &out.Keepalive
	}
	if !slices.Equal(out.Ports, defaultPorts) {
		file.Ports = out.Ports
	}
	raw, err := json.MarshalIndent(&file, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".bridge-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Validate says what is wrong with the configuration, naming the field. A sealed configuration
// passes without its private key: the PPA gives it at Connect.
func (c *Config) Validate() error {
	if m := c.Module; m != nil {
		if _, err := keyHex(c.PublicKey); err != nil {
			return fmt.Errorf("public_key: %w", err)
		}
		if m.URL == "" || m.Device == "" || m.KID == "" || m.Enc == "" || m.Ct == "" {
			return errors.New("module: incomplete")
		}
		if c.PrivateKey != "" {
			if pub, err := PublicKey(c.PrivateKey); err != nil || pub != c.PublicKey {
				return errors.New("private_key: not the key this configuration was made for")
			}
		}
	} else if _, err := keyHex(c.PrivateKey); err != nil {
		return fmt.Errorf("private_key: %w", err)
	}
	if _, err := keyHex(c.GatewayPublicKey); err != nil {
		return fmt.Errorf("gateway_public_key: %w", err)
	}
	if _, err := netip.ParseAddr(c.Address); err != nil {
		return fmt.Errorf("address: %w", err)
	}
	if _, err := netip.ParseAddr(c.GatewayAddress); err != nil {
		return fmt.Errorf("gateway_address: %w", err)
	}
	if _, err := netip.ParseAddr(c.Target); err != nil {
		return fmt.Errorf("target: %w", err)
	}
	if _, _, err := net.SplitHostPort(c.GatewayEndpoint); err != nil {
		return fmt.Errorf("gateway_endpoint: %w", err)
	}
	if len(c.Ports) == 0 {
		return errors.New("ports: none given")
	}
	for _, p := range c.Ports {
		if p < 1 || p > 65535 {
			return fmt.Errorf("ports: %d is not a TCP port", p)
		}
	}
	if c.Keepalive < 0 || c.Keepalive > 65535 {
		return errors.New("keepalive: out of range")
	}
	return nil
}

// keyHex turns a base64 WireGuard key into the hex form the library's configuration takes.
func keyHex(b64 string) (string, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(k) != 32 {
		return "", errors.New("not a 32-byte base64 key")
	}
	return hex.EncodeToString(k), nil
}

// GenerateKey makes a new WireGuard key pair, base64.
func GenerateKey() (private, public string, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(k.Bytes()), base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

// PublicKey is the public half of a private key, base64: what the gateway has to be given.
func PublicKey(private string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(private))
	if err != nil || len(raw) != 32 {
		return "", errors.New("not a 32-byte base64 key")
	}
	k, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

// State is what the bridge is doing.
type State int

const (
	Stopped   State = iota // not running
	Waiting                // running, the PPA does not answer: the tunnel is down
	Connected              // the PPA answers and the tunnel is up
)

func (s State) String() string {
	switch s {
	case Waiting:
		return "waiting for the PPA"
	case Connected:
		return "connected"
	}
	return "stopped"
}

// Stats counts the connections passed on to the PPA.
type Stats struct {
	Active atomic.Int64 // open now
	Total  atomic.Int64 // since the bridge started
}

// Options are the ways a caller follows a running bridge. All are optional.
type Options struct {
	OnState func(State) // called on every change, from the bridge's goroutine
	// Probe replaces the plain check that the PPA takes a connection. An error ends the bridge:
	// it is for a bridge whose key came from the PPA and must not outlive it.
	Probe func(ctx context.Context) error
	Logf  func(format string, args ...any) // one line per event
	Stats *Stats
}

func (o *Options) state(s State) {
	if o.OnState != nil {
		o.OnState(s)
	}
}

func (o *Options) logf(format string, args ...any) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

// probePort is the port whose answer says that the PPA is there: HTTPS when it is passed on.
func (c *Config) probePort() int {
	for _, p := range c.Ports {
		if p == 443 {
			return p
		}
	}
	return c.Ports[0]
}

func targetAlive(c *Config) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(c.Target, strconv.Itoa(c.probePort())), probeTimeout)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// peerConf is the tunnel configuration. The gateway's name is looked up each time the tunnel comes up.
func peerConf(c *Config) (string, error) {
	priv, _ := keyHex(c.PrivateKey)
	pub, _ := keyHex(c.GatewayPublicKey)
	ep, err := net.ResolveUDPAddr("udp", c.GatewayEndpoint)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("private_key=%s\npublic_key=%s\nendpoint=%s\nreplace_allowed_ips=true\nallowed_ip=%s/32\npersistent_keepalive_interval=%d\n",
		priv, pub, ep.String(), c.GatewayAddress, c.Keepalive), nil
}

// forward passes one connection from the tunnel on to the PPA, both directions, until either side ends.
func forward(in net.Conn, c *Config, port int, o *Options) {
	defer in.Close()
	out, err := net.DialTimeout("tcp", net.JoinHostPort(c.Target, strconv.Itoa(port)), dialTimeout)
	if err != nil {
		o.logf("port %d: the PPA did not take the connection: %v", port, err)
		return
	}
	defer out.Close()
	if o.Stats != nil {
		o.Stats.Total.Add(1)
		o.Stats.Active.Add(1)
		defer o.Stats.Active.Add(-1)
	}
	var wg sync.WaitGroup
	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		io.Copy(dst, src)
		// One direction is done: tell the other side, keep the opposite direction open.
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		} else {
			dst.Close()
		}
	}
	wg.Add(2)
	go pipe(out, in)
	go pipe(in, out)
	wg.Wait()
}

// Run runs the bridge until ctx ends, or until Options.Probe fails. The configuration must have
// passed Validate and hold the private key.
func Run(ctx context.Context, c *Config, o Options) error {
	if _, err := keyHex(c.PrivateKey); err != nil {
		return errors.New("the bridge has no key: it is sealed, and the PPA has not opened it")
	}
	tun, tnet, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr(c.Address)}, nil, mtu)
	if err != nil {
		return err
	}
	// The portable UDP layer on every system. The default one on Windows (registered I/O) did not
	// bring the tunnel back after it had been taken down: the test failed there and only there.
	dev := device.NewDevice(tun, conn.NewStdNetBind(), device.NewLogger(device.LogLevelError, "wireguard: "))
	defer dev.Close()
	defer o.state(Stopped)

	for _, port := range c.Ports {
		ln, err := tnet.ListenTCP(&net.TCPAddr{Port: port})
		if err != nil {
			return fmt.Errorf("port %d: %w", port, err)
		}
		defer ln.Close()
		go func(port int) {
			for {
				in, err := ln.Accept()
				if err != nil {
					return
				}
				go forward(in, c, port, &o)
			}
		}(port)
	}

	o.logf("bridge %s -> PPA %s, ports %v, gateway %s", c.Address, c.Target, c.Ports, c.GatewayEndpoint)

	// The tunnel is up only while the PPA answers: without it the gateway closes connections at once.
	up := false
	waiting := false
	tick := time.NewTicker(probeEvery)
	defer tick.Stop()
	for {
		alive := false
		if o.Probe != nil {
			if err := o.Probe(ctx); err != nil {
				if ctx.Err() == nil {
					if up {
						dev.Down()
					}
					o.logf("stopped: %v", err)
					return err
				}
			} else {
				alive = true
			}
		} else {
			alive = targetAlive(c)
		}
		switch {
		case alive && !up:
			conf, err := peerConf(c)
			if err == nil {
				err = dev.IpcSet(conf)
			}
			if err == nil {
				err = dev.Up()
			}
			if err != nil {
				o.logf("tunnel not started, trying again: %v", err)
				break
			}
			up = true
			o.logf("connected: the PPA answers, the tunnel is up")
			o.state(Connected)
		case !alive && up:
			dev.Down()
			up = false
			o.logf("disconnected: the PPA at %s does not answer", c.Target)
			o.state(Waiting)
		case !alive && !up && !waiting:
			o.logf("waiting for the PPA at %s", c.Target)
			o.state(Waiting)
		}
		waiting = !alive
		select {
		case <-ctx.Done():
			if up {
				dev.Down()
			}
			o.logf("stopped")
			return nil
		case <-tick.C:
		}
	}
}
