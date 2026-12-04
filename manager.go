// Copyright (c) 2026 clxtch.dev
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const version = "0.1.2"

var (
	errBusy    = errors.New("Wait for the current operation to finish.")
	errRunning = errors.New("Stop the game server before making this change.")
	instanceID = regexp.MustCompile(`^[a-f0-9]{16}$`)
	steamID    = regexp.MustCompile(`^[0-9]{17}$`)
)

type settings struct {
	ServerName                   string
	GamePort                     int
	QueryPort                    int
	BlobSyncPort                 int
	MaxPlayers                   int
	Password                     string
	LanOnly                      bool
	SaveSlot                     int
	GameMode                     string
	SaveInterval                 int
	SkipNetworkAccessibilityTest bool
	GameSettings                 map[string]any
	CustomGameModeSettings       map[string]any
}

func defaultSettings() settings {
	return settings{
		GamePort: 8766, QueryPort: 27016, BlobSyncPort: 9700,
		MaxPlayers: 8, SaveSlot: 1, GameMode: "Normal", SaveInterval: 600, LanOnly: true,
	}
}

func (s settings) ports() []int {
	return []int{s.GamePort, s.QueryPort, s.BlobSyncPort}
}

func (s settings) validate() error {
	if strings.TrimSpace(s.ServerName) == "" || utf8.RuneCountInString(s.ServerName) > 80 || strings.ContainsAny(s.ServerName, "\r\n\x00") {
		return errors.New("Enter a server name of 1 to 80 characters.")
	}
	if s.MaxPlayers < 1 || s.MaxPlayers > 8 || s.SaveSlot < 1 || s.SaveSlot > 999999 || s.SaveInterval < 60 || s.SaveInterval > 86400 {
		return errors.New("Use 1–8 players, a save slot from 1–999999, and a save interval of 60–86400 seconds.")
	}
	if utf8.RuneCountInString(s.Password) > 40 || strings.ContainsAny(s.Password, "\r\n\x00") {
		return errors.New("Use at most 40 characters for the game password.")
	}
	if !slices.Contains([]string{"Normal", "Hard", "HardSurvival", "Peaceful", "Creative", "Custom"}, s.GameMode) {
		return errors.New("Select a supported game mode.")
	}
	seen := map[int]bool{}
	for _, port := range s.ports() {
		if port < 1024 || port > 65535 || seen[port] {
			return errors.New("Choose three different UDP ports from 1024–65535.")
		}
		seen[port] = true
	}
	return nil
}

type instance struct {
	id           string
	dir          string
	mu           sync.Mutex
	jobs         sync.WaitGroup
	config       settings
	busy         string
	lastError    string
	lines        []string
	process      *gameProcess
	ops          operations
	startedAt    *time.Time
	lastSave     *time.Time
	ready        bool
	stopExpected bool
}

func (s *instance) game() string       { return filepath.Join(s.dir, "game") }
func (s *instance) data() string       { return filepath.Join(s.dir, "userdata") }
func (s *instance) configPath() string { return filepath.Join(s.data(), "dedicatedserver.cfg") }
func (s *instance) readyPath() string  { return filepath.Join(s.dir, "installed") }
func (s *instance) exe() string        { return filepath.Join(s.game(), "SonsOfTheForestDS.exe") }

func (s *instance) installed() bool {
	_, markerErr := os.Stat(s.readyPath())
	info, gameErr := os.Stat(s.exe())
	return markerErr == nil && gameErr == nil && info.Mode().IsRegular()
}

func (s *instance) hasLoader() bool {
	dir, err := os.Stat(filepath.Join(s.game(), "_RedLoader"))
	dll, dllErr := os.Stat(filepath.Join(s.game(), "version.dll"))
	return err == nil && dir.IsDir() && dllErr == nil && dll.Mode().IsRegular()
}

type serverView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Mode       string     `json:"mode"`
	GamePort   int        `json:"gamePort"`
	QueryPort  int        `json:"queryPort"`
	BlobPort   int        `json:"blobPort"`
	MaxPlayers int        `json:"maxPlayers"`
	Running    bool       `json:"running"`
	Installed  bool       `json:"installed"`
	Loader     bool       `json:"loader"`
	Busy       string     `json:"busy"`
	LastError  string     `json:"lastError"`
	Ready      bool       `json:"ready"`
	StartedAt  *time.Time `json:"startedAt"`
	LastSave   *time.Time `json:"lastSave"`
}

func (s *instance) view() serverView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return serverView{
		ID: s.id, Name: s.config.ServerName, Mode: s.config.GameMode,
		GamePort: s.config.GamePort, QueryPort: s.config.QueryPort, BlobPort: s.config.BlobSyncPort, MaxPlayers: s.config.MaxPlayers,
		Running: s.process != nil, Installed: s.installed(), Loader: s.hasLoader(),
		Busy: s.busy, LastError: s.lastError, Ready: s.ready, StartedAt: s.startedAt, LastSave: s.lastSave,
	}
}

type manager struct {
	root      string
	mu        sync.Mutex
	servers   map[string]*instance
	steamSlot chan struct{}
	ctx       context.Context
}

func loadManager(ctx context.Context, root string) (*manager, error) {
	m := &manager{root: root, servers: map[string]*instance{}, steamSlot: make(chan struct{}, 1), ctx: ctx}
	directory := filepath.Join(root, "instances")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !instanceID.MatchString(entry.Name()) {
			continue
		}
		s := &instance{id: entry.Name(), dir: filepath.Join(directory, entry.Name())}
		if err := readJSON(s.configPath(), &s.config); err != nil {
			return nil, fmt.Errorf("read instance %s configuration: %w", s.id, err)
		}
		if err := s.loadOperations(); err != nil {
			return nil, fmt.Errorf("read instance %s operations: %w", s.id, err)
		}
		m.servers[s.id] = s
	}
	return m, nil
}

func (m *manager) server(id string) *instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.servers[id]
}

func (m *manager) list() []serverView {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]serverView, 0, len(m.servers))
	for _, s := range m.servers {
		result = append(result, s.view())
	}
	slices.SortFunc(result, func(a, b serverView) int {
		if order := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return result
}

func (m *manager) checkPorts(config settings, except *instance) error {
	for _, s := range m.servers {
		if s == except {
			continue
		}
		s.mu.Lock()
		used := s.config.ports()
		name := s.config.ServerName
		s.mu.Unlock()
		for _, port := range config.ports() {
			if slices.Contains(used, port) {
				return fmt.Errorf("UDP port %d is allocated to %s.", port, name)
			}
		}
	}
	return nil
}

func (m *manager) create(config settings) (*instance, error) {
	config.ServerName = strings.TrimSpace(config.ServerName)
	if err := config.validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.checkPorts(config, nil); err != nil {
		return nil, err
	}
	id, err := randomHex(8)
	if err != nil {
		return nil, err
	}
	s := &instance{id: id, dir: filepath.Join(m.root, "instances", id), config: config}
	if err := os.Mkdir(s.dir, 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(s.data(), 0700); err != nil {
		_ = os.Remove(s.dir)
		return nil, err
	}
	if err := s.writeSettings(config); err != nil {
		_ = os.Remove(s.data())
		_ = os.Remove(s.dir)
		return nil, err
	}
	m.servers[id] = s
	return s, nil
}

func (m *manager) update(s *instance, config settings) error {
	config.ServerName = strings.TrimSpace(config.ServerName)
	if err := config.validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.checkPorts(config, s); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy != "" {
		return errBusy
	}
	if s.process != nil {
		return errRunning
	}
	if err := s.writeSettings(config); err != nil {
		return err
	}
	s.config = config
	return nil
}

func (s *instance) writeSettings(config settings) error {
	existing := map[string]json.RawMessage{}
	err := readJSON(s.configPath(), &existing)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if existing == nil {
		existing = map[string]json.RawMessage{}
	}
	managed := struct {
		settings
		IpAddress             string
		SaveMode              string
		LogFilesEnabled       bool
		TimestampLogFilenames bool
		TimestampLogEntries   bool
	}{config, "0.0.0.0", "Continue", true, true, true}
	encoded, err := json.Marshal(managed)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(encoded, &existing); err != nil {
		return err
	}
	return writeJSON(s.configPath(), existing)
}

func (s *instance) ensureOwners() error {
	path := filepath.Join(s.data(), "ownerswhitelist.txt")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return writeAtomic(path, []byte("# Enter one SteamID64 per line.\n"))
	} else {
		return err
	}
}

func (s *instance) owners() (string, error) {
	file, err := os.ReadFile(filepath.Join(s.data(), "ownerswhitelist.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(file), err
}

func (s *instance) updateOwners(contents string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy != "" {
		return errBusy
	}
	if s.process != nil {
		return errRunning
	}
	seen := map[string]bool{}
	var lines []string
	for raw := range strings.SplitSeq(contents, "\n") {
		line := strings.TrimSpace(raw)
		id, _, _ := strings.Cut(line, "#")
		id = strings.TrimSpace(id)
		if id == "" {
			if line != "" {
				lines = append(lines, line)
			}
			continue
		}
		if !steamID.MatchString(id) {
			return errors.New("Enter 17-digit SteamID64s, one per line.")
		}
		if !seen[id] {
			lines = append(lines, line)
			seen[id] = true
		}
	}
	if len(seen) > 100 {
		return errors.New("Use at most 100 SteamID64s.")
	}
	text := strings.Join(lines, "\n")
	if text != "" {
		text += "\n"
	}
	return writeAtomic(filepath.Join(s.data(), "ownerswhitelist.txt"), []byte(text))
}

func (s *instance) queue(label string, stopped bool, action func() error) error {
	s.mu.Lock()
	if s.busy != "" {
		s.mu.Unlock()
		return errBusy
	}
	if stopped && s.process != nil {
		s.mu.Unlock()
		return errRunning
	}
	s.busy, s.lastError = label, ""
	s.logLocked(label + "…")
	s.jobs.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.jobs.Done()
		err := action()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.busy = ""
		status, detail := "Completed", ""
		if err != nil {
			s.lastError = err.Error()
			s.logLocked(err.Error())
			status, detail = "Failed", err.Error()
		}
		if recordErr := s.recordLocked(label, status, detail); recordErr != nil {
			s.logLocked("Could not store activity: " + recordErr.Error())
		}
	}()
	return nil
}

func (s *instance) logLocked(line string) {
	if strings.Contains(line, "Dedicated server loaded.") {
		s.ready = true
	}
	if strings.Contains(line, "Autosave complete.") {
		now := time.Now().UTC()
		s.lastSave = &now
	}
	if len(line) > 2048 {
		line = line[:2048]
	}
	if len(s.lines) >= 250 {
		copy(s.lines, s.lines[1:])
		s.lines = s.lines[:249]
	}
	s.lines = append(s.lines, time.Now().Format("15:04:05")+"  "+line)
}

func (s *instance) log(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logLocked(line)
}

func randomHex(size int) (string, error) {
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return hex.EncodeToString(data), nil
}

func readJSON(path string, result any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(result)
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'))
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
