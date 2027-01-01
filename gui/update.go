package main

import (
	"context"
	"net/url"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"github.com/encedo/encedo-bridge/version"
)

// prefUpdates: look for a new version. Off until the person turns it on: GitHub then sees this
// computer's address. It is the window's own setting, not the bridge's, so not in the bridge's file.
const prefUpdates = "checkUpdates"

const checkEvery = 24 * time.Hour

// updates is what is known about a newer version.
type updates struct {
	latest   func(context.Context) (string, error) // asks GitHub; a test stands in for it
	newer    string                                // the version that is there, "" when this is the newest
	checked  time.Time                             // the last answer
	checking bool
}

// watchVersion looks once the tray icon is there, then every hour whether a day has passed: one long
// wait would stand still while the computer sleeps. Without an answer it asks again in an hour.
func (u *ui) watchVersion() {
	for wait := 10 * time.Second; ; wait = time.Hour {
		time.Sleep(wait)
		u.do(u.checkVersion)
	}
}

// checkVersion asks for the newest version, when it is time to, and says so at the tray icon when it is
// newer than this one: once a day, until it is installed.
func (u *ui) checkVersion() {
	if !u.wantsUpdates() || u.checking || time.Since(u.checked) < checkEvery {
		return
	}
	u.checking = true
	u.work.Add(1)
	go func() {
		defer u.work.Done()
		v, err := u.latest(context.Background())
		u.do(func() {
			u.checking = false
			switch {
			case !u.wantsUpdates(): // turned off meanwhile
				return
			case err != nil:
				u.logf("no answer about a new version: %v", err)
				return
			}
			u.checked = time.Now().Round(0) // by the clock on the wall, which goes on during sleep
			u.newer = ""
			if version.Newer(v) {
				u.newer = v
				u.logf("version %s is available", v)
				u.notify("Version "+v+" is available", "Open the window for the download.")
			}
			u.render()
		})
	}()
}

func (u *ui) wantsUpdates() bool { return u.app.Preferences().Bool(prefUpdates) }

func (u *ui) setUpdates(on bool) {
	u.app.Preferences().SetBool(prefUpdates, on)
	u.newer, u.checked = "", time.Time{}
	u.checkVersion()
}

// newerLink leads to the download of the newer version; nil when there is none.
func (u *ui) newerLink(align fyne.TextAlign) *widget.Hyperlink {
	if u.newer == "" {
		return nil
	}
	page, err := url.Parse(version.Page(u.newer))
	if err != nil {
		return nil
	}
	return widget.NewHyperlinkWithStyle("Version "+u.newer+" is available", page, align, fyne.TextStyle{})
}
