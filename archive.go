// Copyright (c) 2026 clxtch.dev
package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var dosDevice = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³])(?:\.|$)`)

func cleanZIPName(name string) (string, error) {
	name = strings.TrimSuffix(name, "/")
	if !fs.ValidPath(name) || name == "." {
		return "", errors.New("Invalid path in ZIP.")
	}
	for _, part := range strings.Split(name, "/") {
		if dosDevice.MatchString(part) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") ||
			strings.ContainsAny(part, "\\:<>?*|\"") || strings.IndexFunc(part, func(r rune) bool { return r < 32 }) >= 0 {
			return "", errors.New("Unsupported Windows file name in ZIP.")
		}
	}
	return filepath.FromSlash(name), nil
}

func unzip(filename, destination string, maxBytes int64) error {
	reader, err := zip.OpenReader(filename)
	if err != nil {
		return err
	}
	defer reader.Close()
	if len(reader.File) > 24000 {
		return errors.New("The ZIP contains too many entries.")
	}
	root, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer root.Close()
	seen := map[string]bool{}
	for _, entry := range reader.File {
		name, err := cleanZIPName(entry.Name)
		if err != nil {
			return err
		}
		key := strings.ToLower(name)
		if seen[key] {
			return errors.New("The ZIP contains duplicate file paths.")
		}
		seen[key] = true
		if entry.Mode().IsDir() {
			if err := root.MkdirAll(name, 0700); err != nil {
				return err
			}
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > uint64(maxBytes) {
			return errors.New("The ZIP contains unsupported entries or exceeds the unpacked size limit.")
		}
		if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		in, err := entry.Open()
		if err != nil {
			return err
		}
		out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			in.Close()
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(in, int64(entry.UncompressedSize64)+1))
		in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n != int64(entry.UncompressedSize64) {
			return errors.New("An archive entry has an invalid size.")
		}
		maxBytes -= n
	}
	return nil
}

func fetchZIP(ctx context.Context, directory, address, expectedHash string, limit int64, hosts ...string) (filename string, failure error) {
	validate := func(req *http.Request) bool {
		u := req.URL
		return u.Scheme == "https" && u.User == nil && (u.Port() == "" || u.Port() == "443") &&
			slices.Contains(hosts, strings.ToLower(u.Hostname()))
	}
	client := http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !validate(req) {
			return errors.New("The package redirected outside the trusted download hosts.")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	if !validate(req) {
		return "", errors.New("The package host is not trusted.")
	}
	req.Header.Set("User-Agent", "clxtch-SOTF-Server-Manager/"+version)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Package download returned HTTP %d.", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return "", errors.New("The download exceeds the package size limit.")
	}
	f, err := os.CreateTemp(directory, ".package-*.zip")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer func() {
		if failure != nil {
			_ = os.Remove(tmp)
		}
	}()
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, hash), io.LimitReader(resp.Body, limit+1))
	closeErr := f.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if n > limit {
		return "", errors.New("The download exceeds the package size limit.")
	}
	if expectedHash != "" && hex.EncodeToString(hash.Sum(nil)) != expectedHash {
		return "", errors.New("The downloaded ZIP does not match the catalog SHA-256 checksum.")
	}
	return tmp, nil
}

// placeEntries moves whole files or directories into an empty set of destinations.
func placeEntries(root *os.Root, from, to string, names []string) error {
	for _, name := range names {
		if _, err := root.Lstat(filepath.Join(to, name)); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return err
			}
			return fmt.Errorf("%s already exists. Existing files were left in place.", name)
		}
	}
	for i, name := range names {
		if err := root.Rename(filepath.Join(from, name), filepath.Join(to, name)); err != nil {
			for j := i - 1; j >= 0; j-- {
				if rollback := root.Rename(filepath.Join(to, names[j]), filepath.Join(from, names[j])); rollback != nil {
					err = errors.Join(err, fmt.Errorf("rollback %s: %w", names[j], rollback))
				}
			}
			return err
		}
	}
	return nil
}

var backupName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[a-f0-9]{8}\.zip$`)

const maxSaves = 4 << 30

type backupView struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

func (s *instance) backups() ([]backupView, error) {
	folder := filepath.Join(s.dir, "backups")
	result := []backupView{}
	items, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range items {
		if !entry.Type().IsRegular() || !backupName.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		result = append(result, backupView{entry.Name(), info.Size()})
	}
	slices.Reverse(result)
	return result, nil
}

func (s *instance) backup() error {
	data, err := os.OpenRoot(s.data())
	if err != nil {
		return err
	}
	defer data.Close()
	info, err := data.Stat("Saves")
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("No saved world yet. Start the server and let it complete an autosave first.")
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("Saves is not a directory.")
	}
	folder := filepath.Join(s.dir, "backups")
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	out, err := os.CreateTemp(folder, ".backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	archive := zip.NewWriter(out)
	var size int64
	err = fs.WalkDir(data.FS(), "Saves", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return fmt.Errorf("Unsupported save path: %s", path.Base(name))
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = name
		if info.IsDir() {
			header.Name += "/"
			_, err := archive.CreateHeader(header)
			return err
		}
		if info.Size() > maxSaves-size {
			return errors.New("Save data exceeds the backup size limit.")
		}
		header.Method = zip.Deflate
		writer, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		in, err := data.Open(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		defer in.Close()
		n, err := io.Copy(writer, io.LimitReader(in, info.Size()+1))
		if err == nil && n != info.Size() {
			return errors.New("A save file changed while the backup was running.")
		}
		size += n
		return err
	})
	zipErr := archive.Close()
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if zipErr != nil {
		return zipErr
	}
	if closeErr != nil {
		return closeErr
	}
	suffix, err := randomHex(4)
	if err != nil {
		return err
	}
	name := time.Now().UTC().Format("20060102T150405Z") + "-" + suffix + ".zip"
	if err := os.Rename(out.Name(), filepath.Join(folder, name)); err != nil {
		return err
	}
	s.log("Saved backup " + name)
	return nil
}

func (s *instance) restore(name string) error {
	if !backupName.MatchString(name) {
		return errors.New("Invalid backup name.")
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	staging, err := os.MkdirTemp(s.dir, ".restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := unzip(filepath.Join(s.dir, "backups", name), staging, maxSaves); err != nil {
		return err
	}
	contents, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	if len(contents) != 1 || contents[0].Name() != "Saves" || !contents[0].IsDir() {
		return errors.New("This ZIP is not a world backup.")
	}
	current := filepath.Join("userdata", "Saves")
	_, err = root.Lstat(current)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	previous := err == nil
	if previous {
		if err := s.backup(); err != nil {
			return fmt.Errorf("back up current saves before restoring: %w", err)
		}
		if err := root.Rename(current, filepath.Join(filepath.Base(staging), "previous")); err != nil {
			return err
		}
	}
	if err := root.Rename(filepath.Join(filepath.Base(staging), "Saves"), current); err != nil {
		if previous {
			if undo := root.Rename(filepath.Join(filepath.Base(staging), "previous"), current); undo != nil {
				return errors.Join(err, undo)
			}
		}
		return err
	}
	s.log("Restored backup " + name)
	return nil
}
