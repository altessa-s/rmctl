// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package indexcache_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/altessa-s/rmctl/internal/adapter/blobcache"
	"github.com/altessa-s/rmctl/internal/adapter/indexcache"
	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
	"github.com/altessa-s/rmctl/internal/porttest"
)

// hashOf returns the lowercase hex sha256 of data.
func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// source is a cloud of documents whose indexes are text files addressed by
// their sha256, counting every request.
type source struct {
	mu         sync.Mutex
	generation int64
	docs       map[domain.ItemID][]domain.File
	calls      map[string]int
	// nodeHashed makes every index come without its bytes, as a node-hashed
	// one does.
	nodeHashed bool
	fail       error
}

// newSource returns a source holding n documents d0 to d(n-1) at version v1 and generation 1.
func newSource(n int) *source {
	s := &source{docs: map[domain.ItemID][]domain.File{}, calls: map[string]int{}, generation: 1}
	for i := range n {
		s.setDoc(domain.ItemID("d"+strconv.Itoa(i)), "v1")
	}

	return s
}

// setDoc replaces the document id with a single file derived from version and bumps the generation.
func (s *source) setDoc(id domain.ItemID, version string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.docs[id] = []domain.File{{Name: string(id) + ".metadata", Hash: hashOf([]byte(string(id) + version)), Size: 10}}
	s.generation++
}

// encodeFiles renders files as one "name hash size" line each, the format of a test index.
func encodeFiles(files []domain.File) []byte {
	var b strings.Builder
	for _, f := range files {
		fmt.Fprintf(&b, "%s %s %d\n", f.Name, f.Hash, f.Size)
	}

	return []byte(b.String())
}

// decodeFiles parses an index written by encodeFiles and fails on a hash that does not match the
// bytes or a malformed line.
func decodeFiles(raw []byte, hash string) ([]domain.File, error) {
	if hashOf(raw) != hash {
		return nil, errors.New("hash mismatch")
	}

	var out []domain.File

	for line := range strings.Lines(string(raw)) {
		f := strings.Fields(line)
		if len(f) != 3 {
			return nil, errors.New("malformed")
		}

		size, _ := strconv.ParseInt(f[2], 10, 64)
		out = append(out, domain.File{Name: f[0], Hash: f[1], Size: size})
	}

	return out, nil
}

// records are the root's records, by id order.
func (s *source) records() []domain.Record {
	var out []domain.Record

	for i := range len(s.docs) {
		id := domain.ItemID("d" + strconv.Itoa(i))
		out = append(out, domain.Record{ID: id, Hash: hashOf(encodeFiles(s.docs[id])), Subfiles: 1})
	}

	return out
}

// encodeRoot renders records as one "id hash subfiles" line each, the format of a test root index.
func encodeRoot(records []domain.Record) []byte {
	var b strings.Builder
	for _, r := range records {
		fmt.Fprintf(&b, "%s %s %d\n", r.ID, r.Hash, r.Subfiles)
	}

	return []byte(b.String())
}

// count adds one to the call counter for name; callers hold the mutex.
func (s *source) count(name string) {
	s.calls[name]++
}

// total returns the number of calls counted so far.
func (s *source) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	n := 0
	for _, v := range s.calls {
		n += v
	}

	return n
}

// reset zeroes the call counters.
func (s *source) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.calls = map[string]int{}
}

// Pointer returns the root hash and generation, or empty values for an empty library, and the
// configured failure when one is set.
func (s *source) Pointer(context.Context) (string, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.count("Pointer")

	if s.fail != nil {
		return "", 0, s.fail
	}

	if len(s.docs) == 0 {
		return "", 0, nil
	}

	return hashOf(encodeRoot(s.records())), s.generation, nil
}

// RootIndex returns the root index bytes and records for the current root hash, and an error for
// any other hash; node-hashed sources omit the bytes.
func (s *source) RootIndex(_ context.Context, hash string) ([]byte, []domain.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.count("RootIndex")

	raw := encodeRoot(s.records())
	if hashOf(raw) != hash {
		return nil, nil, errors.New("no such root")
	}

	if s.nodeHashed {
		return nil, s.records(), nil
	}

	return raw, s.records(), nil
}

// Index returns a document's index bytes and files when rec.Hash is the current one, and an error
// otherwise; node-hashed sources omit the bytes.
func (s *source) Index(_ context.Context, rec domain.Record) ([]byte, []domain.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.count("Index")

	raw := encodeFiles(s.docs[rec.ID])
	if hashOf(raw) != rec.Hash {
		return nil, nil, errors.New("no such index")
	}

	if s.nodeHashed {
		return nil, s.docs[rec.ID], nil
	}

	return raw, s.docs[rec.ID], nil
}

// DecodeRoot parses a root index and fails on a hash mismatch or a malformed line.
func (s *source) DecodeRoot(raw []byte, hash string) ([]domain.Record, error) {
	if hashOf(raw) != hash {
		return nil, errors.New("hash mismatch")
	}

	var out []domain.Record

	for line := range strings.Lines(string(raw)) {
		f := strings.Fields(line)
		if len(f) != 3 {
			return nil, errors.New("malformed")
		}

		n, _ := strconv.Atoi(f[2])
		out = append(out, domain.Record{ID: domain.ItemID(f[0]), Hash: f[1], Subfiles: n})
	}

	return out, nil
}

// DecodeFiles parses a document index with decodeFiles.
func (s *source) DecodeFiles(raw []byte, hash string) ([]domain.File, error) {
	return decodeFiles(raw, hash)
}

// Root returns the current root state: the pointer, then the records of its root index.
func (s *source) Root(ctx context.Context) (port.RootState, error) {
	hash, gen, err := s.Pointer(ctx)
	if err != nil || hash == "" {
		return port.RootState{}, err
	}

	_, recs, err := s.RootIndex(ctx, hash)

	return port.RootState{Hash: hash, Generation: gen, Records: recs}, err
}

// CommitRoot installs records as the new root and bumps the generation, or fails with
// port.ErrRootConflict when base is not the current generation.
func (s *source) CommitRoot(_ context.Context, base port.RootState, records []domain.Record) (port.RootState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.count("CommitRoot")

	if base.Generation != s.generation {
		return port.RootState{}, port.ErrRootConflict
	}

	s.generation++

	return port.RootState{Hash: hashOf(encodeRoot(records)), Generation: s.generation, Records: records}, nil
}

// Files returns the files of the document's index.
func (s *source) Files(ctx context.Context, rec domain.Record) ([]domain.File, error) {
	_, files, err := s.Index(ctx, rec)
	return files, err
}

// PutIndex stores files as the document's index and returns its record.
func (s *source) PutIndex(_ context.Context, id domain.ItemID, files []domain.File) (domain.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.count("PutIndex")
	s.docs[id] = files

	return domain.Record{ID: id, Hash: hashOf(encodeFiles(files)), Subfiles: len(files)}, nil
}

// store is a profile's cache in a temporary directory.
func store(t testing.TB) *blobcache.Cache {
	t.Helper()
	return blobcache.New(filepath.Join(t.TempDir(), "default"), 1<<20, porttest.NewClock(time.Unix(1_700_000_000, 0)), nil)
}

// read loads the whole library the way the library use case does: the
// root, then every record's index.
func read(t *testing.T, c *indexcache.Cache) (port.RootState, [][]domain.File) {
	t.Helper()

	state, err := c.Root(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var all [][]domain.File

	for _, rec := range state.Records {
		files, err := c.Files(context.Background(), rec)
		if err != nil {
			t.Fatal(err)
		}

		all = append(all, files)
	}

	return state, all
}

// newCache returns an indexcache.Cache over src and st for the default profile with the given mode,
// TTL, clock and logger.
func newCache(src *source, st indexcache.Store, clk port.Clock, mode indexcache.Mode, ttl time.Duration, log *slog.Logger) *indexcache.Cache {
	return indexcache.New(src, st, indexcache.Options{Profile: "default", Mode: mode, TTL: ttl, Clock: clk, Log: log})
}

// TestMissThenHit pins that a cold read costs one pointer call, one root index call and one index
// call per document, and that a second read by a new cache costs only the pointer call and returns
// the same library, with and without node-hashed indexes.
func TestMissThenHit(t *testing.T) {
	t.Parallel()

	for _, nodeHashed := range []bool{false, true} {
		src := newSource(5)
		src.nodeHashed = nodeHashed
		st := store(t)
		clk := porttest.NewClock(time.Unix(1_700_000_000, 0))

		first, files := read(t, newCache(src, st, clk, indexcache.Live, 0, nil))
		if src.calls["Pointer"] != 1 || src.calls["RootIndex"] != 1 || src.calls["Index"] != 5 {
			t.Fatalf("a cold read: %v", src.calls)
		}
		// The next run, a process of its own: the root costs one call, and
		// every index is on disk.
		src.reset()

		second, again := read(t, newCache(src, st, clk, indexcache.Live, 0, nil))
		if src.total() != 1 || src.calls["Pointer"] != 1 {
			t.Fatalf("node-hashed %v: a warm read: %v", nodeHashed, src.calls)
		}

		if fmt.Sprint(first) != fmt.Sprint(second) || fmt.Sprint(files) != fmt.Sprint(again) {
			t.Fatalf("the cache changed the library:\n%v\n%v", first, second)
		}
	}
}

// TestChangedRootFetchesOnlyWhatIsNew pins that after one document changes, a new cache asks for
// the pointer, the root index and only that document's index.
func TestChangedRootFetchesOnlyWhatIsNew(t *testing.T) {
	t.Parallel()

	src := newSource(5)
	st := store(t)
	clk := porttest.NewClock(time.Unix(1_700_000_000, 0))
	read(t, newCache(src, st, clk, indexcache.Live, 0, nil))
	src.setDoc("d3", "v2")
	src.reset()

	state, _ := read(t, newCache(src, st, clk, indexcache.Live, 0, nil))
	if src.calls["Pointer"] != 1 || src.calls["RootIndex"] != 1 || src.calls["Index"] != 1 || src.total() != 3 {
		t.Fatalf("after one document changed: %v", src.calls)
	}

	if state.Generation != src.generation {
		t.Fatalf("generation %d, want %d", state.Generation, src.generation)
	}
}

// TestEmptyLibrary pins that an empty library reads as an empty root, live and then offline, and
// the offline read makes no source call.
func TestEmptyLibrary(t *testing.T) {
	t.Parallel()

	src := newSource(0)
	st := store(t)

	clk := porttest.NewClock(time.Unix(1_700_000_000, 0))
	if state, _ := read(t, newCache(src, st, clk, indexcache.Live, 0, nil)); state.Hash != "" || len(state.Records) != 0 {
		t.Fatalf("%+v", state)
	}

	src.reset()

	if state, _ := read(t, newCache(src, st, clk, indexcache.Offline, 0, nil)); state.Hash != "" || src.total() != 0 {
		t.Fatalf("%+v %v", state, src.calls)
	}
}

// TestOffline pins that offline mode fails with port.ErrOffline when nothing is cached, serves a
// cached library with no source call, warns only when the root is a day old, names a missing index,
// and refuses writes.
func TestOffline(t *testing.T) {
	t.Parallel()

	src := newSource(3)
	st := store(t)
	clk := porttest.NewClock(time.Unix(1_700_000_000, 0))

	var logs bytes.Buffer

	log := slog.New(slog.NewTextHandler(&logs, nil))

	if _, err := newCache(src, st, clk, indexcache.Offline, 0, log).Root(context.Background()); !errors.Is(err, port.ErrOffline) ||
		!strings.Contains(err.Error(), "profile default has no root") {
		t.Fatalf("offline with nothing cached: %v", err)
	}

	want, wantFiles := read(t, newCache(src, st, clk, indexcache.Live, 0, nil))
	src.reset()

	got, files := read(t, newCache(src, st, clk, indexcache.Offline, 0, log))
	if src.total() != 0 || fmt.Sprint(got) != fmt.Sprint(want) || fmt.Sprint(files) != fmt.Sprint(wantFiles) {
		t.Fatalf("an offline read: %v\n%v", src.calls, got)
	}

	if logs.Len() != 0 {
		t.Fatalf("a fresh root warned: %s", logs.String())
	}
	// A day later the root is stale: still served, with a warning.
	clk.Advance(25 * time.Hour)

	if _, err := newCache(src, st, clk, indexcache.Offline, 0, log).Root(context.Background()); err != nil ||
		!strings.Contains(logs.String(), "last confirmed 25h0m0s ago") {
		t.Fatalf("%v %q", err, logs.String())
	}
	// An index the cache lacks is an error that names it, and the root
	// index too.
	st.Drop("indexes", want.Records[1].Hash)

	c := newCache(src, st, clk, indexcache.Offline, 0, nil)
	if _, err := c.Files(context.Background(), want.Records[1]); !errors.Is(err, port.ErrOffline) || !strings.Contains(err.Error(), "the index of d1") {
		t.Fatalf("%v", err)
	}

	st.Drop("indexes", want.Hash)

	if _, err := c.Root(context.Background()); !errors.Is(err, port.ErrOffline) || !strings.Contains(err.Error(), "the root index") {
		t.Fatalf("%v", err)
	}
	// Nothing is written offline.
	if _, err := c.CommitRoot(context.Background(), want, nil); !errors.Is(err, port.ErrOffline) {
		t.Fatal(err)
	}

	if _, err := c.PutIndex(context.Background(), "d9", nil); !errors.Is(err, port.ErrOffline) {
		t.Fatal(err)
	}

	if src.total() != 0 {
		t.Fatalf("offline asked %v", src.calls)
	}
}

// TestTTL pins that a fresh read within the TTL skips the source, a live read always asks the
// pointer, a read past the TTL asks it again, and a zero TTL never skips it.
func TestTTL(t *testing.T) {
	t.Parallel()

	src := newSource(3)
	st := store(t)
	clk := porttest.NewClock(time.Unix(1_700_000_000, 0))
	read(t, newCache(src, st, clk, indexcache.Live, 0, nil))

	src.reset()
	clk.Advance(4 * time.Minute)
	read(t, newCache(src, st, clk, indexcache.Fresh, 5*time.Minute, nil))

	if src.total() != 0 {
		t.Fatalf("within the TTL: %v", src.calls)
	}
	// Live mode, a write's, asks whatever the TTL says.
	read(t, newCache(src, st, clk, indexcache.Live, 5*time.Minute, nil))

	if src.calls["Pointer"] != 1 {
		t.Fatalf("a live read within the TTL: %v", src.calls)
	}
	// The live read confirmed the root again: the TTL counts from it.
	src.reset()
	clk.Advance(6 * time.Minute)
	read(t, newCache(src, st, clk, indexcache.Fresh, 5*time.Minute, nil))

	if src.calls["Pointer"] != 1 {
		t.Fatalf("past the TTL: %v", src.calls)
	}
	// A zero TTL never skips the root.
	src.reset()
	read(t, newCache(src, st, clk, indexcache.Fresh, 0, nil))

	if src.calls["Pointer"] != 1 {
		t.Fatalf("a zero TTL: %v", src.calls)
	}
}

// TestDamagedEntriesAreMisses pins that a cached index that is not JSON, has changed bytes or
// carries another hash, and a broken root entry, are read as misses and refetched, after which the
// next read is warm.
func TestDamagedEntriesAreMisses(t *testing.T) {
	t.Parallel()

	src := newSource(3)
	dir := filepath.Join(t.TempDir(), "default")
	clk := porttest.NewClock(time.Unix(1_700_000_000, 0))
	st := blobcache.New(dir, 1<<20, clk, nil)
	state, _ := read(t, newCache(src, st, clk, indexcache.Live, 0, nil))

	damage := map[string][]byte{
		state.Records[0].Hash: []byte("not json"),
		state.Records[1].Hash: []byte(`{"v":1,"kind":"files","hash":"` + state.Records[1].Hash + `","raw":"dGFtcGVyZWQ="}`),
		state.Records[2].Hash: []byte(`{"v":1,"kind":"files","hash":"` + state.Hash + `"}`),
	}
	for hash, data := range damage {
		if err := os.WriteFile(filepath.Join(dir, "indexes", hash), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "state", "root"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	src.reset()

	_, files := read(t, newCache(src, st, clk, indexcache.Live, 0, nil))
	if src.calls["Index"] != 3 || len(files) != 3 || len(files[1]) != 1 {
		t.Fatalf("damaged entries: %v %v", src.calls, files)
	}
	// They were replaced: the next read is warm again.
	src.reset()
	read(t, newCache(src, st, clk, indexcache.Live, 0, nil))

	if src.total() != 1 {
		t.Fatalf("%v", src.calls)
	}
}

// TestWritesFillTheCache pins that PutIndex and CommitRoot leave the new library readable offline
// without a source call, and that a conflicting commit does not move the cached root.
func TestWritesFillTheCache(t *testing.T) {
	t.Parallel()

	src := newSource(2)
	st := store(t)
	clk := porttest.NewClock(time.Unix(1_700_000_000, 0))
	c := newCache(src, st, clk, indexcache.Live, 0, nil)
	state, _ := read(t, c)

	rec, err := c.PutIndex(context.Background(), "d2", []domain.File{{Name: "d2.metadata", Hash: hashOf([]byte("new")), Size: 3}})
	if err != nil {
		t.Fatal(err)
	}

	root, err := c.CommitRoot(context.Background(), state, append(state.Records, rec))
	if err != nil {
		t.Fatal(err)
	}
	// Offline sees the write without having read it back.
	src.reset()

	got, files := read(t, newCache(src, st, clk, indexcache.Offline, 0, nil))
	if src.total() != 0 || got.Hash != root.Hash || got.Generation != root.Generation || len(files) != 3 || files[2][0].Name != "d2.metadata" {
		t.Fatalf("%v %+v %v", src.calls, got, files)
	}
	// A conflict leaves the cached root alone.
	if _, err := c.CommitRoot(context.Background(), state, nil); !errors.Is(err, port.ErrRootConflict) {
		t.Fatal(err)
	}

	if again, _ := read(t, newCache(src, st, clk, indexcache.Offline, 0, nil)); again.Hash != root.Hash {
		t.Fatal("a failed commit moved the cached root")
	}
}

// TestSourceErrors pins that a source failure is returned from Root, and that Files fails for an
// index the source does not have.
func TestSourceErrors(t *testing.T) {
	t.Parallel()

	src := newSource(2)
	src.fail = errors.New("offline network")

	c := newCache(src, store(t), porttest.NewClock(time.Unix(0, 0)), indexcache.Live, 0, nil)
	if _, err := c.Root(context.Background()); !errors.Is(err, src.fail) {
		t.Fatal(err)
	}

	if _, err := c.Files(context.Background(), domain.Record{ID: "x", Hash: hashOf([]byte("x"))}); err == nil {
		t.Fatal("a missing index read")
	}
}

// Processes reading and writing the same cache at once see whole entries
// or none: every read returns the library.
func TestConcurrentProcesses(t *testing.T) {
	t.Parallel()

	src := newSource(20)
	dir := filepath.Join(t.TempDir(), "default")
	clk := porttest.NewClock(time.Unix(1_700_000_000, 0))

	want, _ := read(t, newCache(src, blobcache.New(dir, 1<<20, clk, nil), clk, indexcache.Live, 0, nil))
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup

	errs := make(chan error, 16)

	for range 16 {
		wg.Go(func() {
			c := newCache(src, blobcache.New(dir, 1<<20, clk, nil), clk, indexcache.Live, 0, nil)

			state, err := c.Root(context.Background())
			if err == nil && state.Hash != want.Hash {
				err = errors.New("another root")
			}

			for _, rec := range state.Records {
				if _, ferr := c.Files(context.Background(), rec); ferr != nil {
					err = ferr
				}
			}

			errs <- err
		})
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	src.reset()
	read(t, newCache(src, blobcache.New(dir, 1<<20, clk, nil), clk, indexcache.Offline, 0, nil))

	if src.total() != 0 {
		t.Fatalf("%v", src.calls)
	}
}

// TestNewNeedsItsParts pins that New panics without a source, a store or a clock.
func TestNewNeedsItsParts(t *testing.T) {
	t.Parallel()

	for name, build := range map[string]func(){
		"source": func() { indexcache.New(nil, store(t), indexcache.Options{Clock: porttest.NewClock(time.Unix(0, 0))}) },
		"store": func() {
			indexcache.New(newSource(0), nil, indexcache.Options{Clock: porttest.NewClock(time.Unix(0, 0))})
		},
		"clock": func() { indexcache.New(newSource(0), store(t), indexcache.Options{}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("no %s did not panic", name)
				}
			}()

			build()
		}()
	}
}

// sizeSource reports the same node hashes across a size correction.
type sizeSource struct {
	*source
	size int64
}

// RootIndex returns the root records with the corrected size.
func (s *sizeSource) RootIndex(context.Context, string) ([]byte, []domain.Record, error) {
	records := s.records()
	records[0].Size = s.size

	return nil, records, nil
}

// Index returns a single metadata file with the corrected size.
func (s *sizeSource) Index(context.Context, domain.Record) ([]byte, []domain.File, error) {
	return nil, []domain.File{{Name: "d0.metadata", Hash: s.docs["d0"][0].Hash, Size: s.size}}, nil
}

// TestNodeSizeChange pins that a size correction under unchanged node hashes replaces the cached records and files.
func TestNodeSizeChange(t *testing.T) {
	t.Parallel()

	src := &sizeSource{source: newSource(1), size: 10}
	st := store(t)
	cache := indexcache.New(src, st, indexcache.Options{Clock: porttest.NewClock(porttest.Epoch)})
	before, _ := read(t, cache)
	src.generation++
	src.size++

	after, files := read(t, cache)
	if before.Hash != after.Hash || after.Records[0].Size != src.size || files[0][0].Size != src.size {
		t.Fatalf("root %+v, files %v", after, files)
	}

	cloud := porttest.NewCloud()
	file := cloud.Put("d0.metadata", []byte("metadata"))
	st.Put(file.Hash, []byte("metadata"))

	file.Size++
	if _, err := indexcache.NewBlobs(cloud, st, nil).Read(t.Context(), file); err != nil || cloud.Count("Read") != 1 {
		t.Fatalf("read: %v %v", cloud.Calls(), err)
	}
}

// TestLegacyIndexes pins that cache entries written without a generation are still read.
func TestLegacyIndexes(t *testing.T) {
	t.Parallel()

	for _, node := range []bool{false, true} {
		src, st := newSource(1), store(t)
		src.nodeHashed = node
		clk := porttest.NewClock(porttest.Epoch)
		live := newCache(src, st, clk, indexcache.Live, 0, nil)

		root, _ := read(t, live)
		for _, hash := range []string{root.Hash, root.Records[0].Hash} {
			data, _ := st.Entry(blobcache.SpaceIndexes, hash)

			var entry map[string]json.RawMessage
			if err := json.Unmarshal(data, &entry); err != nil {
				t.Fatal(err)
			}

			delete(entry, "generation")
			delete(entry, "size")

			data, err := json.Marshal(entry)
			if err != nil {
				t.Fatal(err)
			}

			st.PutEntry(blobcache.SpaceIndexes, hash, data)
		}

		src.reset()
		read(t, newCache(src, st, clk, indexcache.Offline, 0, nil))
		read(t, live)
		read(t, live)

		want := 0
		if node {
			want = 1
		}

		if src.calls["RootIndex"] != want || src.calls["Index"] != want {
			t.Errorf("node=%v: %v", node, src.calls)
		}
	}
}

// TestBlobCacheSizes pins that a cached blob is used when its size is unknown and refetched, with a debug log, when it disagrees with the index.
func TestBlobCacheSizes(t *testing.T) {
	t.Parallel()
	cloud, st := porttest.NewCloud(), store(t)
	f := cloud.Put("page.rm", []byte("ink"))
	st.Put(f.Hash, []byte("ink"))

	var logs strings.Builder

	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	b := indexcache.NewBlobs(cloud, st, log)

	f.Size = 0
	if data, err := b.Read(t.Context(), f); err != nil || string(data) != "ink" || cloud.Count("Read") != 0 {
		t.Errorf("unknown size: %q %v %v", data, err, cloud.Calls())
	}

	var buf bytes.Buffer
	if err := b.Download(t.Context(), f, &buf, nil); err != nil || buf.String() != "ink" || cloud.Count("Download") != 0 {
		t.Errorf("unknown size: %q %v %v", buf.String(), err, cloud.Calls())
	}

	if logs.Len() != 0 {
		t.Errorf("unknown size: %s", logs.String())
	}

	f.Size = 4
	if _, err := b.Read(t.Context(), f); err != nil || !strings.Contains(logs.String(), "level=DEBUG") || !strings.Contains(logs.String(), "size mismatch") {
		t.Errorf("read mismatch: %v %s", err, logs.String())
	}

	logs.Reset()
	buf.Reset()

	if err := b.Download(t.Context(), f, &buf, nil); err != nil || buf.String() != "ink" || cloud.Count("Download") != 1 || !strings.Contains(logs.String(), "size mismatch") {
		t.Errorf("size mismatch: %q %v %v", buf.String(), err, cloud.Calls())
	}
}
