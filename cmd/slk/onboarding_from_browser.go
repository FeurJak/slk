package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"charm.land/huh/v2"
	"golang.org/x/term"

	slackclient "github.com/gammons/slk/internal/slack"
	"github.com/gammons/slk/internal/slackdesktop"
)

// The --from-browser flow signs in with the session of a browser already
// signed in to app.slack.com on this machine, by default terminal-browser's:
// on a headless box that makes sign-in one command, with no cURL to copy. It
// reads what the paste flow asks for (the d cookie and each team's xoxc
// token) from the profile on disk, checks each with auth.test, and saves the
// ones the user picks exactly as the paste flow does, as browser-session
// tokens that startup re-minting leaves alone.

// profileLogin is that flow with its I/O injected, for tests.
type profileLogin struct {
	cookie func(dir string) (string, error)
	tokens func(dir string) (map[string]string, error)
	// auth checks a token with Slack and returns the record to save.
	auth func(token, cookie string) (slackclient.Token, error)
	// pick chooses which of the checked workspaces to save.
	pick func([]slackclient.Token) ([]slackclient.Token, error)
	save func(slackclient.Token) error
}

var errNoBrowserWorkspace = errors.New("slack accepted none of the browser profile's sessions")

// maskSecret shows only the kind of a token or cookie ("xoxc-…"), never any
// of the value that makes it a credential.
func maskSecret(s string) string {
	if len(s) < 5 {
		return "…"
	}
	return s[:5] + "…"
}

// run reads the session from dir and saves the chosen workspaces, returning
// how many were saved.
func (p profileLogin) run(dir string, st onboardingStyles) (int, error) {
	cookie, err := p.cookie(dir)
	if err != nil {
		fmt.Println(st.errorText.Render("  " + browserProfileErrorMessage(err)))
		return 0, err
	}
	tokens, err := p.tokens(dir)
	if err != nil {
		fmt.Println(st.errorText.Render("  " + browserProfileErrorMessage(err)))
		return 0, err
	}
	teamIDs := make([]string, 0, len(tokens))
	for id := range tokens {
		teamIDs = append(teamIDs, id)
	}
	sort.Strings(teamIDs)
	fmt.Println(st.dim.Render(fmt.Sprintf("  Found cookie %s and %d workspace token(s).", maskSecret(cookie), len(teamIDs))))

	fmt.Println(st.step.Render("Checking with Slack..."))
	var ok []slackclient.Token
	for _, id := range teamIDs {
		tok, err := p.auth(tokens[id], cookie)
		if err != nil {
			fmt.Println(st.errorText.Render(fmt.Sprintf("  %s (%s): Slack refused the session: %v", id, maskSecret(tokens[id]), err)))
			continue
		}
		// Marked so that startup re-minting never swaps it for the desktop
		// app's session, which may belong to another account.
		tok.Source = slackclient.TokenSourceBrowser
		fmt.Println(st.dim.Render(fmt.Sprintf("  %s  (%s.slack.com, %s)", tok.TeamName, tok.Domain, tok.TeamID)))
		ok = append(ok, tok)
	}
	if len(ok) == 0 {
		return 0, errNoBrowserWorkspace
	}

	chosen, err := p.pick(ok)
	if err != nil {
		return 0, err
	}
	for _, tok := range chosen {
		if err := p.save(tok); err != nil {
			return 0, err
		}
	}
	return len(chosen), nil
}

// addWorkspaceFromBrowserProfile runs the --from-browser flow against the
// profile at dir (terminal-browser's when dir is "").
func addWorkspaceFromBrowserProfile(dir string) error {
	st := newOnboardingStyles()
	tokenStore := slackclient.NewTokenStore(filepath.Join(xdgData(), "tokens"))

	fmt.Println()
	fmt.Println(st.title.Render("slk -- Add Workspace from browser"))
	if dir == "" {
		var err error
		if dir, err = slackdesktop.TerminalBrowserProfile(); err != nil {
			fmt.Println(st.errorText.Render("  " + browserProfileErrorMessage(err)))
			return err
		}
	}
	fmt.Println(st.subtitle.Render("Reading the Slack session from " + dir))

	login := profileLogin{
		cookie: slackdesktop.BrowserCookie,
		tokens: slackdesktop.BrowserTokens,
		auth:   authBrowserSession,
		pick:   pickProfileWorkspaces(term.IsTerminal(int(os.Stdin.Fd()))),
		save:   func(tok slackclient.Token) error { return saveWorkspace(tokenStore, tok, st) },
	}
	n, err := login.run(dir, st)
	if err != nil {
		return err
	}
	fmt.Println()
	fmt.Println(st.success.Render(fmt.Sprintf("  %d workspace(s) added!", n)))
	fmt.Println(st.dim.Render("  This session lasts as long as the browser's. When Slack signs it out, sign in"))
	fmt.Println(st.dim.Render("  again in the browser and rerun slk --add-workspace --from-browser."))
	fmt.Println(st.dim.Render("  Run ") + st.step.Render("slk") + st.dim.Render(" to start."))
	fmt.Println()
	return nil
}

// pickProfileWorkspaces asks which workspaces to add (all selected) when
// there is a terminal and a choice to make; otherwise it takes them all.
func pickProfileWorkspaces(interactive bool) func([]slackclient.Token) ([]slackclient.Token, error) {
	return func(toks []slackclient.Token) ([]slackclient.Token, error) {
		if !interactive || len(toks) < 2 {
			return toks, nil
		}
		var opts []huh.Option[string]
		chosen := make([]string, 0, len(toks))
		for _, t := range toks {
			opts = append(opts, huh.NewOption(fmt.Sprintf("%s  (%s.slack.com)", t.TeamName, t.Domain), t.TeamID))
			chosen = append(chosen, t.TeamID)
		}
		rows := min(len(toks), 12)
		form := huh.NewForm(huh.NewGroup(
			huh.NewMultiSelect[string]().
				Title("Workspaces to add").
				Description("All selected by default; space to toggle, enter to confirm.").
				Options(opts...).
				Value(&chosen).
				Height(rows + 4),
		)).WithTheme(huh.ThemeFunc(huh.ThemeDracula))
		if err := form.Run(); err != nil {
			return nil, fmt.Errorf("form cancelled")
		}
		keep := map[string]bool{}
		for _, id := range chosen {
			keep[id] = true
		}
		var out []slackclient.Token
		for _, t := range toks {
			if keep[t.TeamID] {
				out = append(out, t)
			}
		}
		return out, nil
	}
}

// browserProfileErrorMessage maps a profile read error to what to do next.
func browserProfileErrorMessage(err error) string {
	switch {
	case errors.Is(err, slackdesktop.ErrBrowserProfileNotFound):
		return "No terminal-browser profile found. Sign in to https://app.slack.com in terminal-browser, or pass --profile DIR."
	case errors.Is(err, slackdesktop.ErrCookieDBMissing):
		return "That profile has no Slack session cookie. Sign in to https://app.slack.com in the browser, then retry."
	case errors.Is(err, slackdesktop.ErrNotSignedIn):
		return "That profile has no Slack workspace tokens. Open https://app.slack.com in the browser (let a workspace load), then retry."
	case errors.Is(err, slackdesktop.ErrDecryptFailed), errors.Is(err, slackdesktop.ErrNoSecretService):
		return "Could not decrypt the browser's Slack cookie: " + err.Error() +
			". slk reads profiles whose cookies use Chromium's built-in key (no keyring)."
	default:
		return "Could not read the browser profile: " + err.Error()
	}
}
