package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/TuanFaied/qryvanta/internal/config"
	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/logging"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

// UserData describes what Qryvanta keeps for the current OS user, outside the program files.
// The Windows uninstaller removes it only when the user asks (qryvanta-cli data remove).
type UserData struct {
	// ConfigDir holds config.json, connections.json and the history database.
	ConfigDir string `json:"configDir"`
	// LogDir holds the log files, and WebViewDir the desktop app's WebView2 profile (window
	// layout and caches). Both are empty when a config file other than the default is used:
	// they belong to the default install, whatever config a command was given.
	LogDir     string `json:"logDir"`
	WebViewDir string `json:"webViewDir"`
	// Connections counts the saved connection profiles; their passwords are in the OS
	// credential store, as generic credentials named Qryvanta:connection:<id>.
	Connections int `json:"connections"`
}

// userDataLocations finds the user data for the config file at configPath (empty: the default).
func userDataLocations(configPath string) (UserData, error) {
	defaultConfig := configPath == ""
	if defaultConfig {
		p, err := config.DefaultPath()
		if err != nil {
			return UserData{}, err
		}
		configPath = p
	}
	d := UserData{ConfigDir: filepath.Dir(configPath)}
	if !defaultConfig {
		return d, nil
	}
	logs, err := logging.DefaultDir()
	if err != nil {
		return UserData{}, err
	}
	d.LogDir = logs
	// Wails puts the WebView2 profile in %AppData%\<executable name>.
	if dir, err := os.UserConfigDir(); err == nil {
		d.WebViewDir = filepath.Join(dir, "qryvanta.exe")
	}
	return d, nil
}

// FindUserData reports where the user data of the config file at configPath (empty: the
// default) is, and how many connections are saved.
func FindUserData(configPath string) (UserData, error) {
	d, err := userDataLocations(configPath)
	if err != nil {
		return UserData{}, err
	}
	profiles, err := connection.NewStore(filepath.Join(d.ConfigDir, connection.FileName)).Load()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return d, err
	}
	d.Connections = len(profiles)
	return d, nil
}

// RemovedUserData reports what RemoveUserData deleted.
type RemovedUserData struct {
	Passwords int      `json:"passwords"`
	Files     []string `json:"files"`
	Dirs      []string `json:"dirs"`
}

// RemoveUserData deletes the current user's Qryvanta data: the saved passwords of every
// connection (from creds), the config and connections files, the history database (and files
// moved aside), the logs and, for the default config, the WebView2 profile. Only files
// Qryvanta writes are deleted, and a directory only once it is empty, so a config file kept
// among other files (--config) never takes them with it. Qryvanta must not be running.
func RemoveUserData(configPath string, creds connection.CredentialStore) (RemovedUserData, error) {
	d, err := userDataLocations(configPath)
	if err != nil {
		return RemovedUserData{}, err
	}
	return removeUserData(d, creds)
}

func removeUserData(d UserData, creds connection.CredentialStore) (RemovedUserData, error) {
	var out RemovedUserData
	var errs []error

	// Passwords first: they are the most sensitive, and need the profile IDs from the file.
	profiles, err := connection.NewStore(filepath.Join(d.ConfigDir, connection.FileName)).Load()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return out, fmt.Errorf("read the connections, to find their passwords: %w", err)
	}
	for _, p := range profiles {
		// Deleted for every profile, in case one changed authentication; counted for those that
		// use a password.
		if err := creds.Delete(p.ID); err != nil {
			errs = append(errs, fmt.Errorf("delete the password of %q: %w", p.Name, err))
			continue
		}
		if p.UsesPassword() {
			out.Passwords++
		}
	}

	remove := func(path string) {
		err := os.Remove(path)
		switch {
		case err == nil:
			out.Files = append(out.Files, path)
		case errors.Is(err, fs.ErrNotExist):
		default:
			errs = append(errs, fmt.Errorf("delete %s: %w (is Qryvanta still running?)", path, err))
		}
	}
	removeMatching := func(dir string, keep func(name string) bool) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			return
		}
		for _, e := range entries {
			if !e.IsDir() && keep(e.Name()) {
				remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	removeDirIfEmpty := func(dir string) {
		if err := os.Remove(dir); err == nil {
			out.Dirs = append(out.Dirs, dir)
		}
	}

	removeMatching(d.ConfigDir, isConfigFile)
	removeDirIfEmpty(d.ConfigDir)
	if d.LogDir != "" {
		removeMatching(d.LogDir, func(name string) bool { return strings.HasPrefix(name, logging.FileName) })
		removeDirIfEmpty(d.LogDir)
		removeDirIfEmpty(filepath.Dir(d.LogDir)) // %LocalAppData%\Qryvanta
	}
	if d.WebViewDir != "" {
		if _, err := os.Stat(d.WebViewDir); err == nil {
			if err := os.RemoveAll(d.WebViewDir); err != nil {
				errs = append(errs, fmt.Errorf("delete %s: %w (is Qryvanta still running?)", d.WebViewDir, err))
			} else {
				out.Dirs = append(out.Dirs, d.WebViewDir)
			}
		}
	}
	return out, errors.Join(errs...)
}

// isConfigFile reports whether name is a file Qryvanta writes in its config directory.
func isConfigFile(name string) bool {
	switch {
	case name == config.FileName, name == connection.FileName, name == config.WindowStateFile:
		return true
	case strings.HasPrefix(name, config.FileName+".invalid-"):
		return true // a config moved aside at startup
	case strings.HasPrefix(name, storage.FileName):
		return true // history.db, -wal, -shm, and .broken-<time>
	case strings.HasSuffix(name, ".tmp") && (strings.HasPrefix(name, "."+config.FileName) || strings.HasPrefix(name, "."+connection.FileName)):
		return true // a write interrupted before its rename
	}
	return false
}
