//go:build !darwin

package main

// The system's notifications work here: no bubble of our own.

var bubbleClick func()

func showBubble(string, string, float64) bool { return false }

func hideBubble() {}

func trayOnly() {}
