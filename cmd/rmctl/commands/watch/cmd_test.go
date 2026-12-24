// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package watch

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/altessa-s/rmctl/cmd/rmctl/commands/clitest"
	"github.com/altessa-s/rmctl/cmd/rmctl/commands/cliutil"
	"github.com/altessa-s/rmctl/cmd/rmctl/commands/output"
	"github.com/altessa-s/rmctl/internal/port"
)

// build returns the watch command tree for a test environment.
func build(env *cliutil.Env) []*cobra.Command { return []*cobra.Command{New(env)} }

// events is a mixed stream of connection, library, unreadable and dropped events used to test the
// printer.
var events = []port.Event{
	{Kind: port.EventConnected},
	{Kind: port.EventLibrary, Name: "SyncComplete", SyncComplete: true, DocumentID: "d-1", VisibleName: "Secret plan.pdf",
		Frame: []byte(`{"message":{"attributes":{"event":"SyncComplete","id":"d-1","vissibleName":"Secret plan.pdf"},"messageid":"m-1"}}`)},
	{Kind: port.EventLibrary, Name: "DocAdded", DocumentID: "d-2", VisibleName: "Diary", FromThisDevice: true},
	{Kind: port.EventUnreadable, Frame: []byte("not json")},
	{Kind: port.EventDropped, Err: errors.New("eof")},
	{Kind: port.EventDropped},
	{Kind: port.EventKind(99)},
}

// TestWatchMasksNames pins that watch prints one row per event with document names masked, writes
// connection notices to stderr, and ends with the service error.
func TestWatchMasksNames(t *testing.T) {
	t.Parallel()

	f := &clitest.Fake{Events: events, WatchErr: errors.New("socket gone")}

	r := clitest.Exec(t, f.Services(), clitest.Options{}, build, "watch")
	if r.Code != cliutil.CodeError || !strings.HasPrefix(r.Error.Error(), "watch: ") {
		t.Fatalf("%d %v", r.Code, r.Error)
	}

	if strings.Contains(r.Out, "Secret") || !strings.Contains(r.Out, "\tSyncComplete\td-1\t<name:11>.pdf\tfalse\t-\n") ||
		!strings.Contains(r.Out, "\tDocAdded\td-2\t<name:5>\ttrue\t-\n") ||
		!strings.Contains(r.Out, "\tunreadable frame\t-\t-\t-\tnot json\n") {
		t.Fatalf("out %q", r.Out)
	}

	if r.Err != "connected\ndropped: eof — reconnecting\ndropped — reconnecting\n" {
		t.Fatalf("err %q", r.Err)
	}
}

// --raw prints every frame whole: the wrapper and the messageid included,
// names unmasked. An event with no frame prints "-" for it.
func TestWatchRaw(t *testing.T) {
	t.Parallel()

	f := &clitest.Fake{Events: events, WatchErr: errors.New("socket gone")}

	r := clitest.Exec(t, f.Services(), clitest.Options{}, build, "watch", "--raw")
	if r.Code != cliutil.CodeError || !strings.Contains(r.Out, `"messageid":"m-1"`) || !strings.Contains(r.Out, "Secret plan.pdf") ||
		!strings.Contains(r.Out, "\tunreadable frame\tnot json\n") || !strings.Contains(r.Out, "\tDocAdded\t-\n") {
		t.Fatalf("%d %v out %q", r.Code, r.Error, r.Out)
	}
}

// TestWatchRawJSON pins that with --raw the JSON stream the printer writes for every event in
// events matches the watch golden file.
func TestWatchRawJSON(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	em, err := output.Stream(&out, output.JSONRenderer{}, columns(true), output.Style{})
	if err != nil {
		t.Fatal(err)
	}

	p := printer{em: em, errOut: &bytes.Buffer{}, raw: true, now: func() time.Time { return time.Unix(0, 0) }}
	for _, e := range events {
		p.print(e)
	}

	if err := em.End(nil); err != nil {
		t.Fatal(err)
	}

	clitest.Golden(t, "watch", out.String())
}

// TestWatchEndsOnInterrupt pins that cancelling the context with the interrupt cause ends watch
// with the interrupted exit code.
func TestWatchEndsOnInterrupt(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cliutil.ErrInterrupted)

	r := clitest.Exec(t, (&clitest.Fake{}).Services(), clitest.Options{Context: ctx}, build, "watch")
	if r.Code != cliutil.CodeInterrupted {
		t.Fatalf("%d %v", r.Code, r.Error)
	}
}

// TestWatchUsage pins that an argument to watch is a usage error and that missing services are
// reported.
func TestWatchUsage(t *testing.T) {
	t.Parallel()

	if r := clitest.Exec(t, (&clitest.Fake{}).Services(), clitest.Options{}, build, "watch", "x"); r.Code != cliutil.CodeUsage {
		t.Fatal(r.Code)
	}

	if r := clitest.Exec(t, cliutil.Services{}, clitest.Options{}, build, "watch"); !errors.Is(r.Error, cliutil.ErrNoService) {
		t.Fatal(r.Error)
	}
}

// TestWatchCompletesItsFolders pins that --only and --under complete cloud paths, folders only for
// --under.
func TestWatchCompletesItsFolders(t *testing.T) {
	t.Parallel()

	for args, want := range map[string]string{
		"--only":  "/Books/\tfolder\n/Notes\tnotebook\n:6\n",
		"--under": "/Books/\tfolder\n:6\n",
	} {
		r := clitest.Exec(t, (&clitest.Fake{}).Services(), clitest.Options{}, build, "__complete", "watch", args, "/")
		if r.Code != 0 || r.Out != want {
			t.Errorf("%s: %d %q", args, r.Code, r.Out)
		}
	}
}

// TestWatchScreenshare pins that a screenshare service event prints a row without the room data,
// and that --raw prints its frame unchanged.
func TestWatchScreenshare(t *testing.T) {
	t.Parallel()

	const frame = `{"message":{"attributes":{"event":"ScreenshareRoomCreated"},"data":"eyJyb29tSWQiOiIxIn0="}}`

	f := &clitest.Fake{Events: []port.Event{{Kind: port.EventService, Name: "ScreenshareRoomCreated", Frame: []byte(frame)}}, WatchErr: errors.New("socket gone")}
	for _, tc := range []struct {
		args []string
		row  string
	}{
		{[]string{"watch"}, "\tScreenshareRoomCreated\t-\t-\tfalse\t-\n"},
		{[]string{"watch", "--raw"}, "\tScreenshareRoomCreated\t" + frame + "\n"},
	} {
		r := clitest.Exec(t, f.Services(), clitest.Options{}, build, tc.args...)
		if !strings.Contains(r.Out, tc.row) {
			t.Errorf("%v: got %q, want row containing %q", tc.args, r.Out, tc.row)
		}
	}
}
