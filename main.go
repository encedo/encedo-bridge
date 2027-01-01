// encedo-bridge: makes an Encedo PPA plugged into this computer reachable from the internet.
//
// This is the command-line program, for a computer without a desktop (a server, a small router).
// The window with Connect / Disconnect is in gui/. The commands are in usage, below.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
	"github.com/encedo/encedo-bridge/version"
)

const usage = `Encedo Bridge makes the PPA plugged into this computer reachable from the internet.

  encedo-bridge             connect; the first time, set the bridge up with the PPA first

Its steps one by one:
  encedo-bridge setup       bind the bridge to the PPA (a new key, sealed to it) and register it at the gateway
  encedo-bridge register    register again: after a refusal, or when the gateway forgot the bridge
  encedo-bridge run         connect with a bridge that is set up; never sets one up
  encedo-bridge access      show who can reach the PPA from the internet, or change it with -allow and -deny
  encedo-bridge version     print the version and the commit it was built from; with -check also whether there
                            is a newer one
  encedo-bridge genkey      a key pair for a configuration written by hand (the key is then in the file)

Options:
  -config file              the configuration (default ~/.config/encedo-bridge/bridge.json; on Windows
                            %AppData%\com.encedo.bridge\bridge.json)
  -module https://...       the PPA's address on this computer, https://<name>.ence.do (first start, setup)
  -gateway https://...      the gateway, when it is not Encedo's (first start, setup)
  -phone                    log in with the Encedo authenticator only
  -password                 log in with the password only
  -no-register              do not register at the gateway, it is set up by hand (setup)
  -allow list               only these can reach the PPA: IPv4 addresses and subnets, comma-separated;
                            "everyone" lifts the limit (access)
  -deny list                these are always blocked, "none" for nobody (access)
  -reload                   ask the gateway, not the copy in the configuration (access)
  -check                    ask GitHub for the newest version (version)
  -insecure-tls             do not verify the PPA's certificate; a test module only (first start, setup)

Without -phone or -password a phone paired with the PPA is asked first, and the password when there is
none or it does not answer. ENCEDO_BRIDGE_PASSWORD gives the password without a prompt.
`

// cli is one run of the program.
type cli struct {
	con    *console
	dial   func(url string, insecureTLS bool) ppa.Module
	post   ppa.Post
	latest func(context.Context) (string, error)
	run    func(ctx context.Context, c *bridge.Config, o bridge.Options) error

	path     string
	module   string
	gateway  string
	insecure bool
	manual   bool    // do not register
	allow    *string // access: the new lists, nil to leave one as it is
	deny     *string
	reload   bool
	how      method
}

func genkey() error {
	private, public, err := bridge.GenerateKey()
	if err != nil {
		return err
	}
	fmt.Printf("private_key (keep it in the configuration file only): %s\n", private)
	fmt.Printf("public key (give it to the gateway):                  %s\n", public)
	return nil
}

// note is what the phone shows with a request: which computer asks, and for which name.
func note(name string) string {
	n := "Encedo Bridge: " + name
	if h, err := os.Hostname(); err == nil && h != "" {
		n += ", " + strings.Split(h, ".")[0]
	}
	if len(n) > 128 { // the most the module takes; a computer's name is the only long part
		n = strings.ToValidUTF8(n[:128], "")
	}
	return n
}

// session is a login to the module the configuration belongs to.
func (x *cli) session(ctx context.Context, c *bridge.Config) *session {
	return newSession(ctx, x.con, x.dial(c.Module.URL, c.Module.InsecureTLS), x.how, note(c.Name))
}

// start does what is still missing, then connects.
func (x *cli) start(ctx context.Context) error {
	c, err := bridge.ReadConfig(x.path)
	var s *session
	switch {
	case errors.Is(err, os.ErrNotExist):
		where := x.path
		if abs, err := filepath.Abs(x.path); err == nil {
			where = abs
		}
		x.con.say("No bridge is set up yet (%s): setting one up.", where)
		if c, s, err = x.setup(ctx); err != nil {
			return err
		}
	case err != nil:
		return err
	case x.module != "" || x.gateway != "":
		return fmt.Errorf("%s is already set up; to set it up again with a PPA use: encedo-bridge setup", x.path)
	case c.Sealed() && c.Address == "":
		s = x.session(ctx, c)
		if err := x.register(ctx, s, c); err != nil {
			s.close()
			return err
		}
	}
	return x.connect(ctx, s, c)
}

// setup binds the configuration to the PPA and registers it. The session it returns is still
// open: the caller goes on with it, or closes it.
func (x *cli) setup(ctx context.Context) (*bridge.Config, *session, error) {
	c, err := bridge.ReadConfig(x.path)
	if errors.Is(err, os.ErrNotExist) {
		c, err = bridge.NewConfig(), nil
	}
	if err != nil {
		return nil, nil, err
	}
	if x.gateway != "" {
		if !strings.Contains(x.gateway, "://") {
			x.gateway = "https://" + x.gateway
		}
		c.GatewayAPI = x.gateway
	}
	url := x.module
	if url == "" && x.con.tty {
		if url, err = x.con.ask(ctx, "The PPA's address on this computer (<name>.ence.do):"); err != nil {
			return nil, nil, err
		}
	}
	if url != "" && !strings.Contains(url, "://") {
		url = "https://" + url
	}
	if !strings.HasPrefix(url, "https://") || url == "https://" {
		return nil, nil, errors.New("give the PPA's address on this computer: -module https://<name>.ence.do")
	}
	m := x.dial(url, x.insecure)

	// A bridge that is there already: on this computer, or on another one.
	old, err := ppa.BridgeKeys(ctx, m)
	if err != nil {
		old = nil // the module does not tell without a login; the setup itself says what is wrong
	}
	if len(old) > 0 {
		x.con.say("This PPA already has a bridge, on this computer or another one:")
		for _, k := range old {
			x.con.say("  %s, made %s", k.Label, k.Created.Format("2006-01-02 15:04"))
		}
		x.con.say("The PPA's name leads to one bridge only: the new one is to replace it, and the old one then\nno longer makes the PPA reachable. To move a bridge, copy its configuration file instead.")
		if x.con.tty {
			if ok, err := x.con.yes(ctx, "Set up a new bridge?"); err != nil {
				return nil, nil, err
			} else if !ok {
				return nil, nil, errors.New("not set up, nothing was changed")
			}
		}
	}

	s := newSession(ctx, x.con, m, x.how, note("setup, "+strings.TrimPrefix(strings.TrimRight(url, "/"), "https://")))
	if err := x.setupWith(ctx, s, url, c, old); err != nil {
		s.close()
		return nil, nil, err
	}
	return c, s, nil
}

func (x *cli) setupWith(ctx context.Context, s *session, url string, c *bridge.Config, old []ppa.BridgeKey) error {
	if err := ppa.Setup(ctx, s.m, s.login, url, x.insecure, c); err != nil {
		return err
	}
	// Saved before the registration: the key in the module exists now, whatever the gateway says.
	// The address was the old key's, the gateway gives a new one.
	if !x.manual {
		c.Address = ""
	}
	if err := c.Save(x.path); err != nil {
		return err
	}
	x.con.say("The bridge is set up for %s; its key is sealed to the PPA.", c.Name)
	x.con.say("Public key: %s", c.PublicKey)
	if x.manual {
		x.con.say("Not registered: give the public key to the gateway and put what it assigns in %s: address, gateway_public_key, gateway_endpoint, gateway_address.", x.path)
		return nil
	}
	if err := x.register(ctx, s, c); err != nil {
		return err
	}
	if !x.con.tty {
		return nil
	}
	for _, k := range old {
		ok, err := x.con.yes(ctx, fmt.Sprintf("Delete the old key %q from the PPA? This cannot be undone, and the bridge that uses it never starts again.", k.Label))
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		// The new bridge is ready whatever happens to the old key.
		if err := ppa.DeleteBridgeKey(ctx, s.m, s.login, k.KID); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			x.con.say("Not deleted: %v", err)
			continue
		}
		x.con.say("Deleted.")
	}
	return nil
}

// register registers the bridge at the gateway and saves what the gateway answered.
func (x *cli) register(ctx context.Context, s *session, c *bridge.Config) error {
	reg, err := ppa.Register(ctx, s.m, s.login, c, x.post)
	if err != nil {
		return fmt.Errorf("%w\n(the bridge is set up; try again with: encedo-bridge register)", err)
	}
	if err := c.Save(x.path); err != nil {
		return err
	}
	how := "the gateway's own challenge"
	if reg.Proof {
		how = "challenge of the attestation service, key in the module proven"
	}
	x.con.say("Registered at the gateway: tunnel address %s, %s (%s).", reg.Address, reg.State, how)
	if reg.State != "active" {
		x.con.say("The name starts to work about a minute after the bridge connects.")
	}
	return nil
}

func (x *cli) registerAgain(ctx context.Context) error {
	c, err := bridge.ReadConfig(x.path)
	if err != nil {
		return err
	}
	if !c.Sealed() {
		return errors.New("this configuration is not bound to a PPA: run setup first")
	}
	s := x.session(ctx, c)
	defer s.close()
	return x.register(ctx, s, c)
}

// access shows who can reach the PPA, or changes it. Shown is the copy in the configuration, when there
// is one: that takes no login. A list that is not given stays as the gateway has it now.
func (x *cli) access(ctx context.Context) error {
	c, err := bridge.ReadConfig(x.path)
	if err != nil {
		return err
	}
	if !c.Sealed() || c.Address == "" {
		return errors.New("this bridge is not registered at the gateway: set it up first")
	}
	var allow, deny []netip.Prefix // checked before anybody is asked to log in
	if x.allow != nil {
		if allow, err = addressList(*x.allow, "everyone"); err != nil {
			return fmt.Errorf("-allow: %w", err)
		}
	}
	if x.deny != nil {
		if deny, err = addressList(*x.deny, "none"); err != nil {
			return fmt.Errorf("-deny: %w", err)
		}
	}
	change := x.allow != nil || x.deny != nil
	a, asOf, known := ppa.KnownAccess(c)
	if change || x.reload || !known {
		s := x.session(ctx, c)
		defer s.close()
		if x.allow == nil || x.deny == nil {
			if a, err = ppa.GetAccess(ctx, s.m, s.login, c, x.post); err != nil {
				return err
			}
		}
		if x.allow != nil {
			a.Allow = allow
		}
		if x.deny != nil {
			a.Deny = deny
		}
		if change {
			if a, err = ppa.SetAccess(ctx, s.m, s.login, c, x.post, a); err != nil {
				return err
			}
		}
		if err := c.Save(x.path); err != nil {
			return err
		}
		asOf = c.Access.AsOf
	}
	show := func(title string, list []netip.Prefix, empty string) {
		x.con.say("%s", title)
		lines := ppa.Addresses(list)
		if len(lines) == 0 {
			lines = []string{empty}
		}
		for _, l := range lines {
			x.con.say("  %s", l)
		}
	}
	show(c.Name+" can be reached by:", a.Allow, "everyone")
	show("Always blocked:", a.Deny, "none")
	x.con.say("As the gateway said on %s.", asOf.Local().Format("2006-01-02 15:04"))
	return nil
}

// addressList reads -allow and -deny; empty is the word for a list with nothing in it. No word and no
// address is a mistake: an empty -allow would let everyone in.
func addressList(typed, empty string) ([]netip.Prefix, error) {
	if strings.TrimSpace(typed) == empty {
		return nil, nil
	}
	list, err := ppa.ParseAddresses(strings.Split(typed, ","))
	if err == nil && len(list) == 0 {
		err = fmt.Errorf("give addresses, or %q", empty)
	}
	return list, err
}

// connect runs the bridge until ctx ends. s is a session that is open already, or nil.
func (x *cli) connect(ctx context.Context, s *session, c *bridge.Config) error {
	if s != nil {
		defer s.close()
	}
	if err := c.Validate(); err != nil {
		return fmt.Errorf("%s: %w", x.path, err)
	}
	opts := bridge.Options{Logf: log.Printf}
	if c.Sealed() {
		if s == nil {
			s = x.session(ctx, c)
			defer s.close()
		}
		private, err := ppa.Unlock(ctx, s.m, s.login, c)
		if err != nil {
			return err
		}
		c.PrivateKey = private
		opts.Probe = ppa.Probe(s.m)
		s.close() // nothing of the login is kept while the bridge runs
	} else if x.how == phoneOnly {
		return errors.New("-phone: this configuration is not bound to a PPA, it needs no login")
	}
	return x.run(ctx, c, opts)
}

// defaultPath is the person's configuration. Earlier versions kept it in the current directory: one
// that is there is used while there is none in its place.
func (x *cli) defaultPath() (string, error) {
	path, err := bridge.ConfigPath()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat("bridge.json"); err == nil {
			x.con.say("Using bridge.json in this directory; its place is now %s.", path)
			return "bridge.json", nil
		}
	}
	return path, nil
}

// command runs one command line (without the program's name).
func (x *cli) command(ctx context.Context, args []string) error {
	name := "" // the bare program
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(x.con.out)
	fs.Usage = func() { fmt.Fprint(x.con.out, usage) }
	var phone, password, check bool
	switch name {
	case "", "setup", "register", "run", "access":
		fs.StringVar(&x.path, "config", "", "")
		fs.BoolVar(&phone, "phone", false, "")
		fs.BoolVar(&password, "password", false, "")
	case "genkey":
	case "version":
		fs.BoolVar(&check, "check", false, "")
	case "help":
		fs.Usage()
		return nil
	default:
		return fmt.Errorf("unknown command %q; encedo-bridge help lists them", name)
	}
	if name == "" || name == "setup" {
		fs.StringVar(&x.module, "module", "", "")
		fs.StringVar(&x.gateway, "gateway", "", "")
		fs.BoolVar(&x.insecure, "insecure-tls", false, "")
	}
	if name == "access" {
		fs.Func("allow", "", func(s string) error { x.allow = &s; return nil })
		fs.Func("deny", "", func(s string) error { x.deny = &s; return nil })
		fs.BoolVar(&x.reload, "reload", false, "")
	}
	if name == "setup" {
		fs.BoolVar(&x.manual, "no-register", false, "")
	}
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return errUsage
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%q is not expected here; encedo-bridge help lists the commands", fs.Arg(0))
	}
	if name != "genkey" && name != "version" && x.path == "" {
		var err error
		if x.path, err = x.defaultPath(); err != nil {
			return err
		}
	}
	switch {
	case phone && password:
		return errors.New("-phone and -password: choose one")
	case phone:
		x.how = phoneOnly
	case password:
		x.how = passwordOnly
	}
	switch name {
	case "genkey":
		return genkey()
	case "version":
		fmt.Fprintln(x.con.out, "encedo-bridge", version.String())
		if !check {
			return nil
		}
		v, err := x.latest(ctx)
		if err != nil {
			return fmt.Errorf("the newest version is not known: %w", err)
		}
		if version.Newer(v) {
			x.con.say("Version %s is available: %s", v, version.Page(v))
		} else {
			x.con.say("There is no newer version.")
		}
		return nil
	case "setup":
		_, s, err := x.setup(ctx)
		if s != nil {
			s.close()
		}
		return err
	case "register":
		return x.registerAgain(ctx)
	case "access":
		return x.access(ctx)
	case "run":
		c, err := bridge.LoadConfig(x.path)
		if err != nil {
			return err
		}
		return x.connect(ctx, nil, c)
	}
	return x.start(ctx)
}

// errUsage: the flag package has said what is wrong already.
var errUsage = errors.New("usage")

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	x := &cli{
		con:    newConsole(),
		dial:   func(url string, insecureTLS bool) ppa.Module { return ppa.Dial(url, insecureTLS) },
		post:   ppa.HTTPPost,
		latest: version.Latest,
		run:    bridge.Run,
	}
	switch err := x.command(ctx, os.Args[1:]); {
	case err == nil:
	case errors.Is(err, errUsage):
		os.Exit(2)
	case ctx.Err() != nil:
		time.Sleep(50 * time.Millisecond) // let an interrupted prompt give the terminal back
		fmt.Fprintln(os.Stderr, "\nencedo-bridge: interrupted")
		os.Exit(130)
	default:
		fmt.Fprintln(os.Stderr, "encedo-bridge:", err)
		os.Exit(1)
	}
}
