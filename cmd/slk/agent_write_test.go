package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gammons/slk/internal/config"
)

// writeOut decodes a write result; blocks stay raw, as slack.Block is
// an interface encoding/json cannot fill, and so does metadata, so its
// exact text (or absence) can be checked.
type writeOut struct {
	agentWriteResult
	Blocks   []json.RawMessage `json:"blocks"`
	Metadata json.RawMessage   `json:"metadata"`
}

// writeRoutes is a fake Slack for the write commands: bob is findable,
// #general is joined, and a self DM exists.
func writeRoutes(extra map[string]func(agentReq) string) map[string]func(agentReq) string {
	routes := map[string]func(agentReq) string{
		"/api/users.conversations": fixed(agentConversations),
		"/cache/T1/users/info":     agentUsersRoute(),
		"/cache/T1/users/search": func(r agentReq) string {
			if strings.Contains(r.body, `"query":"bob"`) {
				return `{"ok":true,"results":[` + userBob + `]}`
			}
			return `{"ok":true,"results":[]}`
		},
		"/api/usergroups.list": fixed(`{"ok":true,"usergroups":[{"id":"S1","handle":"devs","name":"Devs"}]}`),
	}
	for k, v := range extra {
		routes[k] = v
	}
	return routes
}

func TestAgentSend_DryRunTranslatesAndSendsNothing(t *testing.T) {
	f := newAgentFake(t, writeRoutes(nil))
	var res writeOut
	runJSON(t, f.session(t), "", &res, "send", "#general", "hi @bob and @devs, see #general @nobody", "--dry-run")
	if len(f.requests("/api/chat.postMessage")) != 0 {
		t.Fatal("dry run posted a message")
	}
	if !res.DryRun || res.ChannelID != "C1" || res.Method != "chat.postMessage" || len(res.Blocks) != 1 {
		t.Errorf("result = %+v", res)
	}
	for _, want := range []string{"<@U2>", "<!subteam^S1>", "<#C1>"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text %q lacks %s", res.Text, want)
		}
	}
	if strings.Join(res.UnresolvedMentions, ",") != "nobody" {
		t.Errorf("unresolved = %v, want [nobody]", res.UnresolvedMentions)
	}
}

func TestAgentSend_PostsToTheSelfDMAndLinksIt(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/chat.postMessage": fixed(`{"ok":true,"channel":"D2","ts":"1795700000.000100"}`),
	}))
	var res writeOut
	runJSON(t, f.session(t), "*bold* note\n", &res, "send", "@me", "-")
	posts := f.requests("/api/chat.postMessage")
	if len(posts) != 1 {
		t.Fatalf("posts = %d", len(posts))
	}
	p := posts[0].form
	if p.Get("channel") != "D2" || p.Get("text") != "*bold* note" || !strings.Contains(p.Get("blocks"), "rich_text") {
		t.Errorf("chat.postMessage form = %v", p)
	}
	if res.TS != "1795700000.000100" || res.Permalink != "https://acme.slack.com/archives/D2/p1795700000000100" {
		t.Errorf("result = %+v", res)
	}
}

func TestAgentSend_UsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"send", "C1"},
		{"send", "C1", "hi", "there"},
		{"send", "C1", "hi", "--broadcast"},
		{"send", "C1", "hi", "--thread", "soon"},
		{"send", "C1", "   "},
	} {
		if _, _, code := runAgentForTest(t, nil, "", args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}

func TestAgentReply_ThreadsUnderTheParent(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/chat.postMessage": fixed(`{"ok":true,"channel":"C1","ts":"1700000400.000000"}`),
	}))
	var res writeOut
	runJSON(t, f.session(t), "", &res, "reply", "https://acme.slack.com/archives/C1/p1700000301000000?thread_ts=1700000300.000000&cid=C1", "ok", "--broadcast")
	p := f.requests("/api/chat.postMessage")[0].form
	if p.Get("thread_ts") != "1700000300.000000" || p.Get("reply_broadcast") != "true" {
		t.Errorf("form = %v; want the parent's thread, broadcast", p)
	}
	if res.ThreadTS != "1700000300.000000" || !strings.Contains(res.Permalink, "thread_ts=1700000300.000000") {
		t.Errorf("result = %+v", res)
	}
}

func TestAgentReact_StripsColonsAndAcceptsAlreadyReacted(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/reactions.add": fixed(`{"ok":false,"error":"already_reacted"}`),
	}))
	var res writeOut
	runJSON(t, f.session(t), "", &res, "react", "https://acme.slack.com/archives/C1/p1700000300000000", ":tada:")
	add := f.requests("/api/reactions.add")
	if len(add) != 1 || add[0].form.Get("name") != "tada" || add[0].form.Get("timestamp") != "1700000300.000000" {
		t.Fatalf("reactions.add = %+v", add)
	}
	if !res.OK || res.Emoji != "tada" {
		t.Errorf("result = %+v", res)
	}
}

func TestAgentDelete_RefusesSomeoneElsesMessage(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/conversations.replies": fixed(`{"ok":true,"messages":[{"ts":"1700000300.000000","user":"U2","text":"bob's"}]}`),
	}))
	for _, args := range [][]string{
		{"delete", "https://acme.slack.com/archives/C1/p1700000300000000"},
		{"edit", "https://acme.slack.com/archives/C1/p1700000300000000", "mine now"},
	} {
		_, stderr, code := runAgentForTest(t, f.session(t), "", args...)
		if code != 1 || decodeAgentError(t, stderr).Kind != "refused" {
			t.Errorf("%s: exit %d, %s", args[0], code, stderr)
		}
	}
	if len(f.requests("/api/chat.delete"))+len(f.requests("/api/chat.update")) != 0 {
		t.Error("a refused command reached chat.delete or chat.update")
	}
}

func TestAgentDelete_OwnMessage(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/conversations.replies": fixed(`{"ok":true,"messages":[{"ts":"1700000300.000000","user":"U1","text":"mine"}]}`),
		"/api/chat.delete":           fixed(`{"ok":true,"channel":"D2","ts":"1700000300.000000"}`),
	}))
	link := "https://acme.slack.com/archives/D2/p1700000300000000"
	var res writeOut
	runJSON(t, f.session(t), "", &res, "delete", link, "--dry-run")
	if !res.DryRun || len(f.requests("/api/chat.delete")) != 0 {
		t.Fatalf("dry run: %+v, %d deletes", res, len(f.requests("/api/chat.delete")))
	}
	runJSON(t, f.session(t), "", &res, "delete", link)
	del := f.requests("/api/chat.delete")
	if len(del) != 1 || del[0].form.Get("channel") != "D2" || del[0].form.Get("ts") != "1700000300.000000" {
		t.Errorf("chat.delete = %+v", del)
	}
	if r := f.requests("/api/conversations.replies")[0].form; r.Get("oldest") != "1700000300.000000" || r.Get("latest") != "1700000300.000000" {
		t.Errorf("own-message check asked for %v; want exactly that ts", r)
	}
}

func TestAgentEdit_OwnMessageTranslatesMentions(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/conversations.replies": fixed(`{"ok":true,"messages":[{"ts":"1700000301.000000","user":"U1","text":"old","thread_ts":"1700000300.000000"}]}`),
		"/api/chat.update":           fixed(`{"ok":true,"channel":"D2","ts":"1700000301.000000","text":"x"}`),
	}))
	var res writeOut
	runJSON(t, f.session(t), "", &res, "edit", "https://acme.slack.com/archives/D2/p1700000301000000?thread_ts=1700000300.000000&cid=D2", "now with @bob")
	up := f.requests("/api/chat.update")
	if len(up) != 1 || up[0].form.Get("ts") != "1700000301.000000" || !strings.Contains(up[0].form.Get("text"), "<@U2>") {
		t.Fatalf("chat.update = %+v", up)
	}
	if r := f.requests("/api/conversations.replies")[0].form; r.Get("ts") != "1700000300.000000" {
		t.Errorf("own-message check read thread %q, want the reply's thread", r.Get("ts"))
	}
	if res.Action != "edit" || res.ThreadTS != "1700000300.000000" {
		t.Errorf("result = %+v", res)
	}
}

func TestAtWords(t *testing.T) {
	got := atWords("hi @bob, mail a@b.com, <@U1>, @here @Bob. @taras.w! url/@x")
	if strings.Join(got, "|") != "bob|taras.w" {
		t.Errorf("atWords = %q, want bob and taras.w once each", got)
	}
}

// linkifySession is a write session whose [agent] config links acme
// repos and the EXP Linear team.
func linkifySession(t *testing.T, f *agentFake) *agentSession {
	t.Helper()
	s := f.session(t)
	s.cfg.Agent = config.Agent{GitHubOrg: "acme", LinearWorkspace: "acmeco", LinearTeams: []string{"EXP"}}
	return s
}

func TestAgentSend_LinkifiesReferences(t *testing.T) {
	f := newAgentFake(t, writeRoutes(nil))
	var res writeOut
	runJSON(t, linkifySession(t, f), "", &res, "send", "#general",
		"fixed frontend#9673 and EXP-61, not `EXP-2` or https://linear.app/acmeco/issue/EXP-3", "--dry-run")
	for _, want := range []string{
		"<https://github.com/acme/frontend/issues/9673|frontend#9673>",
		"<https://linear.app/acmeco/issue/EXP-61|EXP-61>",
		"`EXP-2`",
	} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text %q lacks %s", res.Text, want)
		}
	}
	if strings.Contains(res.Text, "issue/EXP-2") || strings.Count(res.Text, "issue/EXP-3") != 1 {
		t.Errorf("text %q linked inside code or a URL", res.Text)
	}
	if len(res.Links) != 2 || res.Links[0].Text != "frontend#9673" || res.Links[1].URL != "https://linear.app/acmeco/issue/EXP-61" {
		t.Errorf("links = %+v", res.Links)
	}
}

func TestAgentSend_NoLinkify(t *testing.T) {
	f := newAgentFake(t, writeRoutes(nil))
	var res writeOut
	runJSON(t, linkifySession(t, f), "", &res, "send", "#general", "fixed frontend#9673 and EXP-61", "--dry-run", "--no-linkify")
	if res.Text != "fixed frontend#9673 and EXP-61" || len(res.Links) != 0 {
		t.Errorf("text %q, links %+v; want both untouched", res.Text, res.Links)
	}
}

func TestAgentReply_PostsLinkifiedText(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/chat.postMessage": fixed(`{"ok":true,"channel":"C1","ts":"1700000400.000000"}`),
	}))
	var res writeOut
	runJSON(t, linkifySession(t, f), "", &res, "reply", "https://acme.slack.com/archives/C1/p1700000300000000", "merged in gammons/slk#2, thanks @bob")
	p := f.requests("/api/chat.postMessage")[0].form
	if !strings.Contains(p.Get("text"), "<https://github.com/gammons/slk/issues/2|gammons/slk#2>") || !strings.Contains(p.Get("text"), "<@U2>") {
		t.Errorf("posted text = %q", p.Get("text"))
	}
	if !strings.Contains(p.Get("blocks"), `"url":"https://github.com/gammons/slk/issues/2"`) {
		t.Errorf("blocks = %s; want a link element", p.Get("blocks"))
	}
}

// agentTestMetadata is a --metadata value. Its numbers must reach Slack
// as written, digits and all.
const agentTestMetadata = `{"event_type": "saturn_ask", "event_payload": {"v": 1, "id": "R-1", "big": 12345678901234567890, "f": 1.50, "nested": {"ok": true}}}`

// agentTestMetadataWire is agentTestMetadata as chat.postMessage and
// chat.update send it, and as the write result prints it (compacted).
const agentTestMetadataWire = `{"event_type":"saturn_ask","event_payload":{"big":12345678901234567890,"f":1.50,"id":"R-1","nested":{"ok":true},"v":1}}`

// metadataOfSize is a valid --metadata value exactly n bytes long.
func metadataOfSize(n int) string {
	const prefix, suffix = `{"event_type":"ok","event_payload":{"pad":"`, `"}}`
	return prefix + strings.Repeat("x", n-len(prefix)-len(suffix)) + suffix
}

func TestAgentSend_MetadataGoesOnThePost(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/chat.postMessage": fixed(`{"ok":true,"channel":"D2","ts":"1795700000.000100"}`),
	}))
	var res, plain writeOut
	runJSON(t, f.session(t), "ask\n", &res, "send", "@me", "-", "--metadata", agentTestMetadata)
	runJSON(t, f.session(t), "", &plain, "send", "@me", "no metadata")
	posts := f.requests("/api/chat.postMessage")
	if len(posts) != 2 {
		t.Fatalf("posts = %d", len(posts))
	}
	if got := posts[0].form.Get("metadata"); got != agentTestMetadataWire {
		t.Errorf("metadata = %s\nwant       %s", got, agentTestMetadataWire)
	}
	if got := compactJSON(t, res.Metadata); got != agentTestMetadataWire || res.TS != "1795700000.000100" {
		t.Errorf("result metadata = %s, ts %q", got, res.TS)
	}
	if _, ok := posts[1].form["metadata"]; ok || plain.Metadata != nil {
		t.Errorf("a send without --metadata sent or printed metadata: form %v, result %s", posts[1].form, plain.Metadata)
	}
}

func TestAgentSend_DryRunPrintsMetadataAndSendsNothing(t *testing.T) {
	f := newAgentFake(t, writeRoutes(nil))
	var res writeOut
	runJSON(t, f.session(t), "", &res, "send", "#general", "ask", "--metadata", agentTestMetadata, "--dry-run")
	if len(f.requests("/api/chat.postMessage")) != 0 {
		t.Fatal("dry run posted a message")
	}
	if got := compactJSON(t, res.Metadata); !res.DryRun || got != agentTestMetadataWire {
		t.Errorf("dry run %v, metadata %s", res.DryRun, got)
	}
}

func TestAgentReply_MetadataGoesOnTheThreadPost(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/chat.postMessage": fixed(`{"ok":true,"channel":"C1","ts":"1700000400.000000"}`),
	}))
	var res writeOut
	runJSON(t, f.session(t), "", &res, "reply", "https://acme.slack.com/archives/C1/p1700000300000000", "--metadata", agentTestMetadata, "on it")
	p := f.requests("/api/chat.postMessage")[0].form
	if p.Get("thread_ts") != "1700000300.000000" || p.Get("metadata") != agentTestMetadataWire {
		t.Errorf("form = %v; want the thread and the metadata", p)
	}
	if got := compactJSON(t, res.Metadata); got != agentTestMetadataWire {
		t.Errorf("result metadata = %s", got)
	}
}

// edit sends metadata only when given: chat.update without the field
// keeps the message's metadata, with it replaces it.
func TestAgentEdit_MetadataIsSentOnlyWhenGiven(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/conversations.replies": fixed(`{"ok":true,"messages":[{"ts":"1700000300.000000","user":"U1","text":"old"}]}`),
		"/api/chat.update":           fixed(`{"ok":true,"channel":"D2","ts":"1700000300.000000","text":"x"}`),
	}))
	link := "https://acme.slack.com/archives/D2/p1700000300000000"
	var res, plain writeOut
	runJSON(t, f.session(t), "", &res, "edit", link, "answered", "--metadata", agentTestMetadata)
	runJSON(t, f.session(t), "", &plain, "edit", link, "answered again")
	up := f.requests("/api/chat.update")
	if len(up) != 2 {
		t.Fatalf("chat.update calls = %d", len(up))
	}
	if got := up[0].form.Get("metadata"); got != agentTestMetadataWire {
		t.Errorf("metadata = %s", got)
	}
	if got := compactJSON(t, res.Metadata); got != agentTestMetadataWire || res.Method != "chat.update" {
		t.Errorf("result = %+v, metadata %s", res.agentWriteResult, got)
	}
	if _, ok := up[1].form["metadata"]; ok {
		t.Errorf("edit without --metadata sent %q; it must leave the message's metadata alone", up[1].form.Get("metadata"))
	}
}

func TestAgentWrite_MetadataAtTheLimitsIsAccepted(t *testing.T) {
	f := newAgentFake(t, writeRoutes(nil))
	for _, value := range []string{
		metadataOfSize(agentMetadataMaxBytes),
		`{"event_type":"a` + strings.Repeat("z0_", 21) + `","event_payload":{}}`, // a 64-character event_type
	} {
		var res writeOut
		runJSON(t, f.session(t), "", &res, "send", "#general", "hi", "--metadata", value, "--dry-run")
		if got := compactJSON(t, res.Metadata); got != value {
			t.Errorf("metadata = %.80s…, want the value given", got)
		}
	}
}

// A bad --metadata is a usage error found before anything connects (the
// nil session fails the test if a command opens one), so nothing is sent.
func TestAgentWrite_BadMetadataIsAUsageError(t *testing.T) {
	for _, bad := range []string{
		``,
		`not json`,
		`{"event_type":"ok","event_payload":{}} trailing`,
		`[]`,
		`"saturn_ask"`,
		`null`,
		`{"event_payload":{}}`,
		`{"event_type":"ok"}`,
		`{"event_type":5,"event_payload":{}}`,
		`{"event_type":"Saturn_ask","event_payload":{}}`,
		`{"event_type":"saturn-ask","event_payload":{}}`,
		`{"event_type":"1st","event_payload":{}}`,
		`{"event_type":"_ask","event_payload":{}}`,
		`{"event_type":"a` + strings.Repeat("b", 64) + `","event_payload":{}}`,
		`{"event_type":"ok","event_payload":[]}`,
		`{"event_type":"ok","event_payload":"R-1"}`,
		`{"event_type":"ok","event_payload":null}`,
		`{"event_type":"ok","event_payload":{},"text":"hi"}`,
		metadataOfSize(agentMetadataMaxBytes + 1),
		// Over the limit as given, though tiny once compacted.
		`{"event_type":"ok","event_payload":{}}` + strings.Repeat(" ", agentMetadataMaxBytes),
		// 744 bytes as given, over 4000 once each < is escaped to \u003c.
		`{"event_type":"ok","event_payload":{"h":"` + strings.Repeat("<", 700) + `"}}`,
	} {
		for _, args := range [][]string{
			{"send", "C1", "hi", "--metadata", bad},
			{"reply", "https://acme.slack.com/archives/C1/p1700000300000000", "hi", "--metadata", bad},
			{"edit", "https://acme.slack.com/archives/C1/p1700000300000000", "hi", "--metadata", bad},
		} {
			_, stderr, code := runAgentForTest(t, nil, "", args...)
			if e := decodeAgentError(t, stderr); code != 2 || e.Kind != "usage" || !strings.Contains(e.Message, "--metadata") {
				t.Errorf("%s --metadata %.60q: exit %d, %+v", args[0], bad, code, e)
			}
		}
	}
}

func TestAgentEdit_Linkifies(t *testing.T) {
	f := newAgentFake(t, writeRoutes(map[string]func(agentReq) string{
		"/api/conversations.replies": fixed(`{"ok":true,"messages":[{"ts":"1700000300.000000","user":"U1","text":"old"}]}`),
	}))
	var res writeOut
	runJSON(t, linkifySession(t, f), "", &res, "edit", "https://acme.slack.com/archives/D2/p1700000300000000", "see EXP-7", "--dry-run")
	if !strings.Contains(res.Text, "<https://linear.app/acmeco/issue/EXP-7|EXP-7>") || len(res.Links) != 1 {
		t.Errorf("text %q, links %+v", res.Text, res.Links)
	}
}
