package hookcmd

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"claude-dispatcher/internal/ask"
	"claude-dispatcher/internal/state"
)

// The report: expo-sdk-58-ios27 ended its turn at 13:10 on "May I restart
// Colima on ci-runner-2 once its current job finishes?", and sat at its empty
// prompt reading "running · session started". Its event log: Stop 13:10:25,
// Notification:idle_prompt 13:11:25, SubagentStop 14:05:25, SessionStart
// 14:05:26 — and the transcript carries a compact_boundary at that second,
// "Compacted while idle, before the prompt cache expired". claude 2.1.333 runs
// the SessionStart hooks after a compaction with source "compact", and the
// status machine read it as a session starting: working, the question wiped.
// The same afternoon four more dispatchers waiting on the human read "session
// started", each with a SessionStart about an hour after its idle prompt.
func TestACompactionIsNotANewSession(t *testing.T) {
	if got := eventFor("SessionStart", hookInput{Source: "compact"}); got != state.EventCompact {
		t.Errorf("a compaction's SessionStart reads as %q, want %q", got, state.EventCompact)
	}
	// Every other source really is a session (re)starting: a launch, a
	// `claude --resume` (which Resume and swap rely on to put the row back to
	// working), a /clear. And no other event has a source to be renamed by.
	for _, src := range []string{"startup", "resume", "clear", ""} {
		if got := eventFor("SessionStart", hookInput{Source: src}); got != "SessionStart" {
			t.Errorf("source %q reads as %q, want SessionStart", src, got)
		}
	}
	if got := eventFor("Stop", hookInput{Source: "compact"}); got != "Stop" {
		t.Errorf("a Stop carrying a source reads as %q", got)
	}
}

// Whatever the record said before the compaction is still true after it, on
// every status a compaction can land on: a turn that ended on a question, a
// menu still up, a turn still running with its background agents, a shipped
// record.
func TestACompactionLeavesTheRecordAsItWas(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	since := time.Now().Add(-55 * time.Minute)
	const said = "I've told the #1029 session.\n\nMay I restart Colima on ci-runner-2 once its current job finishes?"
	cases := map[string]*state.Dispatch{
		"a turn that ended on a question": {
			ID: "a", Status: state.StatusNeedsInput, StatusReason: state.ReasonTurnComplete,
			SessionID: "s", Said: said, WaitingSince: &since,
		},
		"a question menu": {
			ID: "b", Status: state.StatusBlocked, StatusReason: state.ReasonQuestion, SessionID: "s",
			Menus: []state.Menu{{Tool: state.QuestionTool, At: since}},
		},
		"a turn with background agents": {
			ID: "c", Status: state.StatusWorking, StatusReason: "waiting on 2 background tasks",
			SessionID: "s", WaitingOnTasks: true,
			Subagents: []state.Subagent{{ID: "bg", Type: "general-purpose", StartedAt: since}},
		},
		"a shipped record": {ID: "d", Status: state.StatusDone, SessionID: "s"},
	}
	for name, d := range cases {
		before := *d
		before.Menus = slices.Clone(d.Menus)
		before.Subagents = slices.Clone(d.Subagents)
		if apply(d, state.EventCompact, hookInput{SessionID: "s", Source: "compact"}) {
			t.Errorf("%s: a compaction reported a change", name)
		}
		if !reflect.DeepEqual(*d, before) {
			t.Errorf("%s: a compaction rewrote the record\n got %+v\nwant %+v", name, *d, before)
		}
	}
}

// A compaction is never a session's first word, so it must not bind a
// launching record by its directory the way a real start does: that would
// hand the launch somebody else's conversation.
func TestACompactionBindsNothingByDirectory(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	launching := &state.Dispatch{ID: "l", RepoPath: "/repo", WorktreePath: "/wt/l",
		Status: state.StatusLaunching}
	if err := state.Save(launching); err != nil {
		t.Fatal(err)
	}
	in := hookInput{SessionID: "other", Cwd: "/wt/l", Source: "compact"}
	if d := resolve("", eventFor("SessionStart", in), in); d != nil {
		t.Errorf("a compaction bound launching record %s by its directory", d.ID)
	}
}

// The reported sequence through the hook's own front door, payloads on stdin
// as Claude Code sends them: the turn ends on a question, the idle prompt
// trails it, an hour later the idle compaction's summariser stops and the
// compaction's SessionStart arrives. The row must still want the human, with
// the question it can quote, and the log must say what happened.
func TestTheReportedIdleCompactionStillWantsYou(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	t.Setenv("CLAUDE_DISPATCHER_ID", "81c999e48187")
	if err := state.Save(&state.Dispatch{ID: "81c999e48187", Feature: "expo-sdk-58-ios27",
		Status: state.StatusWorking, SessionID: "bf8857e5"}); err != nil {
		t.Fatal(err)
	}
	const said = "I've told the #1029 session, which is re-queuing its run.\n\n" +
		"May I restart Colima on ci-runner-2 once its current job finishes?"

	runHook(t, "Stop", map[string]any{"session_id": "bf8857e5", "last_assistant_message": said})
	runHook(t, "Notification", map[string]any{"session_id": "bf8857e5"}, "Notification:idle_prompt")
	stopped := load(t, "81c999e48187")
	runHook(t, "SubagentStop", map[string]any{"session_id": "bf8857e5", "agent_id": "summariser"})
	runHook(t, "SessionStart", map[string]any{"session_id": "bf8857e5", "source": "compact"})

	d := load(t, "81c999e48187")
	if d.Status != state.StatusNeedsInput {
		t.Fatalf("status = %q (%s), want needs-input — it is still waiting on the question", d.Status, d.StatusReason)
	}
	if d.StatusReason != stopped.StatusReason {
		t.Errorf("reason = %q, want %q as the stop left it", d.StatusReason, stopped.StatusReason)
	}
	if got := ask.Of(d.Said); got == "" {
		t.Error("the compaction wiped the question the row quotes")
	}
	if d.WaitingSince == nil || stopped.WaitingSince == nil || !d.WaitingSince.Equal(*stopped.WaitingSince) {
		t.Errorf("WaitingSince = %v, want the stop's %v — it is the same wait", d.WaitingSince, stopped.WaitingSince)
	}

	var logged []string
	for _, e := range state.LoadEvents() {
		logged = append(logged, e.Event)
	}
	want := []string{"Stop", "Notification:idle_prompt", "SubagentStop", state.EventCompact}
	if !reflect.DeepEqual(logged, want) {
		t.Errorf("event log = %v, want %v", logged, want)
	}

	// And a real start still is one: a resume puts the row back to working.
	runHook(t, "SessionStart", map[string]any{"session_id": "bf8857e5", "source": "resume"})
	if d := load(t, "81c999e48187"); d.Status != state.StatusWorking {
		t.Errorf("after a resume status = %q, want working", d.Status)
	}
}

// runHook invokes Run as Claude Code does: the event as the argument (the
// installed one, when given — Notification hooks are installed per matcher),
// the payload as JSON on stdin.
func runHook(t *testing.T, event string, payload map[string]any, installed ...string) {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old; _ = r.Close() }()
	arg := event
	if len(installed) > 0 {
		arg = installed[0]
	}
	if code := Run([]string{arg}); code != 0 {
		t.Fatalf("hook %s exited %d", arg, code)
	}
}

func load(t *testing.T, id string) *state.Dispatch {
	t.Helper()
	for _, d := range state.LoadAll() {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("record %s not found", id)
	return nil
}
