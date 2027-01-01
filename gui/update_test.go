package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
)

// A new version is looked up only when the person wants it, once a day, and said at the tray icon.
func TestNewVersion(t *testing.T) {
	u := newTestUI(t, variantLight)
	asked := 0
	answer, fail := "99.0.0", error(nil)
	idle := func() {
		t.Helper()
		waitFor(t, "checked", func() bool { return !u.checking })
	}
	on(func() {
		u.latest = func(context.Context) (string, error) { asked++; return answer, fail }
		u.checkVersion()
		u.go2(pageSettings)
		if u.updates.checking || u.updateBox.Checked {
			t.Error("on without being asked for")
		}
		u.updateBox.SetChecked(true)
	})
	said := &fyne.Notification{Title: "Encedo Bridge: Version 99.0.0 is available", Content: "Open the window for the download."}
	test.AssertNotificationSent(t, said, func() {
		on(u.onSaveSettings)
		idle()
	})
	if asked != 1 || u.newer != "99.0.0" || u.message != "Saved." {
		t.Fatalf("turned on: asked %d, newer %q, %q", asked, u.newer, u.message)
	}
	snapshot(t, u, "settings-updates")
	on(func() { u.go2(pageStatus) })
	snapshot(t, u, "status-new-version")
	on(u.about)
	snapshot(t, u, "about-new-version")

	// Not again within the day; the next day again. No answer changes nothing and is asked again.
	on(u.checkVersion)
	idle()
	if asked != 1 {
		t.Fatalf("asked %d times in a day", asked)
	}
	fail = errors.New("no network")
	on(func() { u.checked = time.Now().Add(-25 * time.Hour); u.checkVersion() })
	idle()
	if asked != 2 || u.newer != "99.0.0" || time.Since(u.checked) < checkEvery {
		t.Fatalf("no answer: asked %d, newer %q, checked %v", asked, u.newer, u.checked)
	}
	answer, fail = "0.9.0", nil
	test.AssertNotificationSent(t, nil, func() {
		on(u.checkVersion)
		idle()
	})
	if asked != 3 || u.newer != "" {
		t.Fatalf("an older release: asked %d, newer %q", asked, u.newer)
	}

	// Off is off.
	on(func() { u.setUpdates(false); u.checkVersion() })
	idle()
	if asked != 3 || u.wantsUpdates() {
		t.Fatalf("asked %d times", asked)
	}
}
