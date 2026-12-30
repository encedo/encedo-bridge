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
	maker := widget.NewHyperlinkWithStyle("rkv.pl", &url.URL{Scheme: "https", Host: "rkv.pl"}, fyne.TextAlignCenter, fyne.TextStyle{})
	var pop *widget.PopUp
	pop = u.modal(appIcon, windowTitle, []fyne.CanvasObject{
		centred(widget.NewLabel("Version " + version.Number)),
		centred(muted("Commit " + commit)),
		centred(widget.NewLabel("RKV sp. z o.o.")),
		maker,
	}, widget.NewButton("Close", func() { pop.Hide() }))
	pop.Show()
}
