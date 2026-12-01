package cockpit

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Every hook event from every session is a record write, so the state dir's
// watcher sees bursts. They reach the cockpit as one pending signal however
// many there were, and a cockpit busy with a load must never stall the
// forwarder: it drains the burst without anyone reading, and it ends when the
// watcher closes rather than sitting on a send for the rest of the process.
func TestABurstOfRecordWritesIsOneSignalAndNeverBlocks(t *testing.T) {
	dir := t.TempDir()
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Skipf("no file watcher here: %v", err)
	}
	if err := w.Add(dir); err != nil {
		_ = w.Close()
		t.Skipf("cannot watch %s: %v", dir, err)
	}
	ch := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() { forwardEvents(w, ch); close(done) }()

	for i := range 20 {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)+".json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("twenty writes raised no signal")
	}

	_ = w.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the forwarder outlived its watcher")
	}
}

// Each way out of the forwarder is taken on every run. Closing a real watcher
// closes Events and Errors together, and which one the select sees first is
// the scheduler's choice, so the test above took one exit on some runs and the
// other on the rest — and run.go's coverage moved between runs of a file
// nobody had touched. Here the channels are the test's own: a burst reaches
// the cockpit as one signal, an error is no signal at all, and either channel
// closing ends it.
func TestForwardEventsEndsWhicheverChannelCloses(t *testing.T) {
	for _, closing := range []string{"events", "errors"} {
		w := &fsnotify.Watcher{Events: make(chan fsnotify.Event), Errors: make(chan error)}
		ch := make(chan struct{}, 1)
		done := make(chan struct{})
		go func() { forwardEvents(w, ch); close(done) }()

		// Unbuffered, so each send returns only once the forwarder has it.
		w.Events <- fsnotify.Event{Name: "a.json"}
		w.Events <- fsnotify.Event{Name: "b.json"} // ch is full: coalesced, never blocked
		w.Errors <- errors.New("queue overflow")
		if len(ch) != 1 {
			t.Fatalf("%s: a burst and an error left %d signals, want one", closing, len(ch))
		}

		if closing == "events" {
			close(w.Events)
		} else {
			close(w.Errors)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("the forwarder outlived its %s channel", closing)
		}
	}
}
