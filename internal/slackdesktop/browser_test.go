package slackdesktop

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/syndtr/goleveldb/leveldb"
)

// A profile written the way a keyring-less Linux Chromium writes it: the
// cookie as v11 under the empty password, or v10 under "peanuts".
func TestBrowserCookieWithoutKeyring(t *testing.T) {
	const want = "xoxd-fixture%2Fvalue"
	for name, enc := range map[string][]byte{
		"v10 peanuts":      append([]byte("v10"), cbcEncrypt(t, []byte(want), []byte("peanuts"), 1)...),
		"v11 empty basic":  append([]byte("v11"), cbcEncrypt(t, []byte(want), []byte{}, 1)...),
		"plaintext column": nil,
	} {
		t.Run(name, func(t *testing.T) {
			plain := ""
			if enc == nil {
				plain = want
			}
			db := makeCookieDB(t, plain, enc)
			got, err := BrowserCookie(filepath.Dir(db))
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("cookie = %q, want %q", got, want)
			}
		})
	}
}

func TestBrowserCookieUnderNetwork(t *testing.T) {
	db := makeCookieDB(t, "xoxd-net", nil)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "Network"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(db, filepath.Join(dir, "Network", "Cookies")); err != nil {
		t.Fatal(err)
	}
	got, err := BrowserCookie(dir)
	if err != nil || got != "xoxd-net" {
		t.Errorf("BrowserCookie = %q, %v", got, err)
	}
}

func TestBrowserTokens(t *testing.T) {
	dir := t.TempDir()
	db, err := leveldb.OpenFile(filepath.Join(dir, "Local Storage", "leveldb"), nil)
	if err != nil {
		t.Fatal(err)
	}
	key := append([]byte("_https://app.slack.com\x00\x01"), []byte(localConfigKey)...)
	val := append([]byte{0x01}, []byte(`{"teams":{"T1":{"token":"xoxc-fixture"}}}`)...)
	if err := db.Put(key, val, nil); err != nil {
		t.Fatal(err)
	}
	db.Close()
	got, err := BrowserTokens(dir)
	if err != nil || got["T1"] != "xoxc-fixture" || len(got) != 1 {
		t.Errorf("BrowserTokens = %v, %v", got, err)
	}
}

func touchCookies(t *testing.T, dir string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "Cookies")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestFindTerminalBrowserProfile(t *testing.T) {
	home := t.TempDir()
	env := func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
	noProc := t.TempDir()

	if _, err := findTerminalBrowserProfile(noProc, env); err != ErrBrowserProfileNotFound {
		t.Fatalf("empty home: err = %v", err)
	}

	old := filepath.Join(home, ".config", "terminal-browser-old")
	fresh := filepath.Join(home, ".config", "terminal-browser-8a99193a")
	touchCookies(t, old, time.Now().Add(-time.Hour))
	touchCookies(t, fresh, time.Now())
	if got, err := findTerminalBrowserProfile(noProc, env); err != nil || got != fresh {
		t.Errorf("newest = %q, %v; want %q", got, err, fresh)
	}

	// A running daemon's --user-data-dir wins over recency.
	proc := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proc, "4242"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmdline := "/x/terminal-browser/app/electron/pixel\x00--type=renderer\x00--user-data-dir=" + old + "\x00"
	if err := os.WriteFile(filepath.Join(proc, "4242", "cmdline"), []byte(cmdline), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := findTerminalBrowserProfile(proc, env); err != nil || got != old {
		t.Errorf("running = %q, %v; want %q", got, err, old)
	}
}
