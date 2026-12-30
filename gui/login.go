package main

// Logging in to the PPA, by hem-ssh-agent's rule: with a phone paired the phone is asked, and the
// wait offers Use password; without one the password is asked for at once.

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"image/color"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/encedo/encedo-bridge/ppa"
)

// loginTimeout: one action with the PPA, with the phone asked twice (a key made, then used) and
// the password typed.
const loginTimeout = 6 * time.Minute

// errCancelled: the person pressed Cancel.
var errCancelled = errors.New("cancelled")

// login is one action's way to log in to m. Its token method is a ppa.Login, called off the
// window's goroutine.
type login struct {
	u        *ui
	m        ppa.Module
	title    string    // of the password dialog
	phone    ppa.Login // nil: the password
	phones   string    // the paired phones by name
	password []byte
}

func (u *ui) newLogin(ctx context.Context, m ppa.Module, title, note string) *login {
	l := &login{u: u, m: m, title: title}
	// A PPA that does not tell about its phones without a login counts as one without a phone.
	if phones, err := ppa.PairedPhones(ctx, m); err == nil && len(phones) > 0 {
		l.phone, l.phones = ppa.Phone(m, note), strings.Join(phones, ", ")
	}
	return l
}

func (l *login) close() {
	wipe(l.password)
	l.password, l.phone = nil, nil
}

func (l *login) token(ctx context.Context, scope string) (string, error) {
	if l.phone != nil {
		token, usePassword, err := l.byPhone(ctx, scope)
		if !usePassword {
			return token, err
		}
		l.phone = nil // the password from here on
	}
	if l.password == nil {
		typed := make(chan []byte, 1)
		l.u.do(func() {
			l.u.askPassword(l.title, func(p []byte) { typed <- p }, func() { typed <- nil })
		})
		select {
		case p := <-typed:
			if p == nil {
				return "", errCancelled
			}
			l.password = p
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return ppa.Password(l.m, l.password)(ctx, scope)
}

// byPhone asks the phone, with the wait shown. usePassword: the person chose the password instead.
func (l *login) byPhone(ctx context.Context, scope string) (token string, usePassword bool, err error) {
	ask, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	start := time.Now()
	go func() {
		token, err = l.phone(ask, scope)
		close(done)
	}()
	// A token from an earlier approval comes at once: nothing to show then.
	select {
	case <-done:
		return token, false, err
	case <-time.After(100 * time.Millisecond):
	}
	var chosen atomic.Bool
	var hide func()
	l.u.do(func() {
		l.u.logf("asked the phone: %s", l.phones)
		hide = l.u.waitPhone(l.phones, cancel, func() { chosen.Store(true); cancel() })
	})
	<-done
	l.u.do(hide)
	if err == nil {
		l.u.do(func() { l.u.logf("approved on the phone after %d s", int(time.Since(start).Seconds())) })
	}
	if err == nil || ask.Err() == nil || ctx.Err() != nil {
		return token, false, err
	}
	return "", chosen.Load(), errCancelled
}

// phoneNote is shown with the request on the phone: which computer asks, and for which name.
func phoneNote(name string) string {
	n := "Encedo Bridge: " + name
	if h, err := os.Hostname(); err == nil && h != "" {
		n += ", " + strings.Split(h, ".")[0]
	}
	if len(n) > 128 { // the most the module takes
		n = strings.ToValidUTF8(n[:128], "")
	}
	return n
}

// phoneDialog is the wait for the phone: the time left, Use password and Cancel. The func it
// returns closes it. Both run on the window's goroutine.
func (u *ui) phoneDialog(phones string, cancel, usePassword func()) func() {
	u.present()
	was := u.busy
	u.busy = "Waiting for the phone"
	u.render()
	until := time.Now().Add(ppa.PhoneTimeout)
	left := widget.NewLabel("")
	left.Alignment = fyne.TextAlignCenter
	tick := func() {
		d := max(int(time.Until(until).Round(time.Second).Seconds()), 0)
		left.SetText(fmt.Sprintf("%d:%02d left", d/60, d%60))
	}
	tick()
	which := widget.NewLabel(phones)
	which.Alignment = fyne.TextAlignCenter
	which.Truncation = fyne.TextTruncateEllipsis
	left.Importance = widget.LowImportance
	pop := u.modal(theme.NewPrimaryThemedResource(phoneIcon), "Approve on your phone",
		[]fyne.CanvasObject{which, left},
		widget.NewButton("Cancel", cancel), widget.NewButton("Use password", usePassword))
	pop.Show()
	stop := make(chan struct{})
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				u.do(tick)
			}
		}
	}()
	return func() {
		close(stop)
		pop.Hide()
		u.busy = was
		u.render()
	}
}

//go:embed phone.svg
var phoneSVG []byte

var phoneIcon = fyne.NewStaticResource("phone.svg", phoneSVG)

// The inside of a dialog: its width, and the margin between its edge and what it holds.
const (
	modalWidth  = 300
	modalMargin = 20
)

// modal is the look every login dialog shares: an icon, a title, what it says, and its buttons
// side by side over the whole width.
func (u *ui) modal(icon fyne.Resource, title string, body []fyne.CanvasObject, buttons ...fyne.CanvasObject) *widget.PopUp {
	wide := canvas.NewRectangle(color.Transparent)
	wide.SetMinSize(fyne.NewSize(modalWidth, 0))
	picture := canvas.NewImageFromResource(icon)
	picture.FillMode = canvas.ImageFillContain
	picture.SetMinSize(fyne.NewSquareSize(40))
	gap := canvas.NewRectangle(color.Transparent)
	gap.SetMinSize(fyne.NewSize(0, 8))
	rows := append([]fyne.CanvasObject{wide, picture, centred(heading(title))}, body...)
	rows = append(rows, gap, container.NewGridWithColumns(len(buttons), buttons...))
	return widget.NewModalPopUp(container.New(
		layout.NewCustomPaddedLayout(modalMargin, modalMargin, modalMargin, modalMargin),
		container.NewVBox(rows...)), u.win.Canvas())
}

func centred(l *widget.Label) *widget.Label {
	l.Alignment = fyne.TextAlignCenter
	return l
}

// passwordDialog asks for the PPA's password: then gets it, or cancelled runs. why says what for.
func (u *ui) passwordDialog(why string, then func(password []byte), cancelled func()) {
	u.present()
	entry := widget.NewPasswordEntry()
	var pop *widget.PopUp
	ok := primary("Log in", func() {
		if entry.Text == "" {
			return
		}
		password := []byte(entry.Text)
		entry.SetText("")
		pop.Hide()
		then(password)
	})
	ok.Disable()
	entry.OnChanged = func(t string) { enable(ok, t != "") }
	entry.OnSubmitted = func(string) { ok.OnTapped() }
	cancel := widget.NewButton("Cancel", func() {
		entry.SetText("")
		pop.Hide()
		cancelled()
	})
	pop = u.modal(theme.NewPrimaryThemedResource(theme.LoginIcon()), "PPA password",
		[]fyne.CanvasObject{centred(muted(why)), entry}, cancel, ok)
	pop.Show()
	u.win.Canvas().Focus(entry)
}
