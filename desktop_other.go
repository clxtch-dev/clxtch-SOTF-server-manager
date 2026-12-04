// SPDX-License-Identifier: MIT
//go:build !windows

package main

import "errors"

func desktopAlert(uintptr, string, uintptr) uintptr { return 0 }
func prepareDesktop() error                         { return errors.New("The desktop app requires Windows.") }
func runDesktop(string, string, func() bool) error {
	return errors.New("The desktop app requires Windows.")
}
func openInBrowser(string) error { return errors.New("Open the dashboard address in your browser.") }
