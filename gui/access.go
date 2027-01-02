package main

// The Access page: who can reach the PPA from the internet. The gateway keeps the lists. The page opens
// with the copy in the configuration, which takes no login and no request; Save reads the gateway's
// lists first, so that a change made there meanwhile (its administrator can make one) is not lost
// without a word.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/encedo/encedo-bridge/ppa"
)

const (
	everyone  = "Everyone"
	onlyThese = "Only these addresses"
)

type accessPages struct {
	who         *widget.RadioGroup
	allow, deny *widget.Entry
	read        ppa.Access  // what the fields were filled from
	readAt      time.Time   // when the gateway said so
	theirs      *ppa.Access // what the gateway has instead, found out by Save
	invalid     bool        // problem is about what is typed: Save waits until it is put right

	accessProblem *widget.Label
	accessSave    *widget.Button
}

func (u *ui) buildAccess() {
	u.allow, u.deny = widget.NewMultiLineEntry(), widget.NewMultiLineEntry()
	u.allow.SetMinRowsVisible(4)
	u.deny.SetMinRowsVisible(3)
	u.who = widget.NewRadioGroup([]string{everyone, onlyThese}, nil)
	u.who.Required = true
	u.who.OnChanged = func(string) {
		u.win.Canvas().Unfocus() // or the ring around it stays, also when the other one is chosen
		u.recheckAccess()
		u.render()
	}
	u.allow.OnChanged = func(string) { u.recheckAccess() }
	u.deny.OnChanged = func(string) { u.recheckAccess() }
}

func (u *ui) fillAccess(a ppa.Access, at time.Time) {
	u.read, u.readAt, u.theirs, u.invalid, u.problem = a, at, nil, false, ""
	u.allow.SetText(strings.Join(ppa.Addresses(a.Allow), "\n"))
	u.deny.SetText(strings.Join(ppa.Addresses(a.Deny), "\n"))
	u.who.SetSelected(everyone)
	if len(a.Allow) > 0 {
		u.who.SetSelected(onlyThese)
	}
}

// openAccess shows the page, with the lists from the configuration or, the first time, the gateway.
func (u *ui) openAccess() {
	if a, at, ok := ppa.KnownAccess(u.cfg); ok {
		u.go2(pageAccess)
		u.fillAccess(a, at)
		u.render()
		return
	}
	u.loadAccess()
}

// loadAccess reads the lists from the gateway, and shows them when the person is still there.
func (u *ui) loadAccess() {
	from := u.page
	u.withGateway("Reading the access lists", "access lists not read", func(do gatewayCall) error {
		a, err := do(nil)
		if err != nil {
			return err
		}
		u.do(func() {
			if u.page == from {
				u.page = pageAccess
				u.fillAccess(a, time.Now())
			}
		})
		return nil
	})
}

// gatewayCall reads the lists, or replaces them.
type gatewayCall func(set *ppa.Access) (ppa.Access, error)

// withGateway runs something that talks to the gateway, off the window's goroutine. What the gateway
// says is kept in the configuration.
func (u *ui) withGateway(busy, failed string, work func(gatewayCall) error) {
	if u.busy != "" {
		return
	}
	cfg := *u.cfg
	u.problem, u.message = "", ""
	u.setBusy(busy)
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
		defer cancel()
		m := u.dial(cfg.Module.URL, cfg.Module.InsecureTLS)
		l := u.newLogin(ctx, m, "To see or change who can reach the PPA.", phoneNote("access, "+cfg.Name))
		err := work(func(set *ppa.Access) (a ppa.Access, err error) {
			err = u.withTokens(l, func(login ppa.Login) (err error) {
				if set != nil {
					a, err = ppa.SetAccess(ctx, m, login, &cfg, u.post, *set)
				} else {
					a, err = ppa.GetAccess(ctx, m, login, &cfg, u.post)
				}
				return err
			})
			return a, err
		})
		l.close()
		u.do(func() {
			if cfg.Access != u.cfg.Access {
				next := *u.cfg
				next.Access = cfg.Access
				u.cfg = &next
				if serr := next.Save(u.cfgPath); serr != nil && err == nil {
					err = fmt.Errorf("the configuration was not saved: %w", serr)
				}
			}
			u.setBusy("")
			if u.page != pageAccess {
				u.leaveAccess()
			}
			if err != nil {
				u.failed(failed, err)
			}
			u.render()
		})
	}()
}

// leaveAccess forgets the login the page kept, unless it can still do for a Connect.
func (u *ui) leaveAccess() {
	if u.busy == "" && u.running() {
		clear(u.tokens)
	}
}

// typedAccess reads the fields.
func (u *ui) typedAccess() (a ppa.Access, err error) {
	read := func(e *widget.Entry, name string) (list []string, err error) {
		list = strings.Split(e.Text, "\n")
		_, err = ppa.ParseAddresses(list)
		var bad *ppa.AddressError
		if errors.As(err, &bad) {
			return nil, fmt.Errorf("%s, line %d: %w", name, bad.Entry, bad)
		} else if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return list, nil
	}
	if u.who.Selected == onlyThese {
		list, err := read(u.allow, "Allowed")
		if err != nil {
			return a, err
		}
		if a.Allow, _ = ppa.ParseAddresses(list); len(a.Allow) == 0 {
			// An empty list is everyone at the gateway: the opposite of what was chosen.
			return a, errors.New("Enter an address, or choose Everyone")
		}
	}
	list, err := read(u.deny, "Blocked")
	if err != nil {
		return a, err
	}
	a.Deny, _ = ppa.ParseAddresses(list)
	return a, nil
}

// recheckAccess: once Save has found a mistake, it is followed as it is put right. Nothing is said
// about an address that is still being typed before that. No redraw: the field keeps the cursor.
func (u *ui) recheckAccess() {
	if !u.invalid {
		return
	}
	_, err := u.typedAccess()
	if u.invalid, u.problem = err != nil, ""; err != nil {
		u.problem = err.Error() + "."
	}
	if u.accessProblem != nil {
		u.accessProblem.SetText(u.problem)
		enable(u.accessSave, !u.invalid)
	}
}

func (u *ui) onSaveAccess() {
	if u.busy != "" {
		return
	}
	want, err := u.typedAccess()
	if err != nil {
		u.invalid, u.problem, u.message = true, err.Error()+".", ""
		u.render()
		return
	}
	if u.theirs == nil && want.Equal(u.read) {
		u.message, u.problem = "Nothing changed.", ""
		u.render()
		return
	}
	known := u.read
	if u.theirs != nil {
		known = *u.theirs // seen, and to be replaced
	}
	u.withGateway("Saving the access lists", "access lists not saved", func(do gatewayCall) error {
		now, err := do(nil)
		if err != nil {
			return err
		}
		if !now.Equal(known) && !now.Equal(want) {
			u.do(func() { u.theirs = &now })
			return nil
		}
		saved := now
		if !now.Equal(want) {
			if saved, err = do(&want); err != nil {
				return err
			}
		}
		u.do(func() {
			u.fillAccess(saved, time.Now())
			u.message = "Saved."
			u.logf("access: %d allowed (0: everyone), %d blocked", len(saved.Allow), len(saved.Deny))
		})
		return nil
	})
}

// inset keeps a field's border clear of the edge of the page, which cuts it.
func inset(o fyne.CanvasObject) fyne.CanvasObject {
	return container.New(layout.NewCustomPaddedLayout(0, 0, 2, 2), o)
}

func (u *ui) accessPage() fyne.CanvasObject {
	idle := u.busy == ""
	body := vbox(heading("Who can reach "+u.cfg.Name), u.who)
	if u.who.Selected == onlyThese {
		body.Add(inset(u.allow))
	}
	body.Add(bold("Always blocked"))
	body.Add(inset(u.deny))
	body.Add(hint("One IPv4 address or subnet per line. As of " + u.readAt.Local().Format("2006-01-02 15:04") + "."))
	text := u.problem
	if u.theirs != nil && text == "" {
		text = "The lists were changed on the gateway in the meantime."
	}
	if idle {
		u.accessProblem = danger(text)
	} else {
		u.accessProblem = muted(u.busy + "...")
	}
	body.Add(u.accessProblem)

	cancel := widget.NewButton("Back", func() { u.go2(pageSettings) })
	bs := []fyne.CanvasObject{cancel}
	inputs := []disabler{cancel, u.who, u.allow, u.deny}
	if u.theirs != nil {
		theirs := widget.NewButton("Load theirs", func() {
			u.fillAccess(*u.theirs, time.Now())
			u.render()
		})
		u.accessSave = primary("Save mine", u.onSaveAccess)
		bs, inputs = append(bs, theirs), append(inputs, theirs)
	} else {
		reload := widget.NewButton("Reload", u.loadAccess)
		u.accessSave = primary("Save", u.onSaveAccess)
		bs, inputs = append(bs, reload), append(inputs, reload)
	}
	for _, i := range inputs {
		enable(i, idle)
	}
	enable(u.accessSave, idle && !u.invalid)
	return frame(container.NewVScroll(body), u.buttons(append(bs, u.accessSave)...))
}
