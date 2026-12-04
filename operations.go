// SPDX-License-Identifier: MIT
package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type launchPolicy struct {
	AutoStart bool `json:"autoStart"`
}

type activityEntry struct {
	At        time.Time `json:"at"`
	Operation string    `json:"operation"`
	Outcome   string    `json:"outcome"`
	Detail    string    `json:"detail,omitempty"`
}

type operations struct {
	Policy   launchPolicy    `json:"policy"`
	Activity []activityEntry `json:"activity"`
}

func (s *instance) opsPath() string { return filepath.Join(s.dir, "operations.json") }

func (s *instance) loadOperations() error {
	err := readJSON(s.opsPath(), &s.ops)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *instance) changePolicy(policy launchPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.ops.Policy
	s.ops.Policy = policy
	if err := s.recordLocked("Startup policy", "Completed", ""); err != nil {
		s.ops.Policy = previous
		return err
	}
	return nil
}

func (s *instance) recordLocked(label, status, detail string) error {
	if len(detail) > 640 {
		detail = detail[:640]
	}
	next := s.ops
	next.Activity = append(slices.Clone(next.Activity), activityEntry{
		At: time.Now().UTC(), Operation: label, Outcome: status, Detail: detail,
	})
	if len(next.Activity) > 60 {
		next.Activity = next.Activity[len(next.Activity)-60:]
	}
	if err := writeJSON(s.opsPath(), next); err != nil {
		return err
	}
	s.ops = next
	return nil
}

func (m *manager) hasWork() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		s.mu.Lock()
		active := s.process != nil || s.busy != ""
		s.mu.Unlock()
		if active {
			return true
		}
	}
	return false
}

func (m *manager) startConfigured() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		s.mu.Lock()
		enabled := s.ops.Policy.AutoStart
		s.mu.Unlock()
		if enabled && s.installed() {
			_ = s.queue("Starting at launch", true, s.start)
		}
	}
}

func (m *manager) restartWithBackup(s *instance) error {
	if err := s.stop(false); err != nil {
		return err
	}
	backupErr := s.backup()
	if m.ctx.Err() != nil {
		return backupErr
	}
	startErr := s.start()
	return errors.Join(backupErr, startErr)
}

func checkUDPPorts(config settings) error {
	var sockets []*net.UDPConn
	defer func() {
		for _, socket := range sockets {
			_ = socket.Close()
		}
	}()
	for _, port := range config.ports() {
		socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
		if err != nil {
			return fmt.Errorf("Cannot bind UDP port %d. Choose a free port in Settings (%w).", port, err)
		}
		sockets = append(sockets, socket)
	}
	return nil
}
