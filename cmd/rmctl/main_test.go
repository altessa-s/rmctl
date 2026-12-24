// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/altessa-s/rmctl/cmd/rmctl/commands"
)

// isolate points the profile and the cache at a temporary directory, so a
// test never reads the token of the machine it runs on.
func isolate(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("RMCTL_CONFIG_DIR", dir+"/config")
	t.Setenv("RMCTL_CACHE_DIR", dir+"/cache")
	t.Setenv("RMCTL_PROFILE", "")
}

// TestRun pins the exit code and the stdout or stderr text of version, an unregistered ls, a bad
// profile name, an unknown flag and an unknown command.
func TestRun(t *testing.T) {
	isolate(t)

	tests := []struct {
		args    []string
		code    int
		out     string
		errPart string
	}{
		{[]string{"version"}, 0, "0.0.0\n", ""},
		{[]string{"ls"}, 3, "", "not registered"},
		{[]string{"--profile", "Bad Name", "ls"}, 1, "", "profile"},
		{[]string{"ls", "--bogus"}, 2, "", "Run 'rmctl --help' for usage."},
		{[]string{"bogus"}, 2, "", "unknown command"},
	}
	for _, tc := range tests {
		var out, errOut bytes.Buffer

		code := run(tc.args, nil, &out, &errOut, func(int) { t.Error("exited") })
		if code != tc.code || out.String() != tc.out || !strings.Contains(errOut.String(), tc.errPart) {
			t.Errorf("%v: code %d out %q err %q", tc.args, code, out.String(), errOut.String())
		}
	}
}

// A test says what the terminal is before anything is built from it.
func TestRunWithStreams(t *testing.T) {
	isolate(t)

	var (
		out, errOut bytes.Buffer
		seen        *commands.Streams
	)

	s := seams{streams: func(st *commands.Streams) { st.IsTerminal = true; seen = st }}

	code := runWith([]string{"version"}, nil, &out, &errOut, func(int) { t.Error("exited") }, s)
	if code != 0 || seen == nil || seen.Err == nil || errOut.Len() != 0 {
		t.Fatalf("code %d, streams %+v, stderr %q", code, seen, errOut.String())
	}

	if _, err := seen.Err.Write([]byte("check")); err != nil || errOut.String() != "check" {
		t.Fatalf("stderr wrapper did not preserve the supplied writer: %q %v", errOut.String(), err)
	}
}

// TestBuild pins that build wires every service for a profile, that its close function succeeds,
// and that a nil log writer or an unsafe profile name is refused.
func TestBuild(t *testing.T) {
	isolate(t)

	svc, closeFn, err := build(context.Background(), commands.Request{Profile: "work", Verbose: true}, &bytes.Buffer{}, nil, seams{})
	if err != nil {
		t.Fatal(err)
	}

	if svc.Account == nil || svc.Browser == nil || svc.Fetcher == nil || svc.Writer == nil || svc.Watcher == nil || svc.Inspector == nil ||
		svc.Profiles == nil {
		t.Fatalf("%+v", svc)
	}

	if err := closeFn(); err != nil {
		t.Fatal(err)
	}

	info, err := svc.Account.Info(context.Background())
	if err != nil || info.Registered {
		t.Fatalf("a fresh profile is registered: %+v %v", info, err)
	}

	if _, _, err := build(context.Background(), commands.Request{}, nil, nil, seams{}); err == nil {
		t.Fatal("a nil log writer was accepted")
	}

	if _, _, err := build(context.Background(), commands.Request{Profile: "../escape"}, &bytes.Buffer{}, nil, seams{}); err == nil {
		t.Fatal("an unsafe profile name was accepted")
	}
}

// A request for completion builds the listing alone: nothing that could
// reach the cloud or read a token.
func TestBuildForCompletion(t *testing.T) {
	isolate(t)

	svc, closeFn, err := build(context.Background(), commands.Request{Profile: "work", Completion: true}, &bytes.Buffer{}, nil, seams{})
	if err != nil || svc.Completion == nil || svc.Browser != nil || svc.Account != nil || svc.Viewing != nil {
		t.Fatalf("%+v %v", svc, err)
	}

	if err = closeFn(); err != nil {
		t.Fatal(err)
	}

	if _, _, err = build(context.Background(), commands.Request{Profile: "../escape", Completion: true}, &bytes.Buffer{}, nil, seams{}); err == nil {
		t.Fatal("an unsafe profile name was accepted")
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"__complete", "ls", "/"}, nil, &out, &errOut, func(int) { t.Error("exited") }); code != 0 || out.String() != ":4\n" {
		t.Fatalf("%d %q %q", code, out.String(), errOut.String())
	}
}

// TestNewLogger pins that the logger hides info messages unless verbose, always shows warnings, and
// that a buffer is not a terminal.
func TestNewLogger(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	quiet, err := newLogger(&buf, false)
	if err != nil {
		t.Fatal(err)
	}

	quiet.Info("hidden")
	quiet.Warn("shown")

	loud, err := newLogger(&buf, true)
	if err != nil {
		t.Fatal(err)
	}

	loud.Debug("debugging")

	if strings.Contains(buf.String(), "hidden") || !strings.Contains(buf.String(), "shown") || !strings.Contains(buf.String(), "debugging") {
		t.Fatalf("%q", buf.String())
	}

	if !isTerminal(&buf) == false {
		t.Fatal("a buffer is a terminal")
	}
}
