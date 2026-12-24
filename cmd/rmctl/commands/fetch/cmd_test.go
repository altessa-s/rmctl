// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package fetch

import (
	"errors"
	"strings"
	"testing"

	"github.com/altessa-s/rmctl/cmd/rmctl/commands/clitest"
	"github.com/altessa-s/rmctl/cmd/rmctl/commands/cliutil"
	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
)

// run executes the fetch commands against the fake services with the given terminal options.
func run(t *testing.T, f *clitest.Fake, opts clitest.Options, args ...string) clitest.Result {
	t.Helper()
	return clitest.Exec(t, f.Services(), opts, Commands, args...)
}

// TestGet pins that get passes the query and -o to the service and prints the path written, as
// plain text or JSON.
func TestGet(t *testing.T) {
	t.Parallel()

	f := &clitest.Fake{Path: "Novel.epub"}

	r := run(t, f, clitest.Options{}, "get", "/Books/Novel")
	if r.Code != 0 || r.Out != "Novel.epub\n" || f.Calls()[0] != "Get /Books/Novel" {
		t.Fatalf("%d %q %v", r.Code, r.Out, f.Calls())
	}

	f = &clitest.Fake{}

	r = run(t, f, clitest.Options{}, "get", "d-paper", "-o", "out.pdf", "--json")
	if r.Out != "{\n  \"path\": \"out.pdf\"\n}\n" || f.Calls()[0] != "Get d-paper out.pdf" {
		t.Fatalf("%q %v", r.Out, f.Calls())
	}
}

// TestGetProgressOnlyOnATerminal pins that get draws a download progress line on stderr at a
// terminal and prints none off a terminal.
func TestGetProgressOnlyOnATerminal(t *testing.T) {
	t.Parallel()

	f := &clitest.Fake{Path: "x", Progress: [2]int64{50, 100}}
	if r := run(t, f, clitest.Options{}, "get", "x"); r.Err != "" {
		t.Fatalf("progress off a terminal: %q", r.Err)
	}

	f = &clitest.Fake{Path: "x", Progress: [2]int64{50, 100}}
	if r := run(t, f, clitest.Options{Terminal: true}, "get", "x"); r.Err != "\r\x1b[Kdownloading  50%\r\x1b[K" {
		t.Fatalf("%q", r.Err)
	}
}

// TestExport pins that export passes one or several queries and -o to the service and prints the
// path, document and file counts, and matches the JSON golden.
func TestExport(t *testing.T) {
	t.Parallel()

	f := &clitest.Fake{}

	r := run(t, f, clitest.Options{}, "export", "d-notes", "-o", "n.rmdoc")
	if r.Code != 0 || r.Out != "path\tn.rmdoc\ndocuments\t1\nfiles\t3\n" || f.Calls()[0] != "Export d-notes n.rmdoc" {
		t.Fatalf("%d %q %v", r.Code, r.Out, f.Calls())
	}
	// Several queries, a folder among them, into one archive.
	f = &clitest.Fake{}

	r = run(t, f, clitest.Options{}, "export", "/Books", "d-notes", "-o", "b.rmdoc", "--json")
	if r.Code != 0 || f.Calls()[0] != "Export /Books d-notes b.rmdoc" {
		t.Fatalf("%d %q %v", r.Code, r.Out, f.Calls())
	}

	clitest.Golden(t, "export", r.Out)

	r = run(t, &clitest.Fake{ArchiveErr: domain.ErrArchivesUnsupported, Err: domain.ErrArchivesUnsupported}, clitest.Options{}, "export", "x", "-o", "y")
	if r.Code != cliutil.CodeError || !strings.Contains(r.Error.Error(), "rebuild with cgo") {
		t.Fatalf("%d %v", r.Code, r.Error)
	}

	if r := run(t, &clitest.Fake{}, clitest.Options{}, "export", "d-notes"); r.Code != cliutil.CodeUsage {
		t.Fatalf("export without -o: %d %v", r.Code, r.Error)
	}
}

// TestMget pins that mget passes the folder, directory and --incremental, --delete and --jobs flags
// to Mirror and prints the written, skipped and deleted counts.
func TestMget(t *testing.T) {
	t.Parallel()

	f := &clitest.Fake{Report: port.MirrorReport{Written: 3, Skipped: 2, Deleted: 1}}

	r := run(t, f, clitest.Options{}, "mget", "/Books", "-o", "dir", "--incremental", "--delete", "--jobs", "4")
	if r.Code != 0 || r.Out != "written\t3\nskipped\t2\ndeleted\t1\n" || f.Calls()[0] != "Mirror /Books dir incremental delete" {
		t.Fatalf("%d %q %v", r.Code, r.Out, f.Calls())
	}

	r = run(t, f, clitest.Options{}, "mget", "/Books", "-o", "dir", "--json")
	clitest.Golden(t, "mget", r.Out)
}

// TestErrors pins that service errors from get, export and mget are prefixed with the command name,
// and that bad arguments are usage errors.
func TestErrors(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")
	for _, args := range [][]string{{"get", "x"}, {"export", "x", "-o", "y"}, {"mget", "x", "-o", "y"}} {
		r := run(t, &clitest.Fake{Err: boom}, clitest.Options{}, args...)
		if r.Code != cliutil.CodeError || !strings.HasPrefix(r.Error.Error(), args[0]+": ") {
			t.Fatalf("%v: %d %v", args, r.Code, r.Error)
		}
	}

	for _, args := range [][]string{{"get"}, {"get", "a", "b"}, {"mget", "x"}, {"mget", "x", "-o", "y", "--jobs", "n"}} {
		if r := run(t, &clitest.Fake{}, clitest.Options{}, args...); r.Code != cliutil.CodeUsage {
			t.Fatalf("%v: %d %v", args, r.Code, r.Error)
		}
	}

	if r := clitest.Exec(t, cliutil.Services{}, clitest.Options{}, Commands, "get", "x"); !errors.Is(r.Error, cliutil.ErrNoService) {
		t.Fatal(r.Error)
	}
}

// TestComplete pins the shell completions of the fetch commands: cloud paths, folders only where a
// folder is wanted, and file completion for the -o value.
func TestComplete(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"__complete", "get", "/Books/"}, "/Books/Novel\tepub\n/Books/Paper\tpdf\n:4\n"},
		{[]string{"__complete", "get", "/Notes", ""}, ":4\n"},
		{[]string{"__complete", "export", "/Notes", "/B"}, "/Books/\tfolder\n:6\n"},
		{[]string{"__complete", "mget", "/"}, "/Books/\tfolder\n:6\n"},
		{[]string{"__complete", "mget", "/Books", "-o", ""}, ":16\n"},
		{[]string{"__complete", "sync", "/"}, "/Books/\tfolder\n:6\n"},
		{[]string{"__complete", "backup", ""}, "restore\tPut the documents of a backup back into the library\n:16\n"},
		{[]string{"__complete", "backup", "dir", "/"}, "/Books/\tfolder\n:6\n"},
		{[]string{"__complete", "backup", "dir", "/Books", ""}, ":4\n"},
		{[]string{"__complete", "backup", "restore", ""}, ":16\n"},
		{[]string{"__complete", "backup", "restore", "dir", "--to", "/"}, "/Books/\tfolder\n:6\n"},
	} {
		if r := run(t, &clitest.Fake{}, clitest.Options{}, tc.args...); r.Code != 0 || r.Out != tc.want {
			t.Errorf("%v: %d %q", tc.args, r.Code, r.Out)
		}
	}
}
