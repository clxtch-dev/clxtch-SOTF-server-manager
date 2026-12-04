// Copyright (c) 2026 clxtch.dev
package main

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:embed web/*
var webFiles embed.FS

const sessionCookie = "clxtch_sotf_session"

type panelAPI struct {
	manager                         *manager
	host, origin, password, session string
	authMu                          sync.Mutex
	lastFailure                     time.Time
	desktopKey                      string
}

func (p *panelAPI) routes() http.Handler {
	router := http.NewServeMux()
	router.HandleFunc("GET /{$}", p.asset("index.html", "text/html; charset=utf-8"))
	router.HandleFunc("GET /style.css", p.asset("style.css", "text/css; charset=utf-8"))
	router.HandleFunc("GET /app.js", p.asset("app.js", "text/javascript; charset=utf-8"))
	router.HandleFunc("GET /mark.svg", p.asset("mark.svg", "image/svg+xml"))
	router.HandleFunc("POST /api/session", p.login)
	router.HandleFunc("POST /api/desktop-session", p.desktopSession)
	router.HandleFunc("GET /api/session", p.auth(func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"version": version, "loaderVersion": loaderVersion})
	}))
	router.HandleFunc("DELETE /api/session", p.auth(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		w.WriteHeader(http.StatusNoContent)
	}))
	router.HandleFunc("GET /api/servers", p.auth(func(w http.ResponseWriter, r *http.Request) { reply(w, 200, p.manager.list()) }))
	router.HandleFunc("POST /api/servers", p.auth(p.create))
	router.HandleFunc("GET /api/catalog", p.auth(func(w http.ResponseWriter, r *http.Request) { reply(w, 200, catalog) }))
	router.HandleFunc("GET /api/servers/{id}", p.withServer(p.details))
	router.HandleFunc("PUT /api/servers/{id}/settings", p.withServer(p.update))
	router.HandleFunc("PUT /api/servers/{id}/owners", p.withServer(p.saveOwners))
	router.HandleFunc("PUT /api/servers/{id}/policy", p.withServer(p.savePolicy))
	router.HandleFunc("POST /api/servers/{id}/actions/{action}", p.withServer(p.action))
	router.HandleFunc("POST /api/servers/{id}/mods/{mod}", p.withServer(p.addMod))
	router.HandleFunc("DELETE /api/servers/{id}/mods/{mod}", p.withServer(p.removeMod))
	router.HandleFunc("POST /api/servers/{id}/mods/upload", p.withServer(p.uploadMod))
	router.HandleFunc("GET /api/servers/{id}/backups/{filename}", p.withServer(p.downloadBackup))
	router.HandleFunc("POST /api/servers/{id}/backups/{filename}/restore", p.withServer(p.restoreBackup))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; object-src 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != p.host {
			fail(w, 400, errors.New("Open the loopback address printed by the manager."))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != p.origin {
			fail(w, 403, errors.New("Open the dashboard directly before making changes."))
			return
		}
		router.ServeHTTP(w, r)
	})
}

func (p *panelAPI) asset(file, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := webFiles.ReadFile("web/" + file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}
}

func (p *panelAPI) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(p.session)) != 1 {
			fail(w, 401, errors.New("Sign in to the manager."))
			return
		}
		next(w, r)
	}
}

type serverHandler func(http.ResponseWriter, *http.Request, *instance)

func (p *panelAPI) withServer(next serverHandler) http.HandlerFunc {
	return p.auth(func(w http.ResponseWriter, r *http.Request) {
		s := p.manager.server(r.PathValue("id"))
		if s == nil {
			fail(w, 404, errors.New("Server not found."))
			return
		}
		next(w, r, s)
	})
}

func (p *panelAPI) login(w http.ResponseWriter, r *http.Request) {
	signIn := struct{ Password string }{}
	if err := requestJSON(w, r, &signIn); err != nil {
		fail(w, 400, err)
		return
	}
	p.authMu.Lock()
	defer p.authMu.Unlock()
	if time.Since(p.lastFailure) < 800*time.Millisecond {
		fail(w, 429, errors.New("Wait a moment and try again."))
		return
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(signIn.Password)), []byte(p.password)) != 1 {
		p.lastFailure = time.Now()
		fail(w, 401, errors.New("The password is incorrect. Check the manager window."))
		return
	}
	p.setSession(w)
}

func (p *panelAPI) desktopSession(w http.ResponseWriter, r *http.Request) {
	var data struct{ Key string }
	if err := requestJSON(w, r, &data); err != nil {
		fail(w, 400, err)
		return
	}
	p.authMu.Lock()
	defer p.authMu.Unlock()
	if p.desktopKey == "" || subtle.ConstantTimeCompare([]byte(data.Key), []byte(p.desktopKey)) != 1 {
		fail(w, 401, errors.New("The desktop session expired. Reopen the app or use the manager password."))
		return
	}
	p.desktopKey = ""
	p.manager.startConfigured()
	p.setSession(w)
}

func (p *panelAPI) setSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: p.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	reply(w, 200, map[string]any{"version": version, "loaderVersion": loaderVersion})
}

func requestJSON(w http.ResponseWriter, r *http.Request, out any) error {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		return errors.New("Expected a JSON request.")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 96<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return errors.New("The submitted JSON is invalid: " + err.Error())
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("Submit exactly one JSON object.")
	}
	return nil
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, code int, err error) {
	reply(w, code, map[string]string{"error": err.Error()})
}

func result(w http.ResponseWriter, err error, status int) {
	if err == nil {
		w.WriteHeader(status)
		return
	}
	code := http.StatusBadRequest
	if errors.Is(err, errBusy) || errors.Is(err, errRunning) {
		code = http.StatusConflict
	}
	fail(w, code, err)
}

func (p *panelAPI) create(w http.ResponseWriter, r *http.Request) {
	config := defaultSettings()
	if err := requestJSON(w, r, &config); err != nil {
		fail(w, 400, err)
		return
	}
	s, err := p.manager.create(config)
	if err != nil {
		fail(w, 400, err)
		return
	}
	reply(w, 201, s.view())
}

func (p *panelAPI) details(w http.ResponseWriter, r *http.Request, s *instance) {
	s.mu.Lock()
	config, lines := s.config, append([]string{}, s.lines...)
	policy, activity := s.ops.Policy, append([]activityEntry{}, s.ops.Activity...)
	s.mu.Unlock()
	owners, err := s.owners()
	if err != nil {
		fail(w, 500, err)
		return
	}
	mods, err := s.mods()
	if err != nil {
		fail(w, 500, err)
		return
	}
	backups, err := s.backups()
	if err != nil {
		fail(w, 500, err)
		return
	}
	reply(w, 200, map[string]any{"server": s.view(), "settings": config, "owners": owners, "lines": lines, "mods": mods, "backups": backups, "policy": policy, "activity": activity})
}

func (p *panelAPI) update(w http.ResponseWriter, r *http.Request, s *instance) {
	config := defaultSettings()
	if err := requestJSON(w, r, &config); err != nil {
		fail(w, 400, err)
		return
	}
	result(w, p.manager.update(s, config), 204)
}

func (p *panelAPI) saveOwners(w http.ResponseWriter, r *http.Request, s *instance) {
	owners := struct{ Owners string }{}
	if err := requestJSON(w, r, &owners); err != nil {
		fail(w, 400, err)
		return
	}
	result(w, s.updateOwners(owners.Owners), 204)
}

func (p *panelAPI) savePolicy(w http.ResponseWriter, r *http.Request, s *instance) {
	var policy launchPolicy
	if err := requestJSON(w, r, &policy); err != nil {
		fail(w, 400, err)
		return
	}
	result(w, s.changePolicy(policy), 204)
}

func (p *panelAPI) action(w http.ResponseWriter, r *http.Request, s *instance) {
	type operation struct {
		label   string
		stopped bool
		run     func() error
	}
	actions := map[string]operation{
		"install": {"Installing game", true, func() error { return p.manager.install(s) }},
		"install-start": {"Installing and starting", true, func() error {
			if err := p.manager.install(s); err != nil {
				return err
			}
			return s.start()
		}},
		"start":      {"Starting", true, s.start},
		"stop":       {"Stopping", false, func() error { return s.stop(false) }},
		"force-stop": {"Force stopping", false, func() error { return s.stop(true) }},
		"restart": {"Restarting", false, func() error {
			if err := s.stop(false); err != nil {
				return err
			}
			return s.start()
		}},
		"backup-restart": {"Backing up and restarting", false, func() error { return p.manager.restartWithBackup(s) }},
		"loader":         {"Installing RedLoader", true, func() error { return p.manager.installLoader(s) }},
		"backup":         {"Creating backup", true, s.backup},
	}
	action, exists := actions[r.PathValue("action")]
	if !exists {
		fail(w, 404, errors.New("Unknown operation."))
		return
	}
	result(w, s.queue(action.label, action.stopped, action.run), 202)
}

func (p *panelAPI) addMod(w http.ResponseWriter, r *http.Request, s *instance) {
	match := r.PathValue("mod")
	index := slices.IndexFunc(catalog, func(item modRelease) bool { return item.ID == match })
	if index < 0 {
		fail(w, 404, errors.New("The mod is not in the server catalog."))
		return
	}
	result(w, s.queue("Installing "+catalog[index].Name, true, func() error { return p.manager.installCatalog(s, catalog[index]) }), 202)
}

func (p *panelAPI) removeMod(w http.ResponseWriter, r *http.Request, s *instance) {
	result(w, s.queue("Removing mod", true, func() error { return s.removeMod(r.PathValue("mod")) }), 202)
}

func (p *panelAPI) uploadMod(w http.ResponseWriter, r *http.Request, s *instance) {
	if !s.installed() || !s.hasLoader() {
		fail(w, 400, errors.New("Install the game and RedLoader first."))
		return
	}
	filename, err := saveUpload(s.dir, http.MaxBytesReader(w, r.Body, maxModZIP))
	if err != nil {
		fail(w, 400, err)
		return
	}
	err = s.queue("Installing uploaded mod", true, func() error { defer os.Remove(filename); return s.installMod(filename, nil) })
	if err != nil {
		_ = os.Remove(filename)
	}
	result(w, err, 202)
}

func (p *panelAPI) downloadBackup(w http.ResponseWriter, r *http.Request, s *instance) {
	name := r.PathValue("filename")
	if !backupName.MatchString(name) {
		fail(w, 404, errors.New("Backup not found."))
		return
	}
	path := filepath.Join(s.dir, "backups", name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		fail(w, 404, errors.New("Backup not found."))
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Type", "application/zip")
	http.ServeFile(w, r, path)
}

func (p *panelAPI) restoreBackup(w http.ResponseWriter, r *http.Request, s *instance) {
	name := r.PathValue("filename")
	if !backupName.MatchString(name) {
		fail(w, 404, errors.New("Backup not found."))
		return
	}
	result(w, s.queue("Restoring backup", true, func() error { return s.restore(name) }), 202)
}
