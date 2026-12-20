// encedo-bridge: makes an Encedo PPA plugged into this computer reachable from the internet.
//
// This is the command-line program, for a computer without a desktop (a server, a small router).
// The window with Connect / Disconnect is in gui/.
//
//	encedo-bridge setup -module https://<name>.ence.do [-config file]
//	                                     bind the bridge to the PPA: a new key, sealed to the module
//	                                     and register it at the gateway with the module's attestation
//	encedo-bridge register [-config file] register again (after a refusal, or when the gateway forgot the bridge)
//	encedo-bridge run [-config file]     run the bridge until interrupted (asks for the PPA's password
//	                                     when the key is sealed)
//	encedo-bridge genkey                 a key pair for a configuration written by hand (key in the file)
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
)

// passwordEnv gives the PPA's password to a bridge started without a terminal. Whoever can read
// the environment of the process can read it: prefer the prompt.
const passwordEnv = "ENCEDO_BRIDGE_PASSWORD"

func genkey() error {
	private, public, err := bridge.GenerateKey()
	if err != nil {
		return err
	}
	fmt.Printf("private_key (keep it in the configuration file only): %s\n", private)
	fmt.Printf("public key (give it to the gateway):                  %s\n", public)
	return nil
}

func password() ([]byte, error) {
	if p := os.Getenv(passwordEnv); p != "" {
		return []byte(p), nil
	}
	fmt.Fprint(os.Stderr, "PPA password: ")
	if term.IsTerminal(int(os.Stdin.Fd())) {
		p, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return p, err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return nil, errors.New("no password given")
	}
	return []byte(strings.TrimRight(line, "\r\n")), nil
}

func setup(path, module string, insecureTLS, register bool) error {
	c, err := bridge.ReadConfig(path)
	if errors.Is(err, os.ErrNotExist) {
		c, err = bridge.NewConfig(), nil
	}
	if err != nil {
		return err
	}
	if !strings.HasPrefix(module, "https://") {
		return errors.New("-module is the address of the PPA on this computer, https://<name>.ence.do")
	}
	pw, err := password()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	m := ppa.Dial(module, insecureTLS)
	if err := ppa.Setup(ctx, m, module, insecureTLS, pw, c); err != nil {
		return err
	}
	// Saved before the registration: the key in the module exists now, whatever the gateway says.
	if err := c.Save(path); err != nil {
		return err
	}
	fmt.Printf("bridge %s set up for %s; the key is sealed to the PPA\n", c.ID, c.Name)
	fmt.Printf("public key: %s\n", c.PublicKey)
	if !register {
		fmt.Printf("not registered: give the public key to the gateway and put the tunnel address it assigns in %s (\"address\")\n", path)
		return nil
	}
	return registered(ctx, m, pw, c, path)
}

// registered registers the bridge at the gateway and saves what the gateway answered.
func registered(ctx context.Context, m ppa.Module, pw []byte, c *bridge.Config, path string) error {
	reg, err := ppa.Register(ctx, m, pw, c, ppa.HTTPPost)
	if err != nil {
		return fmt.Errorf("%w\n(the bridge is set up; try again with: encedo-bridge register)", err)
	}
	if err := c.Save(path); err != nil {
		return err
	}
	how := "the gateway's own challenge"
	if reg.Proof {
		how = "challenge of the attestation service, key in the module proven"
	}
	fmt.Printf("registered at the gateway: tunnel address %s, %s (%s)\n", reg.Address, reg.State, how)
	if reg.State != "active" {
		fmt.Println("the name starts to work about a minute after the bridge connects (encedo-bridge run)")
	}
	return nil
}

func registerAgain(path string) error {
	c, err := bridge.ReadConfig(path)
	if err != nil {
		return err
	}
	if !c.Sealed() {
		return errors.New("this configuration is not bound to a PPA: run setup first")
	}
	pw, err := password()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return registered(ctx, ppa.Dial(c.Module.URL, c.Module.InsecureTLS), pw, c, path)
}

func run(path string) error {
	c, err := bridge.LoadConfig(path)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	opts := bridge.Options{Logf: log.Printf}
	if c.Sealed() {
		pw, err := password()
		if err != nil {
			return err
		}
		m := ppa.Dial(c.Module.URL, c.Module.InsecureTLS)
		unlockCtx, cancel := context.WithTimeout(ctx, time.Minute)
		c.PrivateKey, err = ppa.Unlock(unlockCtx, m, pw, c)
		cancel()
		for i := range pw {
			pw[i] = 0
		}
		if err != nil {
			return err
		}
		opts.Probe = ppa.Probe(m)
	}
	return bridge.Run(ctx, c, opts)
}

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: encedo-bridge setup -module https://<name>.ence.do | register | run | genkey   (each takes -config bridge.json)")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "genkey":
		err = genkey()
	case "setup":
		fs := flag.NewFlagSet("setup", flag.ExitOnError)
		path := fs.String("config", "bridge.json", "configuration file")
		module := fs.String("module", "", "the PPA's address on this computer, https://<name>.ence.do")
		insecure := fs.Bool("insecure-tls", false, "do not verify the module's certificate (a test module only)")
		manual := fs.Bool("no-register", false, "do not register at the gateway (the gateway side is then set up by hand)")
		fs.Parse(os.Args[2:])
		err = setup(*path, *module, *insecure, !*manual)
	case "register":
		fs := flag.NewFlagSet("register", flag.ExitOnError)
		path := fs.String("config", "bridge.json", "configuration file")
		fs.Parse(os.Args[2:])
		err = registerAgain(*path)
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		path := fs.String("config", "bridge.json", "configuration file")
		fs.Parse(os.Args[2:])
		err = run(*path)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "encedo-bridge:", err)
		os.Exit(1)
	}
}
