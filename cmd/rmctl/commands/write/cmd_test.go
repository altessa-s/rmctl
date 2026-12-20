// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package write

import (
	"errors"
	"strings"
	"testing"

	"github.com/altessa-s/rmctl/cmd/rmctl/commands/clitest"
	"github.com/altessa-s/rmctl/cmd/rmctl/commands/cliutil"
	"github.com/altessa-s/rmctl/internal/port"
)

// run executes the write Commands against the fake f with opts and returns the captured result.
func run(t *testing.T, f *clitest.Fake, opts clitest.Options, args ...string) clitest.Result {
	t.Helper()
	return clitest.Exec(t, f.Services(), opts, Commands, args...)
}

// TestCommandsWithYes pins the service call and the printed output of mkdir, put, mv, trash,
// restore, rm and mput when --yes is given.
func TestCommandsWithYes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		args       []string
		call, want string
	}{
		{[]string{"mkdir", "/Papers/2026", "-p"}, "Mkdir /Papers/2026 parents", "2026\tfolder\tf-new\tfalse\tfalse\n"},
		{[]string{"put", "a.pdf", "/Papers", "--name", "A", "--tag", "x", "--tag", "y"}, "Put a.pdf /Papers A x,y", "uploaded\tUploaded\tpdf\td-new\t-\ta.pdf\t/Papers\n"},
		{[]string{"put", "a.pdf"}, "Put a.pdf /", "uploaded\tUploaded\tpdf\td-new\t-\ta.pdf\t/\n"},
		{[]string{"mv", "d-paper", "/"}, "Move d-paper /", "Paper\tpdf\td-paper\tfalse\tfalse\n"},
		{[]string{"trash", "d-paper", "d-notes"}, "Trash d-paper d-notes", "Paper\tpdf\td-paper\tfalse\tfalse\nNotes\tnotebook\td-notes\tfalse\tfalse\n"},
		{[]string{"restore", "d-old"}, "Restore d-old", "Old\tpdf\td-old\tfalse\ttrue\n"},
		{[]string{"restore", "d-old", "--to", "/Books"}, "Restore d-old to=/Books", "Old\tpdf\td-old\tfalse\ttrue\n"},
		{[]string{"rm", "f-books"}, "Remove f-books", "Books\tfolder\tf-books\tfalse\tfalse\n"},
		{[]string{"mput", "dir", "/Papers", "--jobs", "2"}, "Upload dir /Papers", "written\t0\nskipped\t0\ndeleted\t0\n"},
		{[]string{"mput", "dir", "/Papers", "--incremental"}, "Upload dir /Papers incremental", "written\t0\nskipped\t0\ndeleted\t0\n"},
		{[]string{"mput", "dir"}, "Upload dir /", "written\t0\nskipped\t0\ndeleted\t0\n"},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()

			f := &clitest.Fake{}
			r := run(t, f, clitest.Options{}, append(tc.args, "--yes")...)

			calls := f.Calls()
			if r.Code != 0 || r.Out != tc.want || calls[len(calls)-1] != tc.call {
				t.Fatalf("code %d err %v out %q calls %v", r.Code, r.Error, r.Out, calls)
			}
		})
	}
}

// TestRefusedWithoutYesOffATerminal pins that every writing command off a terminal without --yes
// fails with CodeUsage mentioning --yes and changes nothing.
func TestRefusedWithoutYesOffATerminal(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"mkdir", "/x"}, {"put", "a.pdf"}, {"mv", "a", "b"}, {"trash", "a"}, {"restore", "a"}, {"rm", "d-paper"}, {"mput", "d"},
	} {
		f := &clitest.Fake{}

		r := run(t, f, clitest.Options{}, args...)
		if r.Code != cliutil.CodeUsage || !strings.Contains(r.Error.Error(), "--yes") {
			t.Fatalf("%v: %d %v", args, r.Code, r.Error)
		}

		for _, c := range f.Calls() {
			if c != "Tree" {
				t.Fatalf("%v changed the library: %v", args, f.Calls())
			}
		}
	}
}

// TestConfirmOnATerminal pins that on a terminal mkdir asks "[y/N]" and runs only for y or yes in
// any case, while n, an empty line and end of input decline.
func TestConfirmOnATerminal(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		answer string
		ok     bool
	}{{"y\n", true}, {"YES\n", true}, {"n\n", false}, {"\n", false}, {"", false}} {
		f := &clitest.Fake{}

		r := run(t, f, clitest.Options{Terminal: true, Stdin: tc.answer}, "mkdir", "/x")
		if !strings.HasPrefix(r.Err, "Create the folder /x? [y/N] ") {
			t.Fatalf("prompt %q", r.Err)
		}

		if tc.ok != (r.Code == 0) || (!tc.ok && !errors.Is(r.Error, cliutil.ErrDeclined)) {
			t.Fatalf("%q: %d %v", tc.answer, r.Code, r.Error)
		}
	}
}

// TestRmNamesTheDescendants pins that the rm prompt counts the items and everything below them, and
// names a single unknown target plainly.
func TestRmNamesTheDescendants(t *testing.T) {
	t.Parallel()

	f := &clitest.Fake{}

	r := run(t, f, clitest.Options{Terminal: true, Stdin: "n\n"}, "rm", "f-books", "d-notes")
	if !strings.Contains(r.Err, "Delete 2 items for good — 4 items with everything below them?") {
		t.Fatalf("%q", r.Err)
	}

	f = &clitest.Fake{}

	r = run(t, f, clitest.Options{Terminal: true, Stdin: "n\n"}, "rm", "nowhere")
	if !strings.Contains(r.Err, "Delete nowhere for good? [y/N]") {
		t.Fatalf("%q", r.Err)
	}
}

// TestPutProgress pins that put on a terminal draws an upload progress line with the byte count on
// stderr.
func TestPutProgress(t *testing.T) {
	t.Parallel()

	f := &clitest.Fake{Progress: [2]int64{10, -1}}

	r := run(t, f, clitest.Options{Terminal: true, Stdin: "y\n"}, "put", "a.pdf")
	if !strings.Contains(r.Err, "\r\x1b[Kuploading a.pdf 10 B\r\x1b[K") {
		t.Fatalf("%q", r.Err)
	}
}

// TestJSON pins that trash --json prints the trash golden output.
func TestJSON(t *testing.T) {
	t.Parallel()
	r := run(t, &clitest.Fake{}, clitest.Options{}, "trash", "d-paper", "--yes", "--json")
	clitest.Golden(t, "trash", r.Out)
}

// TestErrors pins the exit code and "command: " message prefix for service errors in each writing
// command, usage errors for missing arguments, and ErrNoService.
func TestErrors(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		err  error
		code int
	}{{errors.New("boom"), cliutil.CodeError}, {port.ErrRootConflict, cliutil.CodeConflict}, {port.ErrNotRegistered, cliutil.CodeNotRegistered}} {
		for _, args := range [][]string{
			{"mkdir", "/x"}, {"put", "a.pdf"}, {"mv", "a", "b"}, {"trash", "a"}, {"restore", "a"}, {"rm", "a"}, {"mput", "d"},
		} {
			r := run(t, &clitest.Fake{Err: tc.err}, clitest.Options{}, append(args, "--yes")...)
			if r.Code != tc.code || !strings.HasPrefix(r.Error.Error(), args[0]+": ") {
				t.Fatalf("%v: %d %v", args, r.Code, r.Error)
			}
		}
	}

	for _, args := range [][]string{{"mkdir"}, {"put"}, {"mv", "a"}, {"trash"}, {"rm"}, {"mput"}, {"put", "a", "b", "c"}} {
		if r := run(t, &clitest.Fake{}, clitest.Options{}, args...); r.Code != cliutil.CodeUsage {
			t.Fatalf("%v: %d", args, r.Code)
		}
	}

	if r := clitest.Exec(t, cliutil.Services{}, clitest.Options{}, Commands, "mkdir", "x", "--yes"); !errors.Is(r.Error, cliutil.ErrNoService) {
		t.Fatal(r.Error)
	}
}

// TestCompletion pins the completion candidates of put and the other writing commands for files,
// folders, flags and devices.
func TestCompletion(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"__complete", "put", ""}, "pdf\nepub\nrmdoc\n"},
		{[]string{"__complete", "put", "a.pdf", "/"}, "/Books/\tfolder\n:6\n"},
		{[]string{"__complete", "put", "a.pdf", "/Users/"}, "txt\n:8\n"},
		{[]string{"__complete", "put", "a.pdf", "--to", "/"}, "/Books/\tfolder\n"},
		{[]string{"__complete", "put", "--to", "/", "a.pdf", "/"}, "txt\n:8\n"},
		{[]string{"__complete", "put", "a.pdf", "--device", ""}, "rm2\npure\npro\nmove\n:4\n"},
		{[]string{"__complete", "mput", ""}, ":16\n"},
		{[]string{"__complete", "mput", "d", "/"}, "/Books/\tfolder\n"},
		{[]string{"__complete", "mput", "d", "/Books", ""}, ":4\n"},
		{[]string{"__complete", "mkdir", "/"}, "/Books/\tfolder\n:6\n"},
		{[]string{"__complete", "mv", "/"}, "/Books/\tfolder\n/Notes\tnotebook\n:6\n"},
		{[]string{"__complete", "mv", "/Notes", "/"}, "/Books/\tfolder\n:6\n"},
		{[]string{"__complete", "mv", "/Notes", "/Books", ""}, ":4\n"},
		{[]string{"__complete", "rename", "/Books", ""}, ":4\n"},
		{[]string{"__complete", "trash", "/"}, "/Books/\tfolder\n/Notes\tnotebook\n:6\n"},
		{[]string{"__complete", "restore", "/"}, "/Old\tpdf, in the trash\n:4\n"},
		{[]string{"__complete", "restore", "d-", "--to", "/"}, "/Books/\tfolder\n:6\n"},
		{[]string{"__complete", "rm", "/"}, "/Books/\tfolder\n/Notes\tnotebook\n/Old\tpdf, in the trash\n:6\n"},
		{[]string{"__complete", "unmark", "d-p"}, "d-paper\t/Books/Paper\n:4\n"},
		{[]string{"__complete", "unmark", "d-paper", ""}, ":4\n"},
		{[]string{"__complete", "tag", "add", "/Books/"}, "/Books/Novel\tepub\n/Books/Paper\tpdf\n:4\n"},
	} {
		r := run(t, &clitest.Fake{}, clitest.Options{}, tc.args...)
		if r.Code != 0 || !strings.Contains(r.Out, tc.want) {
			t.Fatalf("%v: %d %q", tc.args, r.Code, r.Out)
		}
	}

	if r := run(t, &clitest.Fake{NoListing: true}, clitest.Options{}, "__complete", "mv", "/"); r.Code != 0 || r.Out != ":4\n" {
		t.Fatalf("no listing: %d %q", r.Code, r.Out)
	}
}

// TestRmWithoutALibrary pins that rm still asks its question using the raw argument when the
// library cannot be read or only a writer is available.
func TestRmWithoutALibrary(t *testing.T) {
	t.Parallel()

	f := &clitest.Fake{Err: errors.New("offline")}

	r := run(t, f, clitest.Options{Terminal: true, Stdin: "n\n"}, "rm", "x")
	if !strings.Contains(r.Err, "Delete x for good? [y/N]") || !errors.Is(r.Error, cliutil.ErrDeclined) {
		t.Fatalf("%q %v", r.Err, r.Error)
	}

	r = clitest.Exec(t, cliutil.Services{Writer: f}, clitest.Options{Terminal: true, Stdin: "n\n"}, Commands, "rm", "x")
	if !strings.Contains(r.Err, "Delete x for good? [y/N]") {
		t.Fatalf("%q", r.Err)
	}
}

// TestPrintItemsFailingWriter pins that printItems returns an error when the output writer fails.
func TestPrintItemsFailingWriter(t *testing.T) {
	t.Parallel()

	env := cliutil.NewEnv(cliutil.Streams{Getenv: func(string) string { return "" }}, cliutil.Fixed(cliutil.Services{}))
	cmd := Commands(env)[0]
	cliutil.AddPersistentFlags(cmd, env)
	cmd.SetOut(failWriter{})

	if printItems(cmd, env, clitest.Item(clitest.Spec{ID: "a", Name: "A"})) == nil {
		t.Fatal("a failing writer went unnoticed")
	}
}

// failWriter is a writer whose Write always fails.
type failWriter struct{}

// Write discards its input and returns a "closed" error.
func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }
