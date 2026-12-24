// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package secretfile

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/altessa-s/rmcloud-go"

	"github.com/altessa-s/rmctl/internal/adapter/flock"
)

// TestTokenLockProcess pins that Save and Forget wait for the lock file held by another holder and return the
// context deadline error, both from the test process and from a child process, and work once the lock is released.
func TestTokenLockProcess(t *testing.T) {
	if path := os.Getenv("RMCTL_TEST_TOKEN_LOCK"); path != "" {
		s := New(path)

		for _, update := range []func(context.Context) error{
			func(ctx context.Context) error { return s.Save(ctx, rmcloud.SecretDeviceToken, "new") },
			func(ctx context.Context) error { return s.Forget(ctx, rmcloud.SecretUserToken) },
		} {
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			err := update(ctx)

			cancel()

			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("write bypassed process lock: %v", err)
			}
		}

		return
	}

	t.Parallel()
	path := filepath.Join(t.TempDir(), "token.json")

	s := New(path)
	if err := s.Save(t.Context(), rmcloud.SecretUserToken, "keep"); err != nil {
		t.Fatal(err)
	}

	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, fileMode)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	if busy, err := flock.TryLock(f); busy || err != nil {
		t.Fatal(busy, err)
	}
	defer flock.Unlock(f)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	err = New(path).Save(ctx, rmcloud.SecretDeviceID, "blocked")

	cancel()

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTokenLockProcess$")

	cmd.Env = append(os.Environ(), "RMCTL_TEST_TOKEN_LOCK="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	if err = flock.Unlock(f); err != nil {
		t.Fatal(err)
	}

	if err = New(path).Save(t.Context(), rmcloud.SecretDeviceToken, "new"); err != nil {
		t.Fatal(err)
	}

	if v, _, err := s.Secret(t.Context(), rmcloud.SecretUserToken); v != "keep" || err != nil {
		t.Fatal(v, err)
	}
}

// TestTokenLockFailures pins that Save returns an error when the lock file name is a directory.
func TestTokenLockFailures(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "token.json")
	if err := os.Mkdir(path+".lock", dirMode); err != nil {
		t.Fatal(err)
	}

	if err := New(path).Save(t.Context(), rmcloud.SecretUserToken, "x"); err == nil {
		t.Fatal("directory lock accepted")
	}
}

// TestForgetAbsentDoesNotCreateFiles pins that Forget on a store that has no file, even with a canceled context
// or a missing directory, succeeds and creates nothing.
func TestForgetAbsentDoesNotCreateFiles(t *testing.T) {
	t.Parallel()

	for _, missingDir := range []bool{false, true} {
		dir := t.TempDir()

		path := filepath.Join(dir, "token.json")
		if missingDir {
			path = filepath.Join(dir, "missing", "token.json")
		}

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		if err := New(path).Forget(ctx, rmcloud.SecretUserToken); err != nil {
			t.Fatal(err)
		}

		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("absent logout created files: %v, %v", entries, err)
		}
	}
}

// TestUncontendedCanceledUpdate pins that Save and Forget with an already canceled context still succeed when the
// lock is free.
func TestUncontendedCanceledUpdate(t *testing.T) {
	t.Parallel()
	s := New(filepath.Join(t.TempDir(), "token.json"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := s.Save(ctx, rmcloud.SecretUserToken, "synthetic"); err != nil {
		t.Fatal(err)
	}

	if err := s.Forget(ctx, rmcloud.SecretUserToken); err != nil {
		t.Fatal(err)
	}
}

// writerCount and writesEach size TestConcurrentWritersKeepEverySecret: that many writers, each
// saving that many names of its own into the same token file.
const (
	writerCount = 4
	writesEach  = 25
)

// TestConcurrentWritersKeepEverySecret pins that writers in separate processes, and separate Stores
// in this process, all saving into one token file at once, lose none of each other's secrets. Each
// Save reads the file, adds a name and writes it back, so without the cross-process lock a writer
// would overwrite a file that another writer had just changed.
func TestConcurrentWritersKeepEverySecret(t *testing.T) {
	if path, writer := os.Getenv("RMCTL_TEST_TOKEN_WRITER"), os.Getenv("RMCTL_TEST_TOKEN_WRITER_ID"); path != "" {
		saveMany(t, New(path), writer)

		return
	}

	t.Parallel()
	path := filepath.Join(t.TempDir(), "token.json")

	children := make([]*exec.Cmd, writerCount)
	for i := range children {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestConcurrentWritersKeepEverySecret$")

		cmd.Env = append(os.Environ(), "RMCTL_TEST_TOKEN_WRITER="+path, "RMCTL_TEST_TOKEN_WRITER_ID=process"+strconv.Itoa(i))
		children[i] = cmd
	}

	for _, cmd := range children {
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup

	for i := range writerCount {
		wg.Go(func() { saveMany(t, New(path), "goroutine"+strconv.Itoa(i)) })
	}

	wg.Wait()

	for _, cmd := range children {
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}

	s := New(path)

	for _, writer := range []string{"process", "goroutine"} {
		for i := range writerCount {
			for j := range writesEach {
				name := rmcloud.SecretName(writer + strconv.Itoa(i) + "-" + strconv.Itoa(j))
				if v, ok, err := s.Secret(t.Context(), name); !ok || err != nil || v != string(name) {
					t.Fatalf("%s lost: %q %v %v", name, v, ok, err)
				}
			}
		}
	}
}

// saveMany saves writesEach secrets named after writer through s, each holding its own name, and
// reports a failed Save through t.Error so that it is safe to call from a goroutine.
func saveMany(t *testing.T, s *Store, writer string) {
	t.Helper()

	for j := range writesEach {
		name := writer + "-" + strconv.Itoa(j)
		if err := s.Save(t.Context(), rmcloud.SecretName(name), name); err != nil {
			t.Error(err)

			return
		}
	}
}
