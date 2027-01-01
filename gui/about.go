package main

import (
	"net/url"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"github.com/encedo/encedo-bridge/version"
)

// about says what this program is: its version, the commit it was built from and who makes it.
func (u *ui) about() {
	commit := version.Commit()
	if commit == "" {
		commit = "unknown"
	}
	link := func(text, host, path string) *widget.Hyperlink {
		return widget.NewHyperlinkWithStyle(text, &url.URL{Scheme: "https", Host: host, Path: path}, fyne.TextAlignCenter, fyne.TextStyle{})
	}
	body := []fyne.CanvasObject{centred(widget.NewLabel("Version " + version.Number))}
	if l := u.newerLink(fyne.TextAlignCenter); l != nil {
		body = append(body, l)
	}
	body = append(body,
		link("Commit "+commit, "github.com", "/encedo/encedo-bridge"),
		centred(widget.NewLabel("RKV sp. z o.o.")),
		link("rkv.pl", "rkv.pl", ""))
	var pop *widget.PopUp
	pop = u.modal(appIcon, windowTitle, body, widget.NewButton("Close", func() { pop.Hide() }))
	pop.Show()
}
