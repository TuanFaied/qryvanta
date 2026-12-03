package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/connection"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestRemoveUserDataDeletesPasswordsFilesAndEmptyFolders(t *testing.T) {
	root := t.TempDir()
	d := UserData{
		ConfigDir:  filepath.Join(root, "Roaming", "Qryvanta"),
		LogDir:     filepath.Join(root, "Local", "Qryvanta", "logs"),
		WebViewDir: filepath.Join(root, "Roaming", "qryvanta.exe"),
	}
	creds := connection.NewMemoryStore()
	m := connection.NewManager(connection.NewStore(filepath.Join(d.ConfigDir, connection.FileName)), creds, nil)
	if _, err := m.Create(connection.Profile{Name: "a", Server: "db1", Auth: connection.AuthSQL, Username: "u"}, "pw-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(connection.Profile{Name: "b", Server: "db2", Auth: connection.AuthSQL, Username: "u"}, "pw-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(connection.Profile{Name: "w", Server: "db3", Auth: connection.AuthWindows}, ""); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", "window.json", "history.db", "history.db-wal", "history.db.broken-20261201-101010", "config.json.invalid-20261201-101010", ".config.json-123.tmp"} {
		write(t, filepath.Join(d.ConfigDir, name), "x")
	}
	write(t, filepath.Join(d.LogDir, "qryvanta.log"), "log")
	write(t, filepath.Join(d.LogDir, "qryvanta.log.1"), "log")
	write(t, filepath.Join(d.WebViewDir, "EBWebView", "Default", "Local Storage", "leveldb"), "layout")

	got, err := removeUserData(d, creds)
	if err != nil {
		t.Fatal(err)
	}
	if got.Passwords != 2 || creds.Len() != 0 {
		t.Errorf("passwords: removed %d, %d left; want every connection's credential deleted", got.Passwords, creds.Len())
	}
	for _, dir := range []string{d.ConfigDir, d.LogDir, filepath.Dir(d.LogDir), d.WebViewDir} {
		if exists(dir) {
			t.Errorf("%s still exists", dir)
		}
		if !slices.Contains(got.Dirs, dir) {
			t.Errorf("%s not reported as removed: %v", dir, got.Dirs)
		}
	}
	if len(got.Files) != 10 { // 7 in the config folder, connections.json, 2 logs
		t.Errorf("removed files = %v", got.Files)
	}

	// Removing again finds nothing, and is not an error.
	again, err := removeUserData(d, creds)
	if err != nil || again.Passwords != 0 || len(again.Files) != 0 || len(again.Dirs) != 0 {
		t.Errorf("second removal: %+v, %v", again, err)
	}
}

// A config file kept among other files (--config) takes only Qryvanta's files with it.
func TestRemoveUserDataKeepsOtherFiles(t *testing.T) {
	root := t.TempDir()
	d := UserData{ConfigDir: filepath.Join(root, "projects"), LogDir: filepath.Join(root, "logs")}
	write(t, filepath.Join(d.ConfigDir, "config.json"), "{}")
	write(t, filepath.Join(d.ConfigDir, "history.db"), "x")
	write(t, filepath.Join(d.ConfigDir, "notes.txt"), "mine")
	write(t, filepath.Join(d.ConfigDir, "config.json.bak"), "mine too")
	write(t, filepath.Join(d.LogDir, "other.log"), "someone else's")

	if _, err := removeUserData(d, connection.NewMemoryStore()); err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"notes.txt", "config.json.bak"} {
		if !exists(filepath.Join(d.ConfigDir, kept)) {
			t.Errorf("%s was deleted", kept)
		}
	}
	if exists(filepath.Join(d.ConfigDir, "config.json")) || exists(filepath.Join(d.ConfigDir, "history.db")) {
		t.Error("Qryvanta's own files were kept")
	}
	if !exists(filepath.Join(d.LogDir, "other.log")) || !exists(root) {
		t.Error("a folder that is not empty was removed")
	}
}

func TestRemoveUserDataReportsPasswordsItCouldNotDelete(t *testing.T) {
	root := t.TempDir()
	d := UserData{ConfigDir: filepath.Join(root, "cfg"), LogDir: filepath.Join(root, "logs")}
	creds := connection.NewMemoryStore()
	m := connection.NewManager(connection.NewStore(filepath.Join(d.ConfigDir, connection.FileName)), creds, nil)
	if _, err := m.Create(connection.Profile{Name: "prod", Server: "db", Auth: connection.AuthSQL, Username: "u"}, "pw"); err != nil {
		t.Fatal(err)
	}
	creds.FailDelete = errors.New("credential store unavailable")
	_, err := removeUserData(d, creds)
	if err == nil || !errors.Is(err, creds.FailDelete) {
		t.Fatalf("err = %v, want the credential failure", err)
	}
}

func TestFindUserDataCountsConnections(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	c, err := New(Options{ConfigPath: cfg, DisableFileLog: true, DisableHistory: true, Credentials: connection.NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Connections().Create(connection.Profile{Name: "x", Server: "db", Auth: connection.AuthWindows}, ""); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	d, err := FindUserData(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Logs and the WebView2 profile belong to the default install: never touched with --config.
	if d.ConfigDir != dir || d.Connections != 1 || d.WebViewDir != "" || d.LogDir != "" {
		t.Errorf("user data = %+v", d)
	}
}
