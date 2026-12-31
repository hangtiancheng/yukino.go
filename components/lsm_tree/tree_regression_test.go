package lsm_tree

import (
	"bytes"
	"fmt"
	"testing"
	"time"
)

// waitUntil polls cond until it holds or the deadline passes.
func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}

func (t *Tree) levelSizes() (l0, l1 int) {
	t.levelLocks[0].RLock()
	l0 = len(t.nodes[0])
	t.levelLocks[0].RUnlock()
	t.levelLocks[1].RLock()
	l1 = len(t.nodes[1])
	t.levelLocks[1].RUnlock()
	return
}

// drainL0 pushes level-0 compactions (through the tree's own compact
// goroutine, so everything stays serialized) until L0 is empty.
func drainL0(t *testing.T, tree *Tree) {
	t.Helper()
	for i := 0; i < 50; i++ {
		l0, _ := tree.levelSizes()
		if l0 == 0 {
			return
		}
		select {
		case tree.levelCompactC <- 0:
		case <-tree.stopChan:
			t.Fatal("tree stopped")
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("L0 never drained")
}

// Regression: compacting L0 keys that sort BEFORE all existing L1 nodes must insert
// the new L1 node at the head of the level. The buggy insertion logic can only
// insert at index >= 1 or append at the tail, leaving the level unsorted and
// the keys unreadable.
func Test_Tree_CompactInsertAtLevelHead(t *testing.T) {
	conf, err := NewConfig(t.TempDir(),
		WithMaxLevel(4),
		WithSSTSize(2048),
		WithSSTDataBlockSize(512),
		WithSSTNumPerLevel(2),
	)
	if err != nil {
		t.Fatal(err)
	}

	tree, err := NewTree(conf)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()

	val := bytes.Repeat([]byte("v"), 8)

	// Phase 1: keys in [m, z]; flush them and drain L0 into L1.
	for i := 0; i < 500; i++ {
		if err := tree.Put([]byte(fmt.Sprintf("m%04d", i)), val); err != nil {
			t.Fatal(err)
		}
	}
	// Force the trailing partial memtable out so everything reaches disk.
	for i := 0; i < 300; i++ {
		if err := tree.Put([]byte(fmt.Sprintf("zz%04d", i)), val); err != nil {
			t.Fatal(err)
		}
	}
	if !waitUntil(t, 10*time.Second, func() bool {
		tree.dataLock.RLock()
		defer tree.dataLock.RUnlock()
		return len(tree.rOnlyMemTable) == 0
	}) {
		t.Fatal("phase 1 memtables never drained")
	}
	drainL0(t, tree)
	_, l1 := tree.levelSizes()
	if l1 == 0 {
		t.Fatal("phase 1 produced no L1 nodes")
	}

	// Phase 2: keys in [a, f]; their L1 node belongs at the HEAD of the level.
	for i := 0; i < 500; i++ {
		if err := tree.Put([]byte(fmt.Sprintf("a%04d", i)), val); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 300; i++ {
		if err := tree.Put([]byte(fmt.Sprintf("aa%04d", i)), val); err != nil {
			t.Fatal(err)
		}
	}
	if !waitUntil(t, 10*time.Second, func() bool {
		tree.dataLock.RLock()
		defer tree.dataLock.RUnlock()
		return len(tree.rOnlyMemTable) == 0
	}) {
		t.Fatal("phase 2 memtables never drained")
	}
	drainL0(t, tree)

	check := func(prefix string, n int) {
		miss := 0
		for i := 0; i < n; i++ {
			key := []byte(fmt.Sprintf("%s%04d", prefix, i))
			v, ok, err := tree.Get(key)
			if err != nil || !ok || !bytes.Equal(v, val) {
				miss++
				if miss <= 5 {
					t.Errorf("Get(%s) = (%v, %v, %v), want value", key, v, ok, err)
				}
			}
		}
		if miss > 0 {
			t.Errorf("%d/%d keys with prefix %q unreadable after compaction", miss, n, prefix)
		}
	}
	check("m", 500)
	check("zz", 300)
	check("a", 500)
	check("aa", 300)
}

// Regression: the first key of an SST whose last byte is 0x00 becomes unreachable,
// because GetSeparatorBetween("", key) underflows to a separator > key.
func Test_Tree_NulTerminatedFirstKey(t *testing.T) {
	conf, err := NewConfig(t.TempDir(),
		WithMaxLevel(4),
		WithSSTSize(1024),
		WithSSTDataBlockSize(256),
		WithSSTNumPerLevel(4),
	)
	if err != nil {
		t.Fatal(err)
	}

	tree, err := NewTree(conf)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()

	nulKey := []byte("a\x00")
	if err := tree.Put(nulKey, []byte("nul")); err != nil {
		t.Fatal(err)
	}
	// Filler keys (all greater than "a\x00") force a memtable flush so the
	// NUL key becomes the first key of an SST.
	for i := 0; i < 300; i++ {
		if err := tree.Put([]byte(fmt.Sprintf("b%04d", i)), bytes.Repeat([]byte("x"), 8)); err != nil {
			t.Fatal(err)
		}
	}

	if !waitUntil(t, 10*time.Second, func() bool {
		for level := range tree.nodes {
			tree.levelLocks[level].RLock()
			hasNode := len(tree.nodes[level]) > 0
			tree.levelLocks[level].RUnlock()
			if hasNode {
				return true
			}
		}
		return false
	}) {
		t.Fatal("no SST was flushed")
	}

	v, ok, err := tree.Get(nulKey)
	if err != nil || !ok || string(v) != "nul" {
		t.Fatalf("Get(a\\x00) = (%q, %v, %v), want (nul, true, nil)", v, ok, err)
	}
}

// Regression (restore path): SST files at level >= 1 are loaded in (level, seq)
// order. A later-sequence SST whose key range sorts BEFORE earlier ones must
// be inserted at the head of the level. The buggy insertion can only append
// or insert at index >= 1, leaving the level unsorted so Gets miss data.
func Test_Tree_RestoreInsertAtLevelHead(t *testing.T) {
	dir := t.TempDir()
	conf, err := NewConfig(dir, WithMaxLevel(4), WithSSTSize(1<<20), WithSSTDataBlockSize(16*1024), WithSSTNumPerLevel(4))
	if err != nil {
		t.Fatal(err)
	}

	writeSST := func(file string, prefix string) {
		w, err := NewSSTWriter(file, conf)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 100; i++ {
			key := []byte(fmt.Sprintf("%s%02d", prefix, i))
			w.Append(key, key)
		}
		w.Finish()
		w.Close()
	}

	// seq 1 covers [m, z]; the later seq 2 covers [a, f] and belongs at the head.
	writeSST("1_1.sst", "m")
	writeSST("1_2.sst", "a")

	tree, err := NewTree(conf)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()

	for i := 0; i < 100; i++ {
		key := []byte(fmt.Sprintf("a%02d", i))
		v, ok, err := tree.Get(key)
		if err != nil || !ok || string(v) != string(key) {
			t.Fatalf("Get(%s) = (%q, %v, %v), want value after restore", key, v, ok, err)
		}
	}
	for i := 0; i < 100; i++ {
		key := []byte(fmt.Sprintf("m%02d", i))
		v, ok, err := tree.Get(key)
		if err != nil || !ok || string(v) != string(key) {
			t.Fatalf("Get(%s) = (%q, %v, %v), want value after restore", key, v, ok, err)
		}
	}
}

func TestCompactionKeepsNewestOverlappingValue(t *testing.T) {
	conf, err := NewConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := NewTree(conf)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	// The third table intersects the first, and also overwrites a key
	// in the second. Moving it without the second would expose old data.
	for i, keys := range [][]string{{"a"}, {"z"}, {"a", "z"}, {"b"}, {"c"}, {"d"}} {
		m := conf.MemTableConstructor()
		for _, key := range keys {
			m.Put([]byte(key), []byte{byte(i)})
		}
		if err := tree.flushMemTable(m); err != nil {
			t.Fatal(err)
		}
	}
	tree.compactLevel(0)
	if got, ok, err := tree.Get([]byte("z")); err != nil || !ok || !bytes.Equal(got, []byte{2}) {
		t.Fatalf("got %v, %v, %v", got, ok, err)
	}
}

func TestEmptyKeySurvivesCompaction(t *testing.T) {
	conf, err := NewConfig(t.TempDir(), WithSSTDataBlockSize(1))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := NewTree(conf)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	m := conf.MemTableConstructor()
	m.Put(nil, []byte("first"))
	m.Put([]byte("a"), []byte("second"))
	if err := tree.flushMemTable(m); err != nil {
		t.Fatal(err)
	}
	tree.compactLevel(0)
	if got, ok, err := tree.Get(nil); err != nil || !ok || string(got) != "first" {
		t.Fatalf("got %q, %v, %v", got, ok, err)
	}
}

func TestTruncatedSSTRecordHeader(t *testing.T) {
	for _, data := range [][]byte{{0}, {0, 1}} {
		if _, err := (&SSTReader{}).ReadBlockData(data); err == nil {
			t.Errorf("accepted truncated header %v", data)
		}
	}
}
