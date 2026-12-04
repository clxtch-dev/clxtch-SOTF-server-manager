// Copyright (c) 2026 clxtch.dev
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

//go:embed catalog.json
var catalogJSON []byte

const loaderVersion = "0.8.6"
const loaderHash = "1429bee2fe6a5b1b82bb06a447762b09e9faf077138966fbfe65c687123fd4eb"
const loaderURL = "https://github.com/ToniMacaroni/RedLoader/releases/download/" + loaderVersion + "/Redloader.zip"
const maxModZIP = 96 << 20

var modID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)

type modRelease struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Author   string `json:"author"`
	Category string `json:"category"`
	Summary  string `json:"summary"`
	Players  string `json:"players"`
	Version  string `json:"version"`
	Source   string `json:"source"`
	SHA256   string `json:"sha256"`
}

func readCatalog() []modRelease {
	var list []modRelease
	if err := json.Unmarshal(catalogJSON, &list); err != nil {
		panic(err)
	}
	return list
}

var catalog = readCatalog()

type installedMod struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Author  string   `json:"author"`
	Source  string   `json:"source,omitempty"`
	Files   []string `json:"files"`
}

func (m *manager) installLoader(s *instance) error {
	if !s.installed() {
		return errors.New("Install the game server before adding RedLoader.")
	}
	if s.hasLoader() {
		return errors.New("RedLoader is already installed.")
	}
	s.log("Downloading RedLoader " + loaderVersion + ".")
	file, err := fetchZIP(m.ctx, s.dir, loaderURL, loaderHash, maxModZIP, "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com")
	if err != nil {
		return err
	}
	defer os.Remove(file)
	staging, err := os.MkdirTemp(s.dir, ".loader-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := unzip(file, staging, 384<<20); err != nil {
		return err
	}
	entries, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	required := map[string]bool{"_redloader": false, "doorstop_config.ini": false, "version.dll": false}
	var names []string
	for _, item := range entries {
		lower := strings.ToLower(item.Name())
		if lower == "mods" {
			continue
		}
		if _, ok := required[lower]; !ok {
			return fmt.Errorf("Unexpected RedLoader archive entry: %s.", item.Name())
		}
		if item.IsDir() != (lower == "_redloader") {
			return errors.New("Invalid RedLoader archive layout.")
		}
		required[lower] = true
		names = append(names, item.Name())
	}
	for _, found := range required {
		if !found {
			return errors.New("RedLoader archive is incomplete.")
		}
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Join("game", "Mods"), 0700); err != nil {
		return err
	}
	if err := placeEntries(root, filepath.Base(staging), "game", names); err != nil {
		return err
	}
	s.log("RedLoader " + loaderVersion + " installed.")
	return nil
}

func (s *instance) mods() ([]installedMod, error) {
	list := []installedMod{}
	folder := filepath.Join(s.dir, "mods")
	entries, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return list, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		var mod installedMod
		if err := readJSON(filepath.Join(folder, entry.Name()), &mod); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		list = append(list, mod)
	}
	return list, nil
}

func (m *manager) installCatalog(s *instance, item modRelease) error {
	if !s.installed() || !s.hasLoader() {
		return errors.New("Install the game and RedLoader first.")
	}
	s.log(fmt.Sprintf("Downloading %s %s.", item.Name, item.Version))
	file, err := fetchZIP(m.ctx, s.dir, item.Source+"/download/"+item.Version, item.SHA256, maxModZIP, "sotf-mods.com", "r2.sotf-mods.com")
	if err != nil {
		return err
	}
	defer os.Remove(file)
	return s.installMod(file, &item)
}

func (s *instance) installMod(filename string, item *modRelease) error {
	if !s.installed() || !s.hasLoader() {
		return errors.New("Install the game and RedLoader first.")
	}
	staging, err := os.MkdirTemp(s.dir, ".mod-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := unzip(filename, staging, 384<<20); err != nil {
		return err
	}
	base := staging
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	if len(entries) == 1 && entries[0].IsDir() && strings.EqualFold(entries[0].Name(), "Mods") {
		base = filepath.Join(base, entries[0].Name())
		entries, err = os.ReadDir(base)
		if err != nil {
			return err
		}
	}
	if len(entries) != 2 {
		return errors.New("Use a single RedLoader mod ZIP with its DLL and manifest folder.")
	}
	dir := ""
	file := ""
	for _, entry := range entries {
		if entry.IsDir() {
			dir = entry.Name()
		} else {
			file = entry.Name()
		}
	}
	if !modID.MatchString(dir) || !strings.EqualFold(file, dir+".dll") {
		return errors.New("The DLL and manifest folder must have the same RedLoader mod ID.")
	}
	var metadata struct {
		installedMod
		Platform     string
		Dependencies json.RawMessage
	}
	if err := readJSON(filepath.Join(base, dir, "manifest.json"), &metadata); err != nil {
		return fmt.Errorf("Read mod manifest: %w", err)
	}
	if !strings.EqualFold(metadata.ID, dir) || strings.TrimSpace(metadata.Name) == "" || strings.TrimSpace(metadata.Version) == "" {
		return errors.New("The mod manifest must contain the matching ID, a name and a version.")
	}
	if strings.EqualFold(metadata.Platform, "Client") {
		return errors.New("This manifest marks the package as client-only.")
	}
	if deps := strings.TrimSpace(string(metadata.Dependencies)); deps != "" && deps != "null" && deps != "[]" && deps != "{}" {
		return errors.New("This package declares dependencies. Install it manually using the author's instructions.")
	}
	if item != nil && (!strings.EqualFold(item.ID, metadata.ID) || item.Version != metadata.Version) {
		return errors.New("The mod manifest does not match the catalog version.")
	}
	record := installedMod{ID: dir, Name: metadata.Name, Author: metadata.Author, Version: metadata.Version, Files: []string{file, dir}}
	if item != nil {
		record.Source = item.Source
	}
	if err := os.MkdirAll(filepath.Join(s.dir, "mods"), 0700); err != nil {
		return err
	}
	registry := filepath.Join(s.dir, "mods", strings.ToLower(record.ID)+".json")
	if _, err := os.Lstat(registry); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return errors.New("This mod is already managed. Remove it before installing another version.")
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	dest := filepath.Join("game", "Mods")
	if info, err := root.Lstat(dest); err != nil || !info.IsDir() {
		return errors.New("RedLoader's Mods path must be a local directory.")
	}
	from, err := filepath.Rel(s.dir, base)
	if err != nil {
		return err
	}
	if err := placeEntries(root, from, dest, record.Files); err != nil {
		return err
	}
	if err := writeJSON(registry, record); err != nil {
		return errors.Join(err, placeEntries(root, dest, from, record.Files))
	}
	s.log(fmt.Sprintf("Installed %s %s.", record.Name, record.Version))
	return nil
}

func (s *instance) removeMod(id string) error {
	if !modID.MatchString(id) {
		return errors.New("Invalid mod ID.")
	}
	file := filepath.Join(s.dir, "mods", strings.ToLower(id)+".json")
	var mod installedMod
	if err := readJSON(file, &mod); err != nil {
		return err
	}
	if !strings.EqualFold(mod.ID, id) || len(mod.Files) != 2 || !slices.Contains(mod.Files, mod.ID) ||
		!slices.ContainsFunc(mod.Files, func(name string) bool { return strings.EqualFold(name, mod.ID+".dll") }) {
		return errors.New("Mod registry is invalid.")
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	staging, err := os.MkdirTemp(s.dir, ".remove-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	from, to := filepath.Join("game", "Mods"), filepath.Base(staging)
	if err := placeEntries(root, from, to, mod.Files); err != nil {
		return err
	}
	if err := os.Remove(file); err != nil {
		return errors.Join(err, placeEntries(root, to, from, mod.Files))
	}
	s.log("Removed " + mod.Name + ".")
	return nil
}

func saveUpload(directory string, body io.Reader) (string, error) {
	f, err := os.CreateTemp(directory, ".upload-*.zip")
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(body, maxModZIP+1))
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil && (n == 0 || n > maxModZIP) {
		err = errors.New("Select a ZIP no larger than 96 MiB.")
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
