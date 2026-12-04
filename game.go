// Copyright (c) 2026 clxtch.dev
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type gameProcess struct {
	cmd  *exec.Cmd
	done chan struct{}
}

type logWriter struct {
	server  *instance
	mu      sync.Mutex
	pending []byte
}

func (w *logWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := data
	for len(p) > 0 {
		next, rest, found := bytes.Cut(p, []byte{'\n'})
		available := 2048 - len(w.pending)
		w.pending = append(w.pending, next[:min(available, len(next))]...)
		if found {
			line := strings.TrimSpace(string(w.pending))
			if line != "" {
				w.server.log(line)
			}
			w.pending = w.pending[:0]
		}
		p = rest
	}
	return len(data), nil
}

func (w *logWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if line := strings.TrimSpace(string(w.pending)); line != "" {
		w.server.log(line)
	}
	w.pending = nil
}

func (m *manager) install(s *instance) error {
	if runtime.GOOS != "windows" {
		return errors.New("SteamCMD installation requires the Windows x64 manager.")
	}
	if s.hasLoader() {
		s.log("Steam validation can replace game files. Check RedLoader compatibility before starting.")
	}
	s.log("Waiting for the SteamCMD slot.")
	select {
	case m.steamSlot <- struct{}{}:
		defer func() { <-m.steamSlot }()
	case <-m.ctx.Done():
		return m.ctx.Err()
	}
	ctx, cancel := context.WithTimeout(m.ctx, 55*time.Minute)
	defer cancel()
	steamDir := filepath.Join(m.root, "steamcmd")
	if err := os.MkdirAll(steamDir, 0700); err != nil {
		return err
	}
	steam := filepath.Join(steamDir, "steamcmd.exe")
	if _, err := os.Stat(steam); errors.Is(err, os.ErrNotExist) {
		s.log("Downloading SteamCMD from Valve.")
		f, err := fetchZIP(ctx, m.root, steamURL, "", 8<<20, "steamcdn-a.akamaihd.net")
		if err != nil {
			return err
		}
		defer os.Remove(f)
		stage, err := os.MkdirTemp(m.root, ".steam-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		if err := unzip(f, stage, 16<<20); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(stage, "steamcmd.exe"), steam); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	if err := os.MkdirAll(s.game(), 0700); err != nil {
		return err
	}
	// A failed or interrupted update must be validated before the next run.
	if err := os.Remove(s.readyPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.log("Installing or validating Steam app 2465200.")
	writer := &logWriter{server: s}
	output := &steamOutput{log: writer}
	err := runSteamCMD(ctx, steam, s.game(), output)
	if ctx.Err() == nil && !output.success && output.bootstrapped {
		s.log("SteamCMD updated itself. Retrying the game installation.")
		err = runSteamCMD(ctx, steam, s.game(), output)
	}
	writer.flush()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("SteamCMD did not finish successfully: %w", err)
	}
	if !output.success {
		return errors.New("SteamCMD did not report that app 2465200 installed successfully. Check the console and try again.")
	}
	if _, err := os.Stat(s.exe()); err != nil {
		return fmt.Errorf("SteamCMD did not create the server executable: %w", err)
	}
	if err := writeAtomic(s.readyPath(), []byte("2465200\n")); err != nil {
		return err
	}
	s.log("Dedicated server files are ready.")
	return nil
}

const steamURL = "https://steamcdn-a.akamaihd.net/client/installer/steamcmd.zip"

func runSteamCMD(ctx context.Context, steam, game string, output *steamOutput) error {
	cmd := exec.CommandContext(ctx, steam, "+force_install_dir", game, "+login", "anonymous", "+app_update", "2465200", "validate", "+quit")
	cmd.Dir = filepath.Dir(steam)
	cmd.Stdout, cmd.Stderr = output, output
	return cmd.Run()
}

type steamOutput struct {
	log          *logWriter
	matchTail    []byte
	success      bool
	bootstrapped bool
}

func (out *steamOutput) Write(p []byte) (int, error) {
	// os/exec serializes writes when stdout and stderr share one comparable writer.
	combined := append(out.matchTail, p...)
	out.success = out.success || bytes.Contains(combined, []byte("Success! App '2465200' fully installed.")) ||
		bytes.Contains(combined, []byte("Success! App '2465200' already up to date."))
	out.bootstrapped = out.bootstrapped || bytes.Contains(combined, []byte("Update complete, launching"))
	out.matchTail = append([]byte(nil), combined[max(0, len(combined)-64):]...)
	return out.log.Write(p)
}

func (s *instance) start() error {
	if runtime.GOOS != "windows" {
		return errors.New("Running the dedicated server requires Windows x64.")
	}
	if !s.installed() {
		return errors.New("Install or validate the game server first.")
	}
	s.mu.Lock()
	if s.process != nil {
		s.mu.Unlock()
		return errors.New("The game server is already running.")
	}
	config := s.config
	s.ready = false
	s.stopExpected = false
	s.mu.Unlock()
	if err := checkUDPPorts(config); err != nil {
		return err
	}
	if err := s.ensureOwners(); err != nil {
		return err
	}
	// Endnight's Windows launcher sets the game app ID for Steam networking.
	if err := writeAtomic(filepath.Join(s.game(), "steam_appid.txt"), []byte("1326470")); err != nil {
		return err
	}
	writer := &logWriter{server: s}
	cmd := exec.Command(s.exe(), "-batchmode", "-nographics", "-userdatapath", s.data(), "-logFile", "-")
	cmd.Dir, cmd.Stdout, cmd.Stderr = s.game(), writer, writer
	cmd.Env = append(cmd.Environ(), "SteamAppId=1326470", "SteamGameId=1326470")
	cmd.WaitDelay = 2 * time.Second
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	release, err := containProcess(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	process := &gameProcess{cmd: cmd, done: make(chan struct{})}
	s.mu.Lock()
	s.process = process
	now := time.Now().UTC()
	s.startedAt = &now
	s.logLocked(fmt.Sprintf("Started the game process (PID %d).", cmd.Process.Pid))
	s.mu.Unlock()
	go func() {
		err := cmd.Wait()
		release()
		writer.flush()
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.logLocked("Game process exited: " + err.Error())
		}
		if s.stopExpected {
			s.logLocked("Game process stopped.")
		} else {
			s.lastError = "The game process exited unexpectedly. Open Console for details."
			if recordErr := s.recordLocked("Game process exited", "Failed", s.lastError); recordErr != nil {
				s.logLocked(recordErr.Error())
			}
		}
		s.process = nil
		s.ready = false
		s.startedAt = nil
		close(process.done)
	}()
	return nil
}

func (s *instance) stop(force bool) error {
	s.mu.Lock()
	p := s.process
	if p != nil {
		s.stopExpected = true
	}
	s.mu.Unlock()
	if p == nil {
		return nil
	}
	var err error
	if force {
		err = p.cmd.Process.Kill()
	} else {
		err = stopProcessGroup(p.cmd)
	}
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		select {
		case <-p.done:
			return nil
		default:
		}
		s.clearStopIntent(p)
		return err
	}
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	select {
	case <-p.done:
		return nil
	case <-timer.C:
		s.clearStopIntent(p)
		return errors.New("The server did not exit. Wait for autosave and retry, or explicitly force stop.")
	}
}

func (s *instance) clearStopIntent(p *gameProcess) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.process == p {
		s.stopExpected = false
	}
}

func (m *manager) shutdown() {
	m.mu.Lock()
	defer m.mu.Unlock()
	var stops sync.WaitGroup
	for _, s := range m.servers {
		stops.Go(func() {
			s.jobs.Wait()
			if err := s.stop(false); err != nil {
				s.log(err.Error())
			}
		})
	}
	stops.Wait()
}
