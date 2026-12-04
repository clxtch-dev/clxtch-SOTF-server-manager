// SPDX-License-Identifier: MIT
package main

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

var (
	user32            = syscall.NewLazyDLL("user32.dll")
	messageBox        = user32.NewProc("MessageBoxW")
	showWindow        = user32.NewProc("ShowWindow")
	getConsoleWindow  = kernel32.NewProc("GetConsoleWindow")
	allocConsole      = kernel32.NewProc("AllocConsole")
	commonControls    = syscall.NewLazyDLL("comctl32.dll")
	setWindowSubclass = commonControls.NewProc("SetWindowSubclass")
	defaultSubclass   = commonControls.NewProc("DefSubclassProc")
)

func desktopAlert(owner uintptr, message string, flags uintptr) uintptr {
	title, _ := syscall.UTF16PtrFromString("clxtch.dev · SOTF Server Manager")
	body, _ := syscall.UTF16PtrFromString(message)
	answer, _, _ := messageBox.Call(owner, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), flags)
	runtime.KeepAlive(title)
	runtime.KeepAlive(body)
	return answer
}

func prepareDesktop() error {
	console, _, _ := getConsoleWindow.Call()
	if console != 0 {
		return nil
	}
	ok, _, err := allocConsole.Call()
	if ok == 0 {
		return err
	}
	console, _, _ = getConsoleWindow.Call()
	if console != 0 {
		showWindow.Call(console, 0)
	}
	return nil
}

func runDesktop(root, address string, hasWork func() bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	view := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:      filepath.Join(root, "WebView2"),
		WindowOptions: webview2.WindowOptions{Title: "clxtch.dev · SOTF Server Manager", Width: 1280, Height: 860, Center: true},
	})
	if view == nil {
		return errors.New("The desktop window could not start. Install Microsoft Edge WebView2 Evergreen Runtime, then reopen the app. The separate Host executable can still serve the browser dashboard.")
	}
	defer view.Destroy()
	hwnd := uintptr(view.Window())
	subclass := syscall.NewCallback(func(hwnd, msg, wparam, lparam, _, _ uintptr) uintptr {
		const closeWindow = 0x10
		if msg == closeWindow && hasWork() {
			const yesNoWarningDefaultNo = 0x134
			const idYes = 6
			if desktopAlert(hwnd, "Close clxtch.dev SOTF Manager and stop its managed servers? Wait for the next autosave first. You can minimize the window to keep hosting.", yesNoWarningDefaultNo) != idYes {
				return 0
			}
		}
		value, _, _ := defaultSubclass.Call(hwnd, msg, wparam, lparam)
		return value
	})
	if ok, _, err := setWindowSubclass.Call(hwnd, subclass, 1, 0); ok == 0 {
		return err
	}
	if err := view.Bind("clxtchOpenLink", openApprovedLink); err != nil {
		return err
	}
	if err := view.Bind("clxtchOpenData", func(id string) error {
		folder := root
		if id != "" {
			if !instanceID.MatchString(id) {
				return errors.New("Unknown server folder.")
			}
			folder = filepath.Join(root, "instances", id)
		}
		info, err := os.Lstat(folder)
		if err != nil || !info.IsDir() {
			return errors.New("The data folder is unavailable.")
		}
		command := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"), folder)
		if err := command.Start(); err != nil {
			return err
		}
		go func() { _ = command.Wait() }()
		return nil
	}); err != nil {
		return err
	}
	view.SetSize(360, 490, webview2.HintMin)
	view.Navigate(address)
	view.Run()
	return nil
}

func openApprovedLink(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return errors.New("That link is outside the manager's sources.")
	}
	approved := (u.Host == "clxtch.dev" && (u.Path == "" || u.Path == "/")) ||
		(u.Host == "github.com" && (u.Path == "/clxtch-dev/clxtch-SOTF-server-manager" || strings.HasPrefix(u.Path, "/clxtch-dev/clxtch-SOTF-server-manager/"))) ||
		(u.Host == "sotf-mods.com" && (u.Path == "/mods" || strings.HasPrefix(u.Path, "/mods/")))
	if !approved {
		return errors.New("That link is outside the manager's sources.")
	}
	return openInBrowser(u.String())
}

func openInBrowser(address string) error {
	process := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", address)
	if err := process.Start(); err != nil {
		return err
	}
	go func() { _ = process.Wait() }()
	return nil
}
