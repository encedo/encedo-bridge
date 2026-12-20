// encedo-bridge-gui: the bridge with a window. One program, one process: the window holds the
// bridge itself, so Disconnect or Quit takes the PPA off the internet.
package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"image/color"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
)

const (
	appID       = "com.encedo.bridge"
	windowTitle = "Encedo Bridge"
	configName  = "bridge.json"
	logKeep     = 200 // lines shown in the window
	windowWidth = 440
)

// version is set by the build (-ldflags "-X main.version=...").
var version = "dev"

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

	// dial reaches the module; askPassword asks the person for its password. Both are fields so
	// that a test can stand in for the PPA and for the person.
	dial        func(url string, insecureTLS bool) ppa.Module
	askPassword func(title string, then func(password []byte))
	post        ppa.Post // how a registration reaches the gateway
	busy        string   // what is being done with the PPA right now, "" when nothing

	// The bridge. cancel is nil while it is not running; done closes when it has stopped.
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	stats  *bridge.Stats

	state bridge.State
	since time.Time
	lines []string

	dot      *canvas.Circle
	headline *widget.Label
	detail   *widget.Label
	link     *widget.Hyperlink
	action   *widget.Button
	settings *widget.Button
	rows     map[string]*widget.Label
	logText  *widget.Label
	logView  *container.Scroll

	trayMenu       *fyne.Menu
	trayStatus     *fyne.MenuItem
	trayConnect    *fyne.MenuItem
	trayDisconnect *fyne.MenuItem
}

func main() {
	defaultConfig := configName
	if dir, err := instanceDir(); err == nil {
		defaultConfig = filepath.Join(dir, configName)
	}
	configPath := flag.String("config", defaultConfig, "configuration `file`")
	connect := flag.Bool("connect", false, "connect at start")
	themeName := flag.String("theme", "auto", "colour scheme: auto, dark or light")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	th, err := themeFor(*themeName)
	if err != nil {
		fmt.Fprintln(os.Stderr, "encedo-bridge-gui:", err)
		os.Exit(2)
	}

	// One window per user: a second launch shows the first one.
	var ln net.Listener
	if dir, err := instanceDir(); err == nil {
		l, handedOver, err := claimInstance(dir)
		if handedOver {
			return
		}
		if err == nil {
			ln = l
			defer ln.Close()
		}
	}

	// Declared before the application exists: every change to the window made off the main
	// goroutine goes through fyne.Do, and saying so turns the toolkit's old safety net off.
	app.SetMetadata(fyne.AppMetadata{
		ID:         appID,
		Name:       windowTitle,
		Version:    version,
		Migrations: map[string]bool{"fyneDo": true},
	})
	a := app.NewWithID(appID)
	a.SetIcon(appIcon)
	a.Settings().SetTheme(th)

	u := &ui{app: a, cfgPath: *configPath, rows: map[string]*widget.Label{}, do: fyne.Do}
	u.dial = func(url string, insecureTLS bool) ppa.Module { return ppa.Dial(url, insecureTLS) }
	u.askPassword = u.passwordDialog
	u.post = ppa.HTTPPost
	u.win = a.NewWindow(windowTitle)
	u.build()
	u.setupTray()
	u.win.SetCloseIntercept(u.closeWindow)
	if ln != nil {
		go serveInstance(ln, func() { u.do(u.present) })
	}

	u.loadConfig()
	u.render()

	// The numbers in the window move while the bridge works.
	go func() {
		for range time.Tick(time.Second) {
			u.do(u.renderLive)
		}
	}()
	if *connect {
		u.connect()
	}
	u.win.ShowAndRun()
	u.stop()
}

// ---- configuration ----

// loadConfig reads the configuration, or makes one with a new key when there is none yet.
func (u *ui) loadConfig() {
	c, err := bridge.ReadConfig(u.cfgPath)
	switch {
	case err == nil:
		u.cfg = c
	case errors.Is(err, os.ErrNotExist):
		c = bridge.NewConfig()
		c.PrivateKey, _, err = bridge.GenerateKey()
		if err == nil {
			err = c.Save(u.cfgPath)
		}
		if err != nil {
			u.cfg = bridge.NewConfig()
			u.logf("the configuration could not be created: %v", err)
			return
		}
		u.cfg = c
		u.logf("a new key was made; the configuration is in %s", u.cfgPath)
	default:
		u.cfg = bridge.NewConfig()
		u.logf("the configuration could not be read: %v", err)
	}
}

// configProblem says in plain words what the configuration still lacks, or "".
func (u *ui) configProblem() string {
	err := u.cfg.Validate()
	if err == nil {
		return ""
	}
	if strings.HasPrefix(err.Error(), "address:") {
		return "Give the public key to the gateway and enter the tunnel address it assigns (Settings)."
	}
	return "The configuration is not complete: " + err.Error()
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
	if p := u.configProblem(); p != "" {
		u.logf("%s", p)
		u.render()
		return
	}
	if u.cfg.Sealed() {
		// The key is in the file only sealed: the PPA opens it for whoever logs in.
		u.askPassword("Log in to the PPA to unlock the bridge", u.unlock)
		return
	}
	u.start(*u.cfg, nil)
}

// unlock logs in to the PPA, has it open the bridge's key and starts the bridge with it. The key
// goes to the bridge and nowhere else; the bridge then lives only as long as the PPA answers.
func (u *ui) unlock(password []byte) {
	cfg := *u.cfg
	u.setBusy("Logging in to the PPA")
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		m := u.dial(cfg.Module.URL, cfg.Module.InsecureTLS)
		private, err := ppa.Unlock(ctx, m, password, &cfg)
		wipe(password)
		u.do(func() {
			u.setBusy("")
			if err != nil {
				u.logf("not connected: %v", err)
				return
			}
			cfg.PrivateKey = private
			u.start(cfg, ppa.Probe(m))
		})
	}()
}

// protect binds the configuration to the PPA at url: a new key, sealed to the module.
func (u *ui) protect(url string, insecureTLS bool, password []byte) {
	cfg := *u.cfg
	u.setBusy("Setting the bridge up with the PPA")
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		m := u.dial(url, insecureTLS)
		err := ppa.Setup(ctx, m, url, insecureTLS, password, &cfg)
		if err == nil {
			err = cfg.Save(u.cfgPath) // the key in the module exists now, whatever the gateway says
		}
		var reg ppa.Registration
		var regErr error
		if err == nil {
			if reg, regErr = ppa.Register(ctx, m, password, &cfg, u.post); regErr == nil {
				err = cfg.Save(u.cfgPath)
			}
		}
		wipe(password)
		u.do(func() {
			u.setBusy("")
			if err != nil {
				u.logf("not set up: %v", err)
				return
			}
			u.cfg = &cfg
			u.logf("the bridge's key is now sealed to the PPA, for %s", cfg.Name)
			switch {
			case regErr != nil:
				u.logf("not registered at the gateway: %v", regErr)
			case reg.State == "active":
				u.logf("registered at the gateway, tunnel address %s", reg.Address)
			default:
				u.logf("registered at the gateway, tunnel address %s; the name works about a minute after Connect", reg.Address)
			}
			u.render()
		})
	}()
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
			if err != nil && !errors.Is(err, ppa.ErrGone) && !errors.Is(err, ppa.ErrRestarted) {
				u.logf("the bridge stopped: %v", err)
			}
			u.setState(bridge.Stopped)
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
	if u.logText != nil {
		u.logText.SetText(strings.Join(u.lines, "\n"))
		u.logView.ScrollToBottom()
	}
}

// ---- the window ----

func (u *ui) build() {
	u.dot = canvas.NewCircle(color.Transparent)
	u.headline = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	u.detail = widget.NewLabel("")
	u.detail.Wrapping = fyne.TextWrapWord
	u.link = widget.NewHyperlink("", nil)
	u.action = widget.NewButton("Connect", func() {
		if u.running() {
			u.disconnect()
		} else {
			u.connect()
		}
	})
	u.settings = widget.NewButtonWithIcon("Settings", theme.SettingsIcon(), u.showSettings)

	head := container.NewHBox(
		container.NewCenter(container.NewGridWrap(fyne.NewSize(16, 16), u.dot)),
		u.headline,
	)

	form := widget.NewForm()
	for _, name := range []string{"PPA", "Tunnel address", "Gateway", "Key", "Connections"} {
		l := widget.NewLabel("")
		l.Truncation = fyne.TextTruncateEllipsis
		u.rows[name] = l
		form.Append(name, l)
	}

	u.logText = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	u.logText.Wrapping = fyne.TextWrapBreak
	u.logView = container.NewVScroll(u.logText)
	u.logView.SetMinSize(fyne.NewSize(0, 130))

	top := container.NewVBox(
		head,
		u.link,
		// two lines, always: the text changes with the state and the window must not jump
		container.NewGridWrap(fyne.NewSize(windowWidth-24, 46), u.detail),
		container.NewGridWithColumns(2, u.action, u.settings),
		widget.NewSeparator(),
		form,
		widget.NewSeparator(),
	)
	u.win.SetContent(container.NewPadded(container.NewBorder(top, nil, nil, nil, u.logView)))
	u.win.Resize(fyne.NewSize(windowWidth, 520))
	u.win.SetFixedSize(true)
}

// render puts the state on the window and in the tray.
func (u *ui) render() {
	pal := theme.Color(theme.ColorNameDisabled)
	headline, detail := "Disconnected", "The PPA is not reachable from the internet."
	running := u.running()
	problem := u.configProblem()
	switch {
	case u.busy != "":
		pal = theme.Color(theme.ColorNameWarning)
		headline, detail = u.busy, "Talking to the PPA."
	case u.state == bridge.Connected:
		pal = theme.Color(theme.ColorNamePrimary)
		headline, detail = "Connected", "The PPA is reachable from the internet through the bridge."
	case running:
		pal = theme.Color(theme.ColorNameWarning)
		headline = "Waiting for the PPA"
		detail = fmt.Sprintf("Nothing answers at %s. Plug the PPA in; the bridge connects by itself.", u.cfg.Target)
	case problem != "":
		pal = theme.Color(theme.ColorNameError)
		headline, detail = "Not set up", problem
	}
	u.dot.FillColor = pal
	u.dot.Refresh()
	u.headline.SetText(headline)
	u.detail.SetText(detail)

	if u.cfg.Name != "" {
		u.link.SetText("https://" + u.cfg.Name)
		if parsed, err := url.Parse("https://" + u.cfg.Name); err == nil {
			u.link.SetURL(parsed)
		}
	} else {
		// kept in place, empty: hiding it would move everything below
		u.link.SetText(" ")
		u.link.SetURL(nil)
	}

	if running {
		u.action.SetText("Disconnect")
		u.action.Importance = widget.MediumImportance
		u.action.Enable()
		u.settings.Disable() // the running bridge has its own copy; change it while disconnected
	} else {
		u.action.SetText("Connect")
		u.action.Importance = widget.HighImportance
		if problem != "" || u.busy != "" {
			u.action.Disable()
		} else {
			u.action.Enable()
		}
		if u.busy != "" {
			u.settings.Disable()
		} else {
			u.settings.Enable()
		}
	}
	u.action.Refresh()

	u.rows["PPA"].SetText(u.cfg.Target)
	u.rows["Tunnel address"].SetText(orDash(u.cfg.Address))
	u.rows["Gateway"].SetText(u.cfg.GatewayEndpoint)
	if u.cfg.Sealed() {
		u.rows["Key"].SetText("sealed to the PPA")
	} else {
		u.rows["Key"].SetText("in the file, not protected")
	}
	u.renderLive()

	if u.trayMenu != nil {
		u.trayStatus.Label = headline
		u.trayConnect.Disabled = running || problem != "" || u.busy != ""
		u.trayDisconnect.Disabled = !running
		u.trayMenu.Refresh()
	}
}

// renderLive refreshes what changes by itself: the time in this state and the connection counts.
func (u *ui) renderLive() {
	u.mu.Lock()
	stats, running := u.stats, u.cancel != nil
	u.mu.Unlock()
	text := "-"
	if running && stats != nil {
		text = fmt.Sprintf("%d open, %d since connecting", stats.Active.Load(), stats.Total.Load())
		if u.state == bridge.Connected {
			text += " · up " + time.Since(u.since).Round(time.Second).String()
		}
	}
	u.rows["Connections"].SetText(text)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (u *ui) present() {
	u.win.Show()
	u.win.RequestFocus()
}

// closeWindow: with a tray the window hides and the bridge keeps working; without one the
// window is the only way back to it, so closing it ends the program.
func (u *ui) closeWindow() {
	if u.hasTray {
		u.win.Hide()
		return
	}
	u.quit()
}

func (u *ui) quit() {
	if !u.running() {
		u.app.Quit()
		return
	}
	u.present()
	dialog.ShowConfirm("Quit", "The bridge is working. Quitting takes the PPA off the internet.", func(ok bool) {
		if ok {
			u.stop()
			u.app.Quit()
		}
	}, u.win)
}

func (u *ui) setupTray() {
	desk, ok := u.app.(desktop.App)
	if !ok || !trayAvailable() {
		return
	}
	u.hasTray = true
	u.trayStatus = fyne.NewMenuItem("", nil)
	u.trayStatus.Disabled = true
	u.trayConnect = fyne.NewMenuItem("Connect", u.connect)
	u.trayDisconnect = fyne.NewMenuItem("Disconnect", u.disconnect)
	quit := fyne.NewMenuItem("Quit", u.quit)
	quit.IsQuit = true
	u.trayMenu = fyne.NewMenu(windowTitle,
		u.trayStatus,
		fyne.NewMenuItemSeparator(),
		u.trayConnect,
		u.trayDisconnect,
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Open window", u.present),
		quit,
	)
	desk.SetSystemTrayMenu(u.trayMenu)
	desk.SetSystemTrayIcon(appIcon)
}

// ---- settings ----

func (u *ui) showSettings() {
	public := u.cfg.PublicKey
	if !u.cfg.Sealed() {
		public, _ = bridge.PublicKey(u.cfg.PrivateKey)
	}
	pub := widget.NewEntry()
	pub.SetText(public)
	pub.Disable()
	copyKey := widget.NewButtonWithIcon("", theme.ContentCopyIcon(), func() { u.app.Clipboard().SetContent(public) })

	name := widget.NewEntry()
	name.SetPlaceHolder("yourname.go.ence.do")
	name.SetText(u.cfg.Name)
	address := widget.NewEntry()
	address.SetPlaceHolder("10.255.x.y, from the gateway")
	address.SetText(u.cfg.Address)
	target := widget.NewEntry()
	target.SetText(u.cfg.Target)
	endpoint := widget.NewEntry()
	endpoint.SetText(u.cfg.GatewayEndpoint)
	gwKey := widget.NewEntry()
	gwKey.SetText(u.cfg.GatewayPublicKey)

	// Binding the bridge to the PPA: the key leaves the file and stays sealed to the module.
	moduleURL := widget.NewEntry()
	moduleURL.SetPlaceHolder("https://yourname.ence.do")
	testModule := widget.NewCheck("Test module: do not verify its certificate", nil)
	if m := u.cfg.Module; m != nil {
		moduleURL.SetText(m.URL)
		testModule.SetChecked(m.InsecureTLS)
	} else if strings.HasSuffix(u.cfg.Name, ".go.ence.do") {
		moduleURL.SetText("https://" + strings.TrimSuffix(u.cfg.Name, ".go.ence.do") + ".ence.do")
	}
	var d *dialog.ConfirmDialog
	protectLabel := "Protect the key with the PPA…"
	if u.cfg.Sealed() {
		protectLabel = "Set up again with the PPA…"
	}
	protect := widget.NewButton(protectLabel, func() {
		target := strings.TrimRight(strings.TrimSpace(moduleURL.Text), "/")
		if !strings.HasPrefix(target, "https://") || len(target) < len("https://a.b") {
			dialog.ShowError(errors.New("the module address is https://<name>.ence.do"), u.win)
			return
		}
		insecure := testModule.Checked
		d.Hide()
		u.askPassword("Log in to the PPA to set the bridge up", func(password []byte) { u.protect(target, insecure, password) })
	})

	form := widget.NewForm(
		widget.NewFormItem("Public key", container.NewBorder(nil, nil, nil, copyKey, pub)),
		widget.NewFormItem("Name", name),
		widget.NewFormItem("Tunnel address", address),
		widget.NewFormItem("PPA address", target),
		widget.NewFormItem("Gateway", endpoint),
		widget.NewFormItem("Gateway key", gwKey),
	)
	note := widget.NewLabel("The gateway needs the public key; it assigns the tunnel address.")
	note.Wrapping = fyne.TextWrapWord

	module := container.NewVBox(widget.NewSeparator(), widget.NewForm(widget.NewFormItem("Module", moduleURL)), testModule, protect)
	d = dialog.NewCustomConfirm("Settings", "Save", "Cancel", container.NewVBox(note, form, module), func(save bool) {
		if !save {
			return
		}
		c := *u.cfg
		c.Name = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name.Text)), "https://")
		c.Name = strings.TrimSuffix(c.Name, "/")
		c.Address = strings.TrimSpace(address.Text)
		c.Target = strings.TrimSpace(target.Text)
		c.GatewayEndpoint = strings.TrimSpace(endpoint.Text)
		c.GatewayPublicKey = strings.TrimSpace(gwKey.Text)
		// An empty tunnel address is allowed to be saved: the gateway may not have assigned one yet.
		if c.Address != "" {
			if _, err := netip.ParseAddr(c.Address); err != nil {
				dialog.ShowError(fmt.Errorf("the tunnel address is not an IP address"), u.win)
				return
			}
			if err := c.Validate(); err != nil {
				dialog.ShowError(err, u.win)
				return
			}
		}
		if err := c.Save(u.cfgPath); err != nil {
			dialog.ShowError(err, u.win)
			return
		}
		u.cfg = &c
		u.logf("settings saved")
		u.render()
	}, u.win)
	d.Resize(fyne.NewSize(420, 500))
	d.Show()
}

// passwordDialog asks for the PPA's password. Cancel does nothing: then is not called.
func (u *ui) passwordDialog(title string, then func(password []byte)) {
	u.present()
	entry := widget.NewPasswordEntry()
	d := dialog.NewForm(title, "Log in", "Cancel", []*widget.FormItem{widget.NewFormItem("Password", entry)}, func(ok bool) {
		if !ok || entry.Text == "" {
			return
		}
		password := []byte(entry.Text)
		entry.SetText("")
		then(password)
	}, u.win)
	d.Resize(fyne.NewSize(380, 160))
	d.Show()
	u.win.Canvas().Focus(entry)
}
