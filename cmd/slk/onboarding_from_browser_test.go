package main

import (
	"errors"
	"strings"
	"testing"

	slackclient "github.com/gammons/slk/internal/slack"
	"github.com/gammons/slk/internal/slackdesktop"
)

func TestProfileLoginSavesAcceptedWorkspaces(t *testing.T) {
	var saved []slackclient.Token
	p := profileLogin{
		cookie: func(string) (string, error) { return "xoxd-fixture", nil },
		tokens: func(string) (map[string]string, error) {
			return map[string]string{"T1": "xoxc-one", "T2": "xoxc-two", "T3": "xoxc-bad"}, nil
		},
		auth: func(token, cookie string) (slackclient.Token, error) {
			if token == "xoxc-bad" {
				return slackclient.Token{}, errors.New("invalid_auth")
			}
			id := map[string]string{"xoxc-one": "T1", "xoxc-two": "T2"}[token]
			return slackclient.Token{AccessToken: token, Cookie: cookie, TeamID: id, TeamName: id + "-name", Domain: strings.ToLower(id)}, nil
		},
		pick: func(toks []slackclient.Token) ([]slackclient.Token, error) { return toks, nil },
		save: func(tok slackclient.Token) error { saved = append(saved, tok); return nil },
	}
	n, err := p.run("/profile", newOnboardingStyles())
	if err != nil || n != 2 {
		t.Fatalf("run = %d, %v; want 2, nil", n, err)
	}
	for i, want := range []string{"T1", "T2"} {
		if saved[i].TeamID != want || saved[i].Source != slackclient.TokenSourceBrowser || saved[i].Cookie != "xoxd-fixture" {
			t.Errorf("saved[%d] = %+v", i, saved[i])
		}
	}
}

func TestProfileLoginNothingAccepted(t *testing.T) {
	p := profileLogin{
		cookie: func(string) (string, error) { return "xoxd-x", nil },
		tokens: func(string) (map[string]string, error) { return map[string]string{"T1": "xoxc-x"}, nil },
		auth: func(string, string) (slackclient.Token, error) {
			return slackclient.Token{}, errors.New("invalid_auth")
		},
		pick: func(toks []slackclient.Token) ([]slackclient.Token, error) { t.Fatal("pick called"); return nil, nil },
		save: func(slackclient.Token) error { t.Fatal("save called"); return nil },
	}
	if _, err := p.run("/profile", newOnboardingStyles()); !errors.Is(err, errNoBrowserWorkspace) {
		t.Errorf("err = %v, want errNoBrowserWorkspace", err)
	}
}

func TestProfileLoginReadErrors(t *testing.T) {
	p := profileLogin{
		cookie: func(string) (string, error) { return "", slackdesktop.ErrCookieDBMissing },
	}
	if _, err := p.run("/profile", newOnboardingStyles()); !errors.Is(err, slackdesktop.ErrCookieDBMissing) {
		t.Errorf("err = %v", err)
	}
}

func TestMaskSecret(t *testing.T) {
	for in, want := range map[string]string{"xoxc-123456": "xoxc-…", "abc": "…", "": "…"} {
		if got := maskSecret(in); got != want {
			t.Errorf("maskSecret(%q) = %q, want %q", in, got, want)
		}
	}
}
