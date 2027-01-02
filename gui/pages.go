package main

// The window and the tray menu, by hem-ssh-agent's model. The tray menu says the state, offers the
// one action it calls for, Open window and Quit. The window has one size and shows one page at a
// time, each with one job: Status, Set up, Replace (the PPA has a bridge already), Settings,
// Access, Advanced and Log.
//
// The pages are drawn again from the state on every change (render); the fields a person types
// into are made once and kept, so a redraw never loses what was typed.

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"net/url"
	"runtime"
	"strings"
	"syscall"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	hem "github.com/encedo/hem-sdk-go"

	"github.com/encedo/encedo-bridge/bridge"
	"github.com/encedo/encedo-bridge/ppa"
)

const winW, winH = 460, 520

// margin: between the window's edge and its content (on top of the window's own padding).
const margin = 12

type page int

const (
	pageStatus page = iota
	pageSetup
	pageReplace
	pageSettings
	pageAdvanced
	pageErase
	pageAccess
	pageLog
)

// pages is what the window shows and what is typed into it.
type pages struct {
	page page
	// problem is what went wrong last, in words, on the page; message is a short word in the
	// footer ("Saved."). Both go when the page changes.
	problem, message string

	addr      *widget.Entry  // Set up: the PPA's address
	gateway   *widget.Entry  // Set up: the gateway, Encedo's unless changed
	look      *widget.Select // Settings: Appearance
	http      *widget.Check  // Settings: pass on plain HTTP too
	atLogin   *widget.Check  // Settings: start at login (macOS)
	updateBox *widget.Check  // Settings: look for new versions

	accessPages // Access (access.go)

	old  []ppa.BridgeKey // Replace: the bridges the PPA has already
	live *widget.Label   // Status: what changes every second

	desk      desktop.App
	menu      *fyne.Menu
	trayShown fyne.Resource
}

// build makes the window. With a tray it is hidden, not closed.
func (u *ui) build() {
	u.win = u.app.NewWindow(windowTitle)
	u.addr = widget.NewEntry()
	u.addr.SetPlaceHolder("yourname.ence.do")
	u.addr.OnSubmitted = func(string) { u.onSetup() }
	u.gateway = widget.NewEntry()
	u.gateway.OnSubmitted = func(string) { u.onSetup() }
	// OnChanged only after SetSelected, which calls it: a theme set on a window not shown yet
	// crashes Fyne.
	u.look = widget.NewSelect(themeLabels, nil)
	u.look.SetSelected(themeLabel(u.app.Preferences().StringWithFallback(prefTheme, "auto")))
	u.look.OnChanged = func(label string) {
		name := themeName(label)
		u.app.Preferences().SetString(prefTheme, name)
		u.lookSet = true
		if th, err := themeFor(name); err == nil {
			u.app.Settings().SetTheme(th)
		}
	}
	u.http = widget.NewCheck("", nil)
	u.atLogin = widget.NewCheck("", nil)
	u.updateBox = widget.NewCheck("", nil)
	u.buildAccess()
	u.win.SetFixedSize(true)
	u.win.Resize(fyne.NewSize(winW, winH))
	u.win.SetCloseIntercept(u.closeWindow)
	u.render()
}

// present shows the window, at the page it was on.
func (u *ui) present() {
	first := u.win == nil
	if first {
		u.build()
	}
	u.win.Show()
	if first {
		u.centre()
	}
	u.win.RequestFocus()
}

// centre puts the window in the middle of the screen, once it is shown. With the display asleep or
// none connected (a computer left on for the bridge) the toolkit finds no monitor and panics: the
// window then stays where the system put it. Asked for before Show, that panic would end the start.
func (u *ui) centre() {
	defer func() {
		if r := recover(); r != nil {
			u.logf("the window is not centred: no display")
		}
	}()
	u.win.CenterOnScreen()
}

func (u *ui) open(p page) {
	u.present()
	u.go2(p)
}

// go2 switches the page and draws it.
func (u *ui) go2(p page) {
	if u.win == nil {
		return
	}
	switch p {
	case pageSetup:
		if u.page != pageReplace {
			u.addr.SetText(host(u.moduleURL()))
			u.gateway.SetText(host(u.cfg.GatewayAPI))
		}
	case pageSettings:
		u.http.SetChecked(u.cfg.ForwardsHTTP())
		u.atLogin.SetChecked(autostartOn())
		u.updateBox.SetChecked(u.wantsUpdates())
	}
	leaving := u.page == pageAccess && p != pageAccess
	u.page, u.problem, u.message = p, "", ""
	u.win.Canvas().Unfocus() // what had the focus is kept for the next time: without its ring
	if leaving {
		u.leaveAccess()
	}
	u.render()
	if p == pageSetup {
		u.win.Canvas().Focus(u.addr)
	}
}

// moduleURL is the PPA's own address, as far as the configuration tells.
func (u *ui) moduleURL() string {
	switch {
	case u.cfg.Module != nil:
		return u.cfg.Module.URL
	case strings.HasSuffix(u.cfg.Name, ".go.ence.do"):
		return "https://" + strings.TrimSuffix(u.cfg.Name, ".go.ence.do") + ".ence.do"
	}
	return ""
}

func host(url string) string {
	return strings.TrimSuffix(strings.TrimPrefix(url, "https://"), "/")
}

// ---- the state in words ----

// view is the state as the window and the tray menu show it, and the one action it calls for.
type view struct {
	headline, detail string
	icon             fyne.Resource
	action           string // "" when there is nothing to do
	act              func()
}

func (u *ui) view() view {
	warning := theme.NewWarningThemedResource(theme.WarningIcon())
	switch {
	case u.busy != "":
		return view{u.busy, "", theme.NewPrimaryThemedResource(theme.HistoryIcon()), "", nil}
	case u.running() && u.state == bridge.Connected:
		return view{"Connected", "The PPA is reachable from the internet.", theme.NewSuccessThemedResource(theme.ConfirmIcon()), "Disconnect", u.disconnect}
	case u.running():
		return view{"Waiting for the PPA", "Plug the PPA in; the bridge connects by itself.", theme.NewPrimaryThemedResource(theme.HistoryIcon()), "Disconnect", u.disconnect}
	case u.cfg.Sealed() && u.cfg.Address == "":
		return view{"Not registered", "The gateway does not know this bridge yet.", warning, "Register", u.register}
	case u.cfg.Validate() != nil:
		return view{"Not set up", "Set the bridge up with your PPA to reach it from the internet.", warning, "Set up...", func() { u.open(pageSetup) }}
	}
	return view{"Disconnected", "The PPA is not reachable from the internet.", warning, "Connect", u.connect}
}

// noRouteHelp: macOS answers "no route to host" at once when it keeps an application from the
// local network, and the same for a PPA that is not there; both are named.
const noRouteHelp = "Cannot reach the PPA. Check that it is plugged in, and that Local Network is on for Encedo Bridge (System Settings > Privacy & Security)."

// humanError says what happened in words; the log has the error itself.
func humanError(err error) string {
	var he *hem.HemError
	switch {
	case errors.Is(err, errCancelled):
		return "Cancelled."
	case errors.Is(err, ppa.ErrRefused):
		return "Refused on the phone."
	case errors.Is(err, ppa.ErrNoAnswer):
		return "No answer from the phone."
	case errors.Is(err, ppa.ErrGone):
		return "The PPA does not answer any more. Plug it in and connect again."
	case errors.Is(err, ppa.ErrRestarted):
		return "The PPA restarted. Connect again."
	case errors.As(err, &he):
		switch {
		case he.Status == 401:
			return "Wrong password. Check it and try again."
		case he.Code == "network" && runtime.GOOS == "darwin" && errors.Is(he, syscall.EHOSTUNREACH):
			return noRouteHelp
		case he.Code == "network" || he.Code == "timeout" || he.Code == "aborted":
			return "No answer. Check that the PPA is plugged in, its address, and the internet connection."
		}
		return "The PPA refused the request. The log has the details."
	}
	s := err.Error()
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// failed says on the page and in the log that what did not happen, and why. A window that is
// hidden says it at the tray icon.
func (u *ui) failed(what string, err error) {
	u.logf("%s: %v", what, err)
	if errors.Is(err, errCancelled) {
		u.problem = ""
		u.message = "Cancelled."
	} else {
		u.problem = humanError(err)
	}
	u.render()
}

// notify says something at the tray icon (macOS) or as the system's notification.
func (u *ui) notify(title, body string) {
	if u.desk != nil && showBubble(title, body, 8) {
		return
	}
	u.app.SendNotification(fyne.NewNotification(windowTitle+": "+title, body))
}

// ---- drawing ----

// render puts the state on the window and in the tray.
func (u *ui) render() {
	u.renderTray()
	if u.win == nil {
		return
	}
	title, c := "", fyne.CanvasObject(nil)
	u.live = nil
	switch u.page {
	case pageSetup:
		title, c = "Set up", u.setupPage()
	case pageReplace:
		title, c = "Set up", u.replacePage()
	case pageSettings:
		title, c = "Settings", u.settingsPage()
	case pageAdvanced:
		title, c = "Advanced", u.advancedPage()
	case pageErase:
		title, c = "Erase", u.erasePage()
	case pageAccess:
		title, c = "Access", u.accessPage()
	case pageLog:
		title, c = "Log", u.logPage()
	default:
		c = u.statusPage()
	}
	if title != "" {
		title = " - " + title
	}
	u.win.SetTitle(windowTitle + title)
	u.win.SetContent(container.New(layout.NewCustomPaddedLayout(margin, margin, margin, margin), c))
}

func (u *ui) statusPage() fyne.CanvasObject {
	v := u.view()
	body := vbox(container.NewBorder(nil, nil, widget.NewIcon(v.icon), nil, heading(v.headline)))
	if v.detail != "" {
		body.Add(muted(v.detail))
	}
	if l := u.newerLink(fyne.TextAlignLeading); l != nil {
		body.Add(l)
	}
	if u.problem != "" {
		body.Add(danger(u.problem))
	}
	if u.cfg.Name != "" {
		address := widget.NewHyperlink(u.cfg.Name, nil)
		if parsed, err := url.Parse("https://" + u.cfg.Name); err == nil {
			address.SetURL(parsed)
		}
		copyIt := widget.NewButtonWithIcon("", theme.ContentCopyIcon(), func() {
			u.app.Clipboard().SetContent("https://" + u.cfg.Name)
			u.message = "Copied."
			u.render()
		})
		rows := [][2]fyne.CanvasObject{
			{bold("Address"), container.NewBorder(nil, nil, nil, copyIt, address)},
			{bold("PPA"), widget.NewLabel(u.ppaName())},
		}
		if u.running() {
			u.live = widget.NewLabel("")
			rows = append(rows, [2]fyne.CanvasObject{bold("Connections"), u.live})
			u.renderLive()
		}
		body.Add(widget.NewCard("", "", form(rows...)))
	}
	if !u.cfg.Sealed() && u.cfg.Validate() == nil {
		body.Add(muted("The bridge's key is in the configuration file, not protected. Set the bridge up again to seal it to the PPA."))
	}
	settings := widget.NewButtonWithIcon("", theme.SettingsIcon(), func() { u.go2(pageSettings) })
	enable(settings, u.busy == "")
	about := widget.NewButtonWithIcon("", theme.InfoIcon(), u.about)
	bs := []fyne.CanvasObject{widget.NewButton("Close", u.closeWindow)}
	if v.action != "" {
		bs = append(bs, primary(v.action, v.act))
	}
	// Icons on the left, buttons on the right.
	return frame(container.NewVScroll(body), container.NewBorder(nil, nil, container.NewHBox(settings, about), nil, u.buttons(bs...)))
}

func (u *ui) ppaName() string {
	if u.cfg.Module != nil {
		return host(u.cfg.Module.URL)
	}
	return u.cfg.Target
}

// renderLive refreshes what changes by itself: the connection counts and the time.
func (u *ui) renderLive() {
	if u.live == nil {
		return
	}
	u.mu.Lock()
	stats := u.stats
	u.mu.Unlock()
	if stats == nil {
		return
	}
	text := fmt.Sprintf("%d open, %d in all", stats.Active.Load(), stats.Total.Load())
	if u.state == bridge.Connected {
		text += ", up " + upFor(time.Since(u.since))
	}
	u.live.SetText(text)
}

// upFor: 45s, 12m, 3h 5m, 2d 4h.
func upFor(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}

// ---- Set up ----

func (u *ui) setupPage() fyne.CanvasObject {
	body := vbox(heading("Where is your PPA?"),
		muted("The PPA plugged into this computer, as in Encedo Manager."),
		form(field("PPA address", u.addr, ""), field("Gateway", u.gateway, "")),
		muted("Next, log in to the PPA: on the phone it asks twice, to make the bridge's key and to use it. The key stays sealed to the PPA. Bridge mode must be on in the PPA."))
	if u.busy != "" {
		body.Add(muted(u.busy + "..."))
	}
	if u.problem != "" {
		body.Add(danger(u.problem))
	}
	next := primary("Continue", u.onSetup)
	enable(next, u.busy == "")
	enable(u.addr, u.busy == "")
	enable(u.gateway, u.busy == "")
	cancel := widget.NewButton("Cancel", func() { u.go2(pageStatus) })
	enable(cancel, u.busy == "")
	return frame(container.NewVScroll(body), u.buttons(cancel, next))
}

// setupURL is the address typed, or "" when it is not one.
func (u *ui) setupURL() string { return httpsURL(u.addr.Text) }

func (u *ui) gatewayURL() string { return httpsURL(u.gateway.Text) }

func httpsURL(typed string) string {
	a := strings.TrimRight(strings.TrimSpace(typed), "/")
	if !strings.Contains(a, "://") {
		a = "https://" + a
	}
	if p, err := url.Parse(a); err != nil || p.Scheme != "https" || p.Hostname() == "" || p.Path != "" {
		return ""
	}
	return a
}

// insecureTLS: the PPA at url is a test one, whose certificate the configuration says not to verify.
// Only the file or the command line (setup -insecure-tls) says so.
func (u *ui) insecureTLS(url string) bool {
	return u.cfg.Module != nil && u.cfg.Module.InsecureTLS && u.cfg.Module.URL == url
}

// onSetup looks at the PPA first: when a bridge made a key in it already, the person decides.
func (u *ui) onSetup() {
	if u.busy != "" || u.running() {
		return
	}
	target := u.setupURL()
	insecure := u.insecureTLS(target)
	u.problem = ""
	if target == "" {
		u.problem = "The PPA's address is <name>.ence.do."
		u.render()
		return
	}
	if u.gatewayURL() == "" {
		u.problem = "The gateway's address is host:port, as in " + host(bridge.DefaultGatewayAPI) + "."
		u.render()
		return
	}
	u.setBusy("Looking for the PPA")
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		old, err := ppa.BridgeKeys(ctx, u.dial(target, insecure))
		u.do(func() {
			u.setBusy("")
			var he *hem.HemError
			switch {
			case err != nil && !(errors.As(err, &he) && he.Status != 0):
				u.failed("not set up", err)
			case len(old) > 0: // a PPA that does not tell without a login (an HTTP status) goes on
				u.old = old
				u.go2(pageReplace)
			default:
				u.protect(target, insecure)
			}
		})
	}()
}

func (u *ui) replacePage() fyne.CanvasObject {
	keys := container.NewVBox()
	for _, k := range u.old {
		l := widget.NewLabel(fmt.Sprintf("%s, made %s", k.Label, k.Created.Format("2006-01-02 15:04")))
		l.Truncation = fyne.TextTruncateEllipsis
		keys.Add(l)
	}
	body := vbox(heading("This PPA already has a bridge"),
		muted("On this computer or on another one:"),
		widget.NewCard("", "", keys),
		wrapped(widget.NewLabel("The PPA's name leads to one bridge only. The new bridge is to replace the old one, which then no longer makes the PPA reachable.")),
		muted("To move a bridge to another computer, copy its configuration file instead."))
	next := widget.NewButton("Replace", func() {
		if t := u.setupURL(); t != "" {
			u.protect(t, u.insecureTLS(t))
		}
	})
	return frame(container.NewVScroll(body), u.buttons(widget.NewButton("Cancel", func() { u.go2(pageStatus) }), next))
}

// ---- Settings ----

func (u *ui) settingsPage() fyne.CanvasObject {
	where := "not set up"
	if u.cfg.Module != nil {
		where = host(u.cfg.Module.URL)
	}
	rows := [][2]fyne.CanvasObject{
		field("PPA", widget.NewLabel(where), "For another PPA, set the bridge up again."),
		field("Appearance", u.look, ""),
		field("Forward HTTP", u.http, "Port 80 too. It is not encrypted; HTTPS always works."),
	}
	enable(u.http, u.cfg.Module != nil || u.cfg.Address != "") // it is kept in the bridge's file
	if autostartSupported {
		rows = append(rows, field("Start at login", u.atLogin, "In the menu bar. It connects once you log in to the PPA."))
	}
	rows = append(rows, field("New versions", u.updateBox, "Asks GitHub once a day; it sees this IP address."))
	again := widget.NewButton("Set up again...", func() { u.go2(pageSetup) })
	advanced := widget.NewButton("Advanced...", func() { u.go2(pageAdvanced) })
	access := widget.NewButton("Access...", u.openAccess)
	cancel := widget.NewButton("Cancel", func() { u.go2(pageStatus) })
	save := primary("Save", u.onSaveSettings)
	showLog := widget.NewButton("Show log", func() { u.go2(pageLog) })
	idle := u.busy == ""
	enable(again, idle && !u.running())
	registered := u.cfg.Sealed() && u.cfg.Address != ""
	enable(access, idle && registered)
	for _, b := range []disabler{advanced, showLog, cancel, save} {
		enable(b, idle)
	}
	body := vbox(form(rows...), gap(theme.Padding()*3),
		container.NewHBox(again, access, advanced, showLog))
	if !idle {
		body.Add(muted(u.busy + "..."))
	} else if u.running() {
		body.Add(muted("Disconnect to set the bridge up again."))
	} else if !registered {
		body.Add(muted("Access... opens once the bridge is set up and registered."))
	}
	if u.problem != "" {
		body.Add(danger(u.problem))
	}
	return frame(container.NewVScroll(body), u.buttons(cancel, save))
}

func (u *ui) onSaveSettings() {
	u.problem, u.message = "", "Nothing changed."
	if u.lookSet { // kept when it was chosen; Save only confirms it
		u.lookSet, u.message = false, "Saved."
	}
	if u.updateBox.Checked != u.wantsUpdates() {
		u.setUpdates(u.updateBox.Checked)
		u.message = "Saved."
	}
	if u.http.Checked != u.cfg.ForwardsHTTP() {
		cfg := *u.cfg
		cfg.ForwardHTTP(u.http.Checked)
		if err := cfg.Save(u.cfgPath); err != nil {
			u.message = ""
			u.failed("HTTP forwarding not changed", err)
			return
		}
		u.cfg, u.message = &cfg, "Saved."
		u.logf("ports passed on: %v", cfg.Ports)
		if u.running() {
			u.message = "Saved, from the next Connect."
		}
	}
	if u.atLogin.Checked != autostartOn() {
		if err := setAutostart(u.atLogin.Checked); err != nil {
			u.message = ""
			u.failed("start at login not changed", err)
			return
		}
		if u.message == "Nothing changed." {
			u.message = "Saved."
		}
	}
	u.render()
}

// ---- Advanced ----

// advancedPage shows the configuration; nothing is changed here. The setup sets all of it.
func (u *ui) advancedPage() fyne.CanvasObject {
	back := widget.NewButton("Back", func() { u.go2(pageSettings) })
	if u.cfg.Module == nil && u.cfg.Address == "" {
		return frame(vbox(heading("Not set up"), muted("The bridge's key, name and gateway are shown here once it is set up with your PPA.")), u.buttons(back))
	}
	key := u.cfg.PublicKey
	if !u.cfg.Sealed() {
		key, _ = bridge.PublicKey(u.cfg.PrivateKey)
	}
	value := func(s string) *widget.Label {
		if s == "" {
			s = "-"
		}
		l := widget.NewLabel(s)
		l.Truncation = fyne.TextTruncateEllipsis
		return l
	}
	copied := func(s string) fyne.CanvasObject {
		return container.NewBorder(nil, nil, nil, widget.NewButtonWithIcon("", theme.ContentCopyIcon(), func() {
			u.app.Clipboard().SetContent(s)
			u.message = "Copied."
			u.render()
		}), value(s))
	}
	row := func(label string, o fyne.CanvasObject) [2]fyne.CanvasObject {
		return [2]fyne.CanvasObject{bold(label), o}
	}
	rows := [][2]fyne.CanvasObject{
		row("My key", copied(key)),
		row("Name", value(u.cfg.Name)),
		row("Tunnel address", value(u.cfg.Address)),
		row("PPA over USB", value(u.cfg.Target)),
		row("Gateway", value(u.cfg.GatewayEndpoint)),
		row("Gateway key", copied(u.cfg.GatewayPublicKey)),
	}
	if u.cfg.Module != nil && u.cfg.Module.InsecureTLS {
		rows = append(rows, row("Test PPA", value("certificate not verified")))
	}
	body := vbox(muted("Set by the setup. To look at, not to change."), form(rows...))
	erase := destructive("Erase...", func() { u.go2(pageErase) })
	enable(erase, u.busy == "")
	return frame(container.NewVScroll(body), u.buttons(erase, back))
}

// erasePage says what Erase does before it is done.
func (u *ui) erasePage() fyne.CanvasObject {
	body := vbox(container.NewBorder(nil, nil, widget.NewIcon(theme.NewErrorThemedResource(theme.WarningIcon())), nil, heading("Erase this bridge?")))
	if u.cfg.Sealed() {
		body.Add(wrapped(widget.NewLabel("The bridge's key is deleted from the PPA, and this program starts as new. Next, log in to the PPA to allow it.")))
		body.Add(wrapped(widget.NewLabel("The PPA is off the internet until you set the bridge up again. Copies of the configuration file stop working too.")))
	} else {
		body.Add(wrapped(widget.NewLabel("The configuration is deleted, and this program starts as new.")))
	}
	body.Add(bold("This cannot be undone."))
	next := destructive("Erase", u.erase)
	return frame(container.NewVScroll(body), u.buttons(widget.NewButton("Cancel", func() { u.go2(pageAdvanced) }), next))
}

// ---- Log ----

func (u *ui) logPage() fyne.CanvasObject {
	text := widget.NewLabelWithStyle(strings.Join(u.lines, "\n"), fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	text.Wrapping = fyne.TextWrapBreak
	text.SizeName = theme.SizeNameCaptionText
	view := container.NewVScroll(text)
	view.ScrollToBottom()
	return frame(view, u.buttons(widget.NewButton("Copy", func() {
		u.app.Clipboard().SetContent(strings.Join(u.lines, "\n"))
		u.message = "Copied."
		u.render()
	}), widget.NewButton("Back", func() { u.go2(pageSettings) })))
}

// ---- closing ----

// closeWindow: with a tray the window hides and the bridge keeps working; without one the
// window is the only way back to it, so closing it ends the program.
func (u *ui) closeWindow() {
	if u.hasTray {
		u.win.Hide()
		if u.busy == "" {
			u.go2(pageStatus)
		}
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
	var pop *widget.PopUp
	pop = u.modal(theme.NewPrimaryThemedResource(theme.LogoutIcon()), "Quit Encedo Bridge?",
		[]fyne.CanvasObject{centred(wrapped(widget.NewLabel("The bridge is working. Quitting takes the PPA off the internet.")))},
		widget.NewButton("Cancel", func() { pop.Hide() }),
		primary("Quit", func() {
			pop.Hide()
			u.stop()
			u.app.Quit()
		}))
	pop.Show()
}

// ---- the tray ----

func (u *ui) setupTray() {
	desk, ok := u.app.(desktop.App)
	if !ok || !trayAvailable() {
		return
	}
	u.hasTray = true
	u.desk = desk
	bubbleClick = func() { u.open(pageStatus) }
}

func (u *ui) renderTray() {
	if u.desk == nil {
		return
	}
	if i := trayIcon(u.running() && u.state == bridge.Connected); i != u.trayShown {
		u.trayShown = i
		u.desk.SetSystemTrayIcon(i)
	}
	if u.menu == nil {
		u.menu = fyne.NewMenu(windowTitle)
	}
	u.menu.Items = u.menuItems()
	u.desk.SetSystemTrayMenu(u.menu)
}

// menuItems: the state, the one action that follows it, the window, Quit.
func (u *ui) menuItems() []*fyne.MenuItem {
	v := u.view()
	state := fyne.NewMenuItem(v.headline, nil)
	state.Disabled = true
	items := []*fyne.MenuItem{state, fyne.NewMenuItemSeparator()}
	if v.action != "" {
		items = append(items, fyne.NewMenuItem(v.action, v.act))
	}
	// Fyne adds Quit only to the first tray menu it renders: so here, every time.
	quit := fyne.NewMenuItem("Quit", u.quit)
	quit.IsQuit = true
	return append(items, fyne.NewMenuItem("Open window", func() { u.open(pageStatus) }), fyne.NewMenuItemSeparator(), quit)
}

// ---- pieces of a page ----

// frame: a page - its content on top, its buttons at the bottom.
func frame(body, footer fyne.CanvasObject) fyne.CanvasObject {
	return container.NewBorder(nil, vbox(widget.NewSeparator(), gap(margin-theme.Padding()), footer), nil, nil, body)
}

// buttons: the page's footer - the buttons on the right, the main one last, the message on the left.
func (u *ui) buttons(bs ...fyne.CanvasObject) fyne.CanvasObject {
	l := widget.NewLabel(u.message)
	l.Truncation = fyne.TextTruncateEllipsis
	return container.NewBorder(nil, nil, nil, container.NewHBox(bs...), l)
}

func heading(s string) *widget.Label {
	l := bold(s)
	l.SizeName = theme.SizeNameSubHeadingText
	return wrapped(l)
}

func bold(s string) *widget.Label {
	return widget.NewLabelWithStyle(s, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
}

func wrapped(l *widget.Label) *widget.Label {
	l.Wrapping = fyne.TextWrapWord
	return l
}

func muted(s string) *widget.Label {
	l := wrapped(widget.NewLabel(s))
	l.Importance = widget.LowImportance
	return l
}

// hint: what an input is for, small under it, as in hem-ssh-agent.
func hint(s string) *widget.Label {
	l := muted(s)
	l.SizeName = theme.SizeNameCaptionText
	return l
}

func danger(s string) *widget.Label {
	l := wrapped(widget.NewLabel(s))
	l.Importance = widget.DangerImportance
	return l
}

func primary(s string, f func()) *widget.Button {
	b := widget.NewButton(s, f)
	b.Importance = widget.HighImportance
	return b
}

// destructive is the button of what cannot be undone.
func destructive(s string, f func()) *widget.Button {
	b := widget.NewButton(s, f)
	b.Importance = widget.DangerImportance
	return b
}

// form: fields with their labels on the left, aligned left (widget.Form aligns them right).
func form(fields ...[2]fyne.CanvasObject) fyne.CanvasObject {
	var objs []fyne.CanvasObject
	for _, f := range fields {
		objs = append(objs, f[0], f[1])
	}
	return container.New(layout.NewFormLayout(), objs...)
}

// field: a label (at the top of its row) and an input with an optional hint under it.
func field(label string, in fyne.CanvasObject, about string) [2]fyne.CanvasObject {
	l := container.NewVBox(bold(label))
	if about == "" {
		return [2]fyne.CanvasObject{l, container.New(layout.NewCustomPaddedVBoxLayout(0), in, gap(theme.Padding()*2))}
	}
	return [2]fyne.CanvasObject{l, container.New(layout.NewCustomPaddedVBoxLayout(-theme.Padding()*2), in, hint(about))}
}

// gap: empty vertical space.
func gap(h float32) fyne.CanvasObject {
	r := canvas.NewRectangle(color.Transparent)
	r.SetMinSize(fyne.NewSize(0, h))
	return r
}

func vbox(objs ...fyne.CanvasObject) *fyne.Container { return container.NewVBox(objs...) }

type disabler interface {
	Enable()
	Disable()
}

func enable(w disabler, on bool) {
	if on {
		w.Enable()
	} else {
		w.Disable()
	}
}
