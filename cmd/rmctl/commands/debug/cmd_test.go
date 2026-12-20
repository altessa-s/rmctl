// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package debug

import (
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/altessa-s/rmctl/cmd/rmctl/commands/clitest"
	"github.com/altessa-s/rmctl/cmd/rmctl/commands/cliutil"
	"github.com/altessa-s/rmctl/cmd/rmctl/commands/output"
	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
)

// build returns the debug command tree for a test environment.
func build(env *cliutil.Env) []*cobra.Command { return []*cobra.Command{New(env)} }

// fake returns a fake holding a root state, a blob and three file reports whose metadata names a
// document, with hash and count lists.
func fake() *clitest.Fake {
	return &clitest.Fake{
		RootState: port.RootState{Hash: "rh", Generation: 7, Records: []domain.Record{{ID: "a"}, {ID: "b"}}},
		BlobData:  []byte("raw bytes"),
		Reports: []port.FileReport{
			{File: domain.File{Name: "a.metadata", Hash: "h1", Size: 80}, Text: []byte(`{"visibleName":"Secret.pdf","lastModified":"1730000000000","version":3}`)},
			{File: domain.File{Name: "a.pagedata", Hash: "h2", Size: 6}, Text: []byte("Blank")},
			{File: domain.File{Name: "a.pdf", Hash: "h3", Size: 2048}},
		},
		HashList: []port.HashReport{{Record: domain.Record{ID: "a", Hash: "x"}, ByIndexFile: true}, {Record: domain.Record{ID: "b", Hash: "y"}}},
		Missing:  []string{"h9"},
		Counts:   map[string]int{"metadata.visibleName": 2, "content.fileType": 1},
	}
}

// run executes a debug subcommand against the fake services.
func run(t *testing.T, f *clitest.Fake, args ...string) clitest.Result {
	t.Helper()
	return clitest.Exec(t, f.Services(), clitest.Options{}, build, append([]string{"debug"}, args...)...)
}

// TestText pins the plain-text output of debug root, blob, hashes, checkfiles and sweep.
func TestText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		args []string
		want string
	}{
		{[]string{"root"}, "hash\trh\ngeneration\t7\nrecords\t2\n"},
		{[]string{"blob", "h", "--name", "a.metadata"}, "raw bytes"},
		{[]string{"hashes"}, "a\tfile\tx\nb\tnode\ty\n"},
		{[]string{"checkfiles"}, "h9\n"},
		{[]string{"sweep"}, "content.fileType\t1\nmetadata.visibleName\t2\n"},
	}
	for _, tc := range tests {
		r := run(t, fake(), tc.args...)
		if r.Code != 0 || r.Out != tc.want {
			t.Fatalf("%v: %d %q %v", tc.args, r.Code, r.Out, r.Error)
		}
	}
}

// TestFilesMasksNames pins that debug files hides document names and keeps timestamps unless --raw
// is given.
func TestFilesMasksNames(t *testing.T) {
	t.Parallel()

	r := run(t, fake(), "files", "a")
	if strings.Contains(r.Out, "Secret") || !strings.Contains(r.Out, `"visibleName": "<name:6>.pdf"`) ||
		!strings.Contains(r.Out, `"lastModified": "1730000000000"`) || !strings.Contains(r.Out, "Blank\n") {
		t.Fatalf("%s", r.Out)
	}

	r = run(t, fake(), "files", "a", "--raw")
	if !strings.Contains(r.Out, `"visibleName":"Secret.pdf"`) {
		t.Fatalf("%s", r.Out)
	}
}

// TestJSON pins the JSON output of each debug subcommand that has one against golden files.
func TestJSON(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"root", "hashes", "checkfiles", "sweep", "files"} {
		args := []string{name, "--json"}
		if name == "files" {
			args = []string{name, "a", "--json"}
		}

		r := run(t, fake(), args...)
		if r.Code != 0 {
			t.Fatal(r.Error)
		}

		clitest.Golden(t, name, r.Out)
	}
}

// TestCheckFilesNoneMissing pins that checkfiles with no missing blob prints nothing on stdout,
// says so on stderr, and prints [] as JSON.
func TestCheckFilesNoneMissing(t *testing.T) {
	t.Parallel()

	f := fake()
	f.Missing = nil

	r := run(t, f, "checkfiles")
	if r.Out != "" || r.Err != "the cloud holds every blob\n" {
		t.Fatalf("%q %q", r.Out, r.Err)
	}

	if r = run(t, f, "checkfiles", "--json"); r.Out != "[]\n" {
		t.Fatalf("%q", r.Out)
	}
}

// TestBlobToFile pins that blob with -o saves through SaveBlob and never reads the blob into the
// command.
func TestBlobToFile(t *testing.T) {
	t.Parallel()

	f := fake()
	r := run(t, f, "blob", "h", "--name", "a.rm", "-o", "out/blob.bin")

	calls := f.Calls()
	if r.Code != 0 || r.Out != "" || calls[len(calls)-1] != "SaveBlob h a.rm out/blob.bin" {
		t.Fatalf("%d %v %q %v", r.Code, r.Error, r.Out, calls)
	}

	for _, c := range calls {
		if strings.HasPrefix(c, "Blob ") {
			t.Fatalf("-o read the blob into the command: %v", calls)
		}
	}

	f = fake()

	f.Err = errors.New("boom")
	if r = run(t, f, "blob", "h", "-o", "out/blob.bin"); r.Code != cliutil.CodeError || !strings.Contains(r.Error.Error(), "boom") {
		t.Fatalf("%d %v", r.Code, r.Error)
	}
}

// TestErrorsAndUsage pins that a service error is wrapped with the debug subcommand name, and that
// missing or extra arguments are usage errors.
func TestErrorsAndUsage(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")
	f := fake()

	f.Err = boom
	for _, args := range [][]string{{"root"}, {"blob", "h"}, {"files", "a"}, {"hashes"}, {"checkfiles"}, {"sweep"}} {
		r := run(t, f, args...)
		if !errors.Is(r.Error, boom) || !strings.HasPrefix(r.Error.Error(), "debug "+args[0]+": ") {
			t.Fatalf("%v: %v", args, r.Error)
		}
	}

	for _, args := range [][]string{{"root", "x"}, {"blob"}, {"files"}, {"hashes", "x"}, {"checkfiles", "x"}, {"sweep", "x"}, {"bogus"}} {
		if r := run(t, fake(), args...); r.Code != cliutil.CodeUsage {
			t.Fatalf("%v: %d %v", args, r.Code, r.Error)
		}
	}

	if r := clitest.Exec(t, cliutil.Services{}, clitest.Options{}, build, "debug", "root"); !errors.Is(r.Error, cliutil.ErrNoService) {
		t.Fatal(r.Error)
	}

	if r := run(t, fake()); r.Code != 0 || !strings.Contains(r.Out, "Available Commands:") {
		t.Fatalf("debug alone: %d %q", r.Code, r.Out)
	}
}

// TestFilesDoc pins that filesDoc renders each file as name, size and hash lines followed by its
// text, and that a failing writer is reported.
func TestFilesDoc(t *testing.T) {
	t.Parallel()

	doc := filesDoc([]fileReportView{{Name: "a", Size: 3, Hash: "h"}, {Name: "b", Text: "{}"}})

	var b strings.Builder
	if err := (output.PlainRenderer{}).Render(&b, output.Result{Doc: doc}, output.Style{}); err != nil {
		t.Fatal(err)
	}

	if want := "name\ta\nsize\t3\nhash\th\n\nname\tb\nsize\t0\nhash\t-\n\n{}\n"; b.String() != want {
		t.Fatalf("%q", b.String())
	}

	if err := (output.PlainRenderer{}).Render(failWriter{}, output.Result{Doc: doc}, output.Style{}); err == nil {
		t.Fatal("unnoticed")
	}
}

// failWriter is a writer whose every write fails.
type failWriter struct{}

// Write always fails with a closed error.
func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

// failAfter accepts n writes and refuses the rest.
type failAfter struct{ n int }

// Write succeeds for the first n calls and then fails with a closed error.
func (f *failAfter) Write(p []byte) (int, error) {
	if f.n > 0 {
		f.n--
		return len(p), nil
	}

	return 0, errors.New("closed")
}
