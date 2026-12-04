// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOperationsSurviveManagerRestart(t *testing.T) {
	m := newTestManager(t)
	s := newTestInstance(t, m)
	if err := s.changePolicy(launchPolicy{AutoStart: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.queue("Fixture succeeded", true, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	s.jobs.Wait()
	if err := s.queue("Fixture failed", true, func() error { return errors.New("expected failure") }); err != nil {
		t.Fatal(err)
	}
	s.jobs.Wait()
	reopened, err := loadManager(context.Background(), m.root)
	if err != nil {
		t.Fatal(err)
	}
	ops := reopened.server(s.id).ops
	if !ops.Policy.AutoStart || len(ops.Activity) != 3 || ops.Activity[2].Outcome != "Failed" {
		t.Fatalf("unexpected persisted operations: %+v", ops)
	}
}

func TestDesktopKeyOnlyWorksOnce(t *testing.T) {
	app := &panelAPI{manager: newTestManager(t), host: "127.0.0.1:47821", origin: "http://127.0.0.1:47821", desktopKey: "fixture", session: "test-cookie"}
	handler := app.routes()
	attempt := func(key, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, app.origin+"/api/desktop-session", strings.NewReader(`{"key":"`+key+`"}`))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	if r := attempt("fixture", "https://example.invalid"); r.Code != 403 {
		t.Fatalf("cross-origin desktop login returned %d", r.Code)
	}
	if r := attempt("incorrect", app.origin); r.Code != 401 {
		t.Fatalf("invalid key returned %d", r.Code)
	}
	if r := attempt("fixture", app.origin); r.Code != 200 || len(r.Result().Cookies()) != 1 {
		t.Fatalf("desktop login returned %d", r.Code)
	}
	if r := attempt("fixture", app.origin); r.Code != 401 {
		t.Fatalf("replayed key returned %d", r.Code)
	}
}

func TestOccupiedUDPPort(t *testing.T) {
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	config := defaultSettings()
	config.GamePort = socket.LocalAddr().(*net.UDPAddr).Port
	if err := checkUDPPorts(config); err == nil {
		t.Fatal("occupied UDP port was accepted")
	}
}

func TestGameProgressFromLog(t *testing.T) {
	s := &instance{}
	s.log("Loading progress: 90")
	if s.ready || s.lastSave != nil {
		t.Fatal("server marked ready early")
	}
	s.log("18:09:12 Dedicated server loaded.")
	s.log("18:09:15 Autosave complete. Time: 2026-12-04 18:09:15 Slot: 1")
	if !s.ready || s.lastSave == nil {
		t.Fatal("expected game readiness and autosave")
	}
}
