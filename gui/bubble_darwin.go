package main

// The bubble under the tray icon (owner, 2026-12-30): macOS refuses
// notifications of an app without a Developer ID signature, silently, so
// what a person has to know is said here.

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <stdbool.h>
#include <stdlib.h>
bool bubbleShow(const char *title, const char *body, double seconds);
void bubbleHide(void);
void trayOnly(void);
*/
import "C"

import (
	"unsafe"

	"fyne.io/fyne/v2"
)

// bubbleClick: what a click on the bubble does (set by main).
var bubbleClick func()

//export goBubbleClicked
func goBubbleClicked() {
	hideBubble()
	if f := bubbleClick; f != nil {
		go fyne.Do(f)
	}
}

// showBubble shows it for secs seconds (0: until hideBubble), in place of
// the one before; false when there is no tray icon to show it at.
func showBubble(title, body string, secs float64) bool {
	t, b := C.CString(title), C.CString(body)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(b))
	return bool(C.bubbleShow(t, b, C.double(secs)))
}

func hideBubble() { C.bubbleHide() }

// trayOnly: no Dock icon, the tray icon alone says that the program runs
// (owner, 2026-12-30). Once Fyne has started: GLFW puts the app in the Dock,
// whatever LSUIElement in Info.plist says.
func trayOnly() { C.trayOnly() }
