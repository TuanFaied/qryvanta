package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/connection"
)

func TestDataPathsAndRemove(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	creds := connection.NewMemoryStore()
	opts := app.Options{ConfigPath: cfg, DisableFileLog: true, Credentials: creds}
	core, err := app.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.Connections().Create(connection.Profile{Name: "prod", Server: "db", Auth: connection.AuthSQL, Username: "u"}, "s3cret"); err != nil {
		t.Fatal(err)
	}
	_ = core.Close() // the core created history.db next to the config
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not ours"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := cmdData([]string{"paths", "--json"}, opts, &out); err != nil {
		t.Fatal(err)
	}
	var d app.UserData
	if err := json.Unmarshal(out.Bytes(), &d); err != nil || d.ConfigDir != dir || d.Connections != 1 {
		t.Fatalf("paths = %s, %v", out.String(), err)
	}

	// Without --yes nothing is deleted, and the user is told what would be.
	err = cmdData([]string{"remove"}, opts, &bytes.Buffer{})
	if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "passwords") || creds.Len() != 1 {
		t.Fatalf("remove without --yes: %v (credentials left: %d)", err, creds.Len())
	}

	out.Reset()
	if err := cmdData([]string{"remove", "--yes"}, opts, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "Removed 1 saved password(s)") || creds.Len() != 0 {
		t.Errorf("remove: %q (credentials left: %d)", out.String(), creds.Len())
	}
	for _, name := range []string{"config.json", "connections.json", "history.db"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s was kept", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Error("a file that is not Qryvanta's was deleted")
	}
}

func TestDataUsage(t *testing.T) {
	for _, args := range [][]string{{"data"}, {"data", "wipe"}, {"data", "paths", "extra"}, {"data", "remove", "--yes", "extra"}} {
		if code, _, _ := runCLI(t, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}
