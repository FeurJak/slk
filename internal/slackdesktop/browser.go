package slackdesktop

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The browser-profile reader takes the same two values the desktop reader
// does, the `d` cookie and the per-team xoxc tokens of localConfig_v2, from
// the profile of a Chromium-based browser instead of the Slack app: by default
// terminal-browser's, so a headless box can sign in with one command after
// signing in to app.slack.com in it.

// ErrBrowserProfileNotFound means no browser profile with a Cookies database
// was found.
var ErrBrowserProfileNotFound = errors.New("no terminal-browser profile found (pass --profile DIR)")

// browserPasswords are the Safe Storage keys a Linux Chromium uses when it has
// no keyring: v10 values always use "peanuts" (decryptCookieValue handles that
// without asking), and v11 values written with the basic store use the empty
// password. Electron apps other than Slack (terminal-browser) store their key
// under their own name, which the Slack keyring lookup would not find.
func browserPasswords() ([][]byte, error) {
	return [][]byte{{}, []byte("peanuts")}, nil
}

// cookieDBPath finds the Cookies database of a Chromium profile directory:
// newer Chromium keeps it under Network/, older at the top level.
func cookieDBPath(dir string) string {
	for _, p := range []string{filepath.Join(dir, "Network", "Cookies"), filepath.Join(dir, "Cookies")} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(dir, "Cookies")
}

// BrowserCookie reads and decrypts the Slack `d` cookie from the Chromium
// profile directory dir. The database is copied first, so a running browser
// holding it open (or locked) does not matter.
func BrowserCookie(dir string) (string, error) {
	return cookieFromDB(runtime.GOOS, cookieDBPath(dir), browserPasswords)
}

// BrowserTokens reads the team ID → xoxc token map from the Local Storage of
// the Chromium profile directory dir.
func BrowserTokens(dir string) (map[string]string, error) {
	return tokensInProfile(dir)
}

// TerminalBrowserProfile returns terminal-browser's profile directory: the
// --user-data-dir of the running daemon when there is one, else the most
// recently used terminal-browser* directory under the config and data dirs
// that holds a Cookies database.
func TerminalBrowserProfile() (string, error) {
	return findTerminalBrowserProfile("/proc", os.Getenv)
}

func findTerminalBrowserProfile(procRoot string, getenv func(string) string) (string, error) {
	if dir := runningProfile(procRoot); dir != "" && hasCookies(dir) {
		return dir, nil
	}
	home := getenv("HOME")
	var roots []string
	if x := getenv("XDG_CONFIG_HOME"); x != "" {
		roots = append(roots, x)
	}
	roots = append(roots, filepath.Join(home, ".config"))
	if x := getenv("XDG_DATA_HOME"); x != "" {
		roots = append(roots, x)
	}
	roots = append(roots, filepath.Join(home, ".local", "share"))

	best, bestTime := "", int64(0)
	for _, root := range roots {
		matches, _ := filepath.Glob(filepath.Join(root, "terminal-browser*"))
		for _, m := range matches {
			for _, dir := range []string{m, filepath.Join(m, "profile"), filepath.Join(m, "Default")} {
				info, err := os.Stat(cookieDBPath(dir))
				if err != nil {
					continue
				}
				if t := info.ModTime().UnixNano(); t > bestTime {
					best, bestTime = dir, t
				}
			}
		}
	}
	if best == "" {
		return "", ErrBrowserProfileNotFound
	}
	return best, nil
}

func hasCookies(dir string) bool {
	_, err := os.Stat(cookieDBPath(dir))
	return err == nil
}

// runningProfile scans procRoot for a terminal-browser process started with
// --user-data-dir and returns that directory, or "".
func runningProfile(procRoot string) string {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() || strings.TrimLeft(e.Name(), "0123456789") != "" {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "cmdline"))
		if err != nil || !bytes.Contains(cmdline, []byte("terminal-browser")) {
			continue
		}
		for _, arg := range bytes.Split(cmdline, []byte{0}) {
			if v, ok := strings.CutPrefix(string(arg), "--user-data-dir="); ok && v != "" {
				return v
			}
		}
	}
	return ""
}
