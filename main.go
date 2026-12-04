// Copyright (c) 2026 clxtch.dev
package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

// Set by the Windows desktop build. The separate host binary keeps its console.
var desktopBuild = "false"

func main() {
	if err := run(); err != nil {
		if desktopBuild == "true" {
			desktopAlert(0, err.Error(), 0x10)
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

func run() error {
	directory := flag.String("data", "", "Data folder (defaults to the current user's local application data)")
	open := flag.Bool("open", false, "Open the local dashboard after startup")
	showVersion := flag.Bool("version", false, "Print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	desktop := desktopBuild == "true"
	if desktop {
		if err := prepareDesktop(); err != nil {
			return fmt.Errorf("Prepare the Windows game console: %w", err)
		}
	}
	if *directory == "" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			var err error
			base, err = os.UserConfigDir()
			if err != nil {
				return err
			}
		}
		*directory = filepath.Join(base, "clxtch", "SOTF-Manager")
	}
	root, err := filepath.Abs(*directory)
	if err != nil {
		return err
	}
	// A fixed loopback port also prevents a second manager taking over the same game processes.
	listener, err := net.Listen("tcp4", "127.0.0.1:47821")
	if err != nil {
		return fmt.Errorf("open the local dashboard on port 47821: %w", err)
	}
	defer listener.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	manager, err := loadManager(ctx, root)
	if err != nil {
		return err
	}
	pin, err := panelPassword(root)
	if err != nil {
		return err
	}
	session, err := randomHex(32)
	if err != nil {
		return err
	}
	var desktopKey string
	if desktop {
		desktopKey, err = randomHex(32)
		if err != nil {
			return err
		}
	}
	host := listener.Addr().String()
	origin := "http://" + host
	panel := &panelAPI{manager: manager, host: host, origin: origin, password: pin, session: session, desktopKey: desktopKey}
	server := &http.Server{
		Handler: panel.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 3 * time.Minute,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	var windowErr error
	if desktop {
		windowErr = runDesktop(root, origin+"/#desktop="+desktopKey, manager.hasWork)
	} else {
		fmt.Printf("clxtch.dev SOTF Server Manager %s\nDashboard  %s\nPassword   %s\nData       %s\nKeep this window open. Press Ctrl+C to stop the manager and its active servers.\n", version, origin, pin, root)
		manager.startConfigured()
		if *open {
			_ = openInBrowser(origin)
		}
		select {
		case <-ctx.Done():
		case err := <-done:
			if !errors.Is(err, http.ErrServerClosed) {
				windowErr = err
			}
		}
	}
	cancel()
	timeout, finish := context.WithTimeout(context.Background(), 8*time.Second)
	defer finish()
	if err := server.Shutdown(timeout); err != nil {
		_ = server.Close()
	}
	manager.shutdown()
	return windowErr
}

func panelPassword(root string) (string, error) {
	file := filepath.Join(root, "panel-password.txt")
	raw, err := os.ReadFile(file)
	if err == nil {
		value := strings.TrimSpace(string(raw))
		if len(value) != 32 {
			return "", errors.New("Invalid panel-password.txt. Delete it with the manager stopped to generate a new password.")
		}
		return value, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	pin, err := randomHex(16)
	if err != nil {
		return "", err
	}
	if err := writeAtomic(file, []byte(pin+"\n")); err != nil {
		return "", err
	}
	return pin, nil
}
