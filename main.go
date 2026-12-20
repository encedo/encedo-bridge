// encedo-bridge: makes an Encedo PPA plugged into this computer reachable from the internet.
//
// This is the command-line program, for a computer without a desktop (a server, a small router).
// The window with Connect / Disconnect is in gui/.
//
//	encedo-bridge genkey                 a new key pair for the configuration
//	encedo-bridge run [-config file]     run the bridge until interrupted
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/encedo/encedo-bridge/bridge"
)

func genkey() error {
	private, public, err := bridge.GenerateKey()
	if err != nil {
		return err
	}
	fmt.Printf("private_key (keep it in the configuration file only): %s\n", private)
	fmt.Printf("public key (give it to the gateway):                  %s\n", public)
	return nil
}

func run(path string) error {
	c, err := bridge.LoadConfig(path)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return bridge.Run(ctx, c, bridge.Options{Logf: log.Printf})
}

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: encedo-bridge genkey | run [-config bridge.json]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "genkey":
		err = genkey()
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
