// encedo-bridge-gui: the bridge with a window. One program, one process: the window holds the
// bridge itself, so Disconnect or Quit takes the PPA off the internet.
package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"

	hem "github.com/encedo/hem-sdk-go"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
	"github.com/encedo/encedo-bridge/version"
)

const (
	appID       = "com.encedo.bridge"
	windowTitle = "Encedo Bridge"
	logKeep     = 200 // lines shown in the window
)

//go:embed icon.svg
var iconSVG []byte

var appIcon = fyne.NewStaticResource("icon.svg", iconSVG)

type ui struct {
	app     fyne.App
	win     fyne.Window
	hasTray bool

	cfgPath string
	cfg     *bridge.Config

	// do runs a function on the window's goroutine: fyne.Do, except in tests, where the test
	// driver has no such goroutine and the test serialises the calls itself.
	do func(func())
	// work counts bridge goroutines that may still touch the window.
	work sync.WaitGroup

	// dial reaches the module; askPassword asks the person for its password and waitPhone shows
	// that the phone is asked (login.go). They are fields so that a test can stand in for the PPA
	// and for the person.
	dial        func(url string, insecureTLS bool) ppa.Module
	askPassword func(title string, then func(password []byte), cancelled func())
	waitPhone   func(phones string, cancel, usePassword func()) (hide func())
	post        ppa.Post // how a registration reaches the gateway
	// tokens are the PPA's, by scope: what was allowed for the setup or the registration also does for
	// the Connect after it. None is kept once the bridge is unlocked, so a later Connect asks again.
	// The Access page keeps them while it is open, for its Save.
	// One action with the PPA runs at a time (busy), and only that action touches them.
	tokens  map[string]string
	lookSet bool   // the Appearance was changed since the last Save
	busy    string // what is being done with the PPA right now, "" when nothing

	// The bridge. cancel is nil while it is not running; done closes when it has stopped.
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	stats  *bridge.Stats

	state bridge.State
	since time.Time
	lines []string

	updates // a newer version (update.go)
	pages   // the window (pages.go)
}

func main() {
	configPath := flag.String("config", "", "configuration `file` (default bridge.json in the person's configuration directory)")
	connect := flag.Bool("connect", false, "connect at start")
	background := flag.Bool("background", false, "start in the tray, without the window")
	themeFlag := flag.String("theme", "", "colour scheme: auto, dark or light (default: as set in Settings)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.String())
		return
	}
	if _, err := themeFor(*themeFlag); *themeFlag != "" && err != nil {
		fmt.Fprintln(os.Stderr, "encedo-bridge-gui:", err)
		os.Exit(2)
	}

	// One window per user: a second launch shows the first one.
	var ln net.Listener
	if dir, err := bridge.ConfigDir(); err == nil {
		l, handedOver, err := claimInstance(dir)
		if handedOver {
			return
		}
		if err == nil {
			ln = l
			defer ln.Close()
		}
	}

	if *configPath == "" {
		path, err := bridge.ConfigPath()
		if err != nil {
			fmt.Fprintln(os.Stderr, "encedo-bridge-gui:", err)
			os.Exit(1)
		}
		*configPath = path
	}

	alignScaleWithDesktop() // before Fyne reads the scale

	// Declared before the application exists: every change to the window made off the main
	// goroutine goes through fyne.Do, and saying so turns the toolkit's old safety net off.
	app.SetMetadata(fyne.AppMetadata{
		ID:         appID,
		Name:       windowTitle,
		Version:    version.Number,
		Migrations: map[string]bool{"fyneDo": true},
	})
	a := app.NewWithID(appID)
	a.SetIcon(appIcon)
	name := *themeFlag
	if name == "" {
		name = a.Preferences().StringWithFallback(prefTheme, "auto")
	}
	th, err := themeFor(name)
	if err != nil {
		th = encedoTheme{} // a stored value this build does not know
	}
	a.Settings().SetTheme(th)

	u := &ui{app: a, cfgPath: *configPath, do: fyne.Do, tokens: map[string]string{}}
	u.dial = func(url string, insecureTLS bool) ppa.Module { return ppa.Dial(url, insecureTLS) }
	u.askPassword = u.passwordDialog
	u.waitPhone = u.phoneDialog
	u.post = ppa.HTTPPost
	u.latest = version.Latest
	u.logf("Encedo Bridge %s started", version.String())
	u.loadConfig()
	u.setupTray()
	if u.hasTray {
		a.Lifecycle().SetOnStarted(trayOnly)
	}
	if ln != nil {
		go serveInstance(ln, func() { u.do(u.present) })
	}

	u.render()

	// The numbers in the window move while the bridge works.
	go func() {
		for range time.Tick(time.Second) {
			u.do(u.renderLive)
		}
	}()
	go u.watchVersion()
	if *connect {
		u.connect()
	}
	// Started at login: the tray icon alone. The window is made when it is first shown.
	if !*background || !u.hasTray {
		u.present()
	}
	a.Run()
	u.stop()
}

// ---- configuration ----

// loadConfig reads the configuration. There is no file before the setup.
func (u *ui) loadConfig() {
	c, err := bridge.ReadConfig(u.cfgPath)
	switch {
	case err == nil:
		u.cfg = c
		u.logf("configuration: %s", u.cfgPath)
	case errors.Is(err, os.ErrNotExist):
		u.cfg = bridge.NewConfig()
		u.logf("not set up yet")
	default:
		u.cfg = bridge.NewConfig()
		u.logf("the configuration could not be read: %v", err)
	}
}

// ---- the bridge ----

func (u *ui) running() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cancel != nil
}

func (u *ui) connect() {
	if u.running() || u.busy != "" {
		return
	}
	if err := u.cfg.Validate(); err != nil {
		u.failed("not connected", err)
		return
	}
	u.go2(pageStatus)
	if u.cfg.Sealed() {
		// The key is in the file only sealed: the PPA opens it for whoever logs in.
		u.unlock()
		return
	}
	u.start(*u.cfg, nil)
}

// unlock logs in to the PPA, has it open the bridge's key and starts the bridge with it. The key
// goes to the bridge and nowhere else; the bridge then lives only as long as the PPA answers.
func (u *ui) unlock() {
	cfg := *u.cfg
	u.setBusy("Logging in to the PPA")
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
		defer cancel()
		m := u.dial(cfg.Module.URL, cfg.Module.InsecureTLS)
		l := u.newLogin(ctx, m, "To unlock the bridge.", phoneNote(cfg.Name))
		var private string
		err := u.withTokens(l, func(login ppa.Login) (err error) {
			private, err = ppa.Unlock(ctx, m, login, &cfg)
			return err
		})
		clear(u.tokens)
		l.close()
		u.do(func() {
			u.setBusy("")
			if err != nil {
				u.failed("not connected", err)
				return
			}
			cfg.PrivateKey = private
			u.start(cfg, ppa.Probe(m))
		})
	}()
}

// withTokens does something with the PPA with the tokens that are kept, and once more with a new login
// when the PPA no longer takes them.
func (u *ui) withTokens(l *login, do func(ppa.Login) error) error {
	kept := len(u.tokens) > 0
	err := do(ppa.Keep(l.token, u.tokens))
	var he *hem.HemError
	if kept && errors.As(err, &he) && (he.Status == 401 || he.Status == 403) {
		clear(u.tokens)
		err = do(ppa.Keep(l.token, u.tokens))
	}
	return err
}

// protect binds the configuration to the PPA at url: a new key, sealed to the module.
func (u *ui) protect(url string, insecureTLS bool) {
	cfg := *u.cfg
	if g := u.gatewayURL(); g != "" {
		cfg.GatewayAPI = g
	}
	u.go2(pageStatus)
	u.setBusy("Setting the bridge up")
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
		defer cancel()
		m := u.dial(url, insecureTLS)
		l := u.newLogin(ctx, m, "To set the bridge up.", phoneNote("setup, "+strings.TrimPrefix(url, "https://")))
		login := ppa.Keep(l.token, u.tokens)
		err := ppa.Setup(ctx, m, login, url, insecureTLS, &cfg)
		if err == nil {
			cfg.Address = ""          // the old key's; the gateway gives a new one
			err = cfg.Save(u.cfgPath) // the key in the module exists now, whatever the gateway says
		}
		var reg ppa.Registration
		var regErr error
		if err == nil {
			if reg, regErr = ppa.Register(ctx, m, login, &cfg, u.post); regErr == nil {
				err = cfg.Save(u.cfgPath)
			}
		}
		l.close()
		u.do(func() {
			u.setBusy("")
			if err != nil {
				u.go2(pageSetup)
				u.addr.SetText(host(url))
				u.failed("not set up", err)
				return
			}
			u.cfg = &cfg
			u.logf("the bridge's key is now sealed to the PPA, for %s", cfg.Name)
			if regErr != nil {
				u.failed("not registered at the gateway", regErr)
			} else {
				u.registered(reg)
			}
			u.render()
		})
	}()
}

func (u *ui) registered(reg ppa.Registration) {
	u.logf("registered at the gateway, tunnel address %s, %s", reg.Address, reg.State)
	u.message = "Set up. You can connect now."
}

// register registers a bridge that is set up: the gateway refused it, or did not answer, before.
func (u *ui) register() {
	if u.running() || u.busy != "" {
		return
	}
	cfg := *u.cfg
	u.go2(pageStatus)
	u.setBusy("Registering at the gateway")
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
		defer cancel()
		m := u.dial(cfg.Module.URL, cfg.Module.InsecureTLS)
		l := u.newLogin(ctx, m, "To register the bridge.", phoneNote(cfg.Name))
		reg, err := ppa.Register(ctx, m, ppa.Keep(l.token, u.tokens), &cfg, u.post)
		l.close()
		if err == nil {
			err = cfg.Save(u.cfgPath)
		}
		u.do(func() {
			u.setBusy("")
			if err != nil {
				u.failed("not registered at the gateway", err)
				return
			}
			u.cfg = &cfg
			u.registered(reg)
			u.render()
		})
	}()
}

// erase makes the program as new: the bridge's key deleted from the PPA first, then everything kept
// here. When the key cannot be deleted nothing changes, and a bridge that works goes on working.
func (u *ui) erase() {
	if u.busy != "" {
		return
	}
	cfg := *u.cfg
	u.go2(pageStatus)
	u.setBusy("Erasing the bridge")
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		if cfg.Sealed() {
			ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
			defer cancel()
			if err := u.deleteKey(ctx, &cfg); err != nil {
				u.do(func() { u.setBusy(""); u.failed("not erased", err) })
				return
			}
		}
		u.stop()
		clear(u.tokens)
		u.do(func() {
			u.setBusy("")
			if err := os.Remove(u.cfgPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				u.failed("the configuration was not deleted", err)
				return
			}
			u.loadConfig()
			u.addr.SetText("")
			u.look.SetSelected(themeLabel("auto"))
			u.lookSet = false
			u.setUpdates(false)
			if autostartOn() {
				if err := setAutostart(false); err != nil {
					u.failed("start at login not turned off", err)
					return
				}
			}
			u.logf("erased")
			u.message = "Erased."
			u.render()
		})
	}()
}

// deleteKey deletes the bridge's key from the PPA; one that is not there any more is as good.
func (u *ui) deleteKey(ctx context.Context, cfg *bridge.Config) error {
	m := u.dial(cfg.Module.URL, cfg.Module.InsecureTLS)
	keys, err := ppa.BridgeKeys(ctx, m)
	var he *hem.HemError
	if err != nil && !(errors.As(err, &he) && he.Status != 0) {
		return err
	}
	// A PPA that does not tell without a login (an HTTP status) is asked to delete all the same.
	if err == nil && !slices.ContainsFunc(keys, func(k ppa.BridgeKey) bool { return k.KID == cfg.Module.KID }) {
		return nil
	}
	l := u.newLogin(ctx, m, "To erase the bridge.", phoneNote("erase, "+cfg.Name))
	defer l.close()
	return ppa.DeleteBridgeKey(ctx, m, l.token, cfg.Module.KID)
}

func (u *ui) setBusy(what string) {
	u.busy = what
	if what != "" {
		u.logf("%s", strings.ToLower(what[:1])+what[1:])
	}
	u.render()
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// start runs the bridge with a configuration that holds its key. probe, when given, is the watch
// on the PPA that ends the bridge.
func (u *ui) start(cfg bridge.Config, probe func(context.Context) error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	stats := &bridge.Stats{}
	u.mu.Lock()
	u.cancel, u.done, u.stats = cancel, done, stats
	u.mu.Unlock()
	u.setState(bridge.Waiting)

	u.work.Add(1)
	go func() {
		defer u.work.Done()
		err := bridge.Run(ctx, &cfg, bridge.Options{
			OnState: func(s bridge.State) {
				if s != bridge.Stopped { // the end is reported below, with its reason
					u.do(func() { u.setState(s) })
				}
			},
			Logf:  func(f string, args ...any) { u.do(func() { u.logf(f, args...) }) },
			Stats: stats,
			Probe: probe,
		})
		cfg.PrivateKey = ""
		cancel()
		u.mu.Lock()
		u.cancel, u.done = nil, nil
		u.mu.Unlock()
		close(done)
		u.do(func() {
			u.setState(bridge.Stopped)
			if err != nil {
				u.failed("the bridge stopped", err)
				u.notify("Disconnected", u.problem)
			}
		})
	}()
}

func (u *ui) disconnect() {
	u.mu.Lock()
	cancel := u.cancel
	u.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// stop ends the bridge and waits for it, so that the tunnel is down before the program exits.
func (u *ui) stop() {
	u.mu.Lock()
	cancel, done := u.cancel, u.done
	u.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

func (u *ui) setState(s bridge.State) {
	if s != u.state {
		u.since = time.Now()
	}
	u.state = s
	u.render()
}

func (u *ui) logf(format string, args ...any) {
	line := time.Now().Format("15:04:05") + "  " + fmt.Sprintf(format, args...)
	u.lines = append(u.lines, line)
	if len(u.lines) > logKeep {
		u.lines = u.lines[len(u.lines)-logKeep:]
	}
	if u.page == pageLog {
		u.render()
	}
}
