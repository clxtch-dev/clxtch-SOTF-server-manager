// Copyright (c) 2026 clxtch.dev
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestManager(t *testing.T) *manager {
	t.Helper()
	m, err := loadManager(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func newTestInstance(t *testing.T, m *manager) *instance {
	t.Helper()
	config := defaultSettings()
	config.ServerName = "Pine Ridge"
	s, err := m.create(config)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSettingsAndPortAllocation(t *testing.T) {
	m := newTestManager(t)
	s := newTestInstance(t, m)
	config := s.config
	config.ServerName = "Other host"
	config.GamePort += 10
	config.BlobSyncPort += 10
	if _, err := m.create(config); err == nil {
		t.Fatal("shared query port accepted")
	}
	config.QueryPort += 10
	if _, err := m.create(config); err != nil {
		t.Fatal(err)
	}
	config = s.config
	config.GameSettings = map[string]any{"Gameplay.TreeRegrowth": true}
	if err := m.update(s, config); err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := readJSON(s.configPath(), &file); err != nil {
		t.Fatal(err)
	}
	if file["SaveMode"] != "Continue" || file["LogFilesEnabled"] != true {
		t.Fatalf("unexpected stock server settings: %v", file)
	}
	if err := s.updateOwners("not-a-steam-id"); err == nil {
		t.Fatal("bad owner accepted")
	}
	if err := s.updateOwners("76561198000000001\n76561198000000001"); err != nil {
		t.Fatal(err)
	}
	owners, err := s.owners()
	if err != nil || owners != "76561198000000001\n" {
		t.Fatalf("owners = %q, %v", owners, err)
	}
	reopened, err := loadManager(context.Background(), m.root)
	if err != nil || len(reopened.list()) != 2 {
		t.Fatalf("instances lost: %v", err)
	}
}

func writeFixture(t *testing.T, path string, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func zipFixture(t *testing.T, entries map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for name, text := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestArchiveRejectsPathsAndOversize(t *testing.T) {
	for _, name := range []string{"../outside", "/absolute", "Mods/CON.dll", "Mods/LPT1/data", "file:alternate", "name\\hidden"} {
		t.Run(name, func(t *testing.T) {
			if _, err := cleanZIPName(name); err == nil {
				t.Fatal("unsafe path accepted")
			}
		})
	}
	archive := zipFixture(t, map[string]string{"Mods/good.dll": "packaged text"})
	if err := unzip(archive, t.TempDir(), 2); err == nil {
		t.Fatal("oversized extraction accepted")
	}
	bad := zipFixture(t, map[string]string{"Mods/test.dll": "a", "Mods/Test.dll": "b"})
	if err := unzip(bad, t.TempDir(), 200); err == nil {
		t.Fatal("case collision accepted")
	}
}

func TestInstallAndRemoveMod(t *testing.T) {
	s := newTestInstance(t, newTestManager(t))
	writeFixture(t, s.readyPath(), "2465200")
	writeFixture(t, s.exe(), "placeholder")
	writeFixture(t, filepath.Join(s.game(), "_RedLoader", "info.json"), "{}")
	writeFixture(t, filepath.Join(s.game(), "version.dll"), "placeholder")
	target := filepath.Join(s.game(), "Mods", "TestMod.dll")
	writeFixture(t, target, "unmanaged")
	base := map[string]string{
		"Mods/TestMod.dll":           "fixture",
		"Mods/TestMod/manifest.json": `{"id":"TestMod","name":"Fixture","version":"1.0.0","platform":"Universal"}`,
	}
	archive := zipFixture(t, base)
	if err := s.installMod(archive, nil); err == nil {
		t.Fatal("overwriting unmanaged mod accepted")
	}
	old, _ := os.ReadFile(target)
	if string(old) != "unmanaged" {
		t.Fatal("unmanaged DLL overwritten")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := s.installMod(archive, nil); err != nil {
		t.Fatal(err)
	}
	installed, err := s.mods()
	if err != nil || len(installed) != 1 || installed[0].Version != "1.0.0" {
		t.Fatalf("installed = %+v, %v", installed, err)
	}
	if err := s.removeMod("TestMod"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("DLL remained: %v", err)
	}
	base["Mods/TestMod/manifest.json"] = `{"id":"TestMod","name":"Fixture","version":"1.0.0","platform":"Client"}`
	if err := s.installMod(zipFixture(t, base), nil); err == nil {
		t.Fatal("client-only ZIP accepted")
	}
}

func TestBackupsRoundTrip(t *testing.T) {
	s := newTestInstance(t, newTestManager(t))
	world := filepath.Join(s.data(), "Saves", "Multiplayer", "world.txt")
	writeFixture(t, world, "first")
	if err := s.backup(); err != nil {
		t.Fatal(err)
	}
	backups, err := s.backups()
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %v, %v", backups, err)
	}
	writeFixture(t, world, "second")
	if err := s.restore(backups[0].Name); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(world)
	if string(got) != "first" || err != nil {
		t.Fatalf("restored world = %q, %v", got, err)
	}
	backups, err = s.backups()
	if err != nil || len(backups) != 2 {
		t.Fatalf("automatic backup = %v, %v", backups, err)
	}
}

func TestSteamSuccessAcrossWrites(t *testing.T) {
	s := &instance{}
	output := &steamOutput{log: &logWriter{server: s}}
	for _, part := range []string{"[--] Update complete, ", "launching\nSuccess! App '2465", "200' fully installed.\n"} {
		_, _ = output.Write([]byte(part))
	}
	if !output.bootstrapped || !output.success {
		t.Fatal("missed Valve output")
	}
}

func TestLoopbackAuthenticationAndAPI(t *testing.T) {
	panel := &panelAPI{manager: newTestManager(t), host: "127.0.0.1:47821", origin: "http://127.0.0.1:47821", password: "fixture", session: "test-cookie"}
	handler := panel.routes()
	call := func(method, path, host, origin, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		return result
	}
	if result := call("GET", "/", "evil.test", "", "", nil); result.Code != 400 {
		t.Fatalf("untrusted host: %d", result.Code)
	}
	if result := call("GET", "/api/servers", panel.host, "", "", nil); result.Code != 401 {
		t.Fatalf("missing authentication: %d", result.Code)
	}
	if result := call("POST", "/api/session", panel.host, "https://evil.test", `{"password":"fixture"}`, nil); result.Code != 403 {
		t.Fatalf("untrusted origin: %d", result.Code)
	}
	login := call("POST", "/api/session", panel.host, panel.origin, `{"password":"fixture"}`, nil)
	if login.Code != 200 || len(login.Result().Cookies()) != 1 {
		t.Fatalf("sign-in: %d %s", login.Code, login.Body)
	}
	cookie := login.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected cookie flags: %+v", cookie)
	}
	created := call("POST", "/api/servers", panel.host, panel.origin, `{"ServerName":"Redwoods"}`, cookie)
	if created.Code != 201 {
		t.Fatalf("create: %d %s", created.Code, created.Body)
	}
	var view serverView
	if err := json.Unmarshal(created.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	catalogReply := call("GET", "/api/catalog", panel.host, "", "", cookie)
	if catalogReply.Code != 200 || !bytes.Contains(catalogReply.Body.Bytes(), []byte("Gone Fishing")) {
		t.Fatalf("catalog: %d", catalogReply.Code)
	}
	details := call("GET", "/api/servers/"+view.ID, panel.host, "", "", cookie)
	if details.Code != 200 || !bytes.Contains(details.Body.Bytes(), []byte("Redwoods")) {
		t.Fatalf("details: %d", details.Code)
	}
}
