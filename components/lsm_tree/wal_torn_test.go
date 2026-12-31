package lsm_tree

import (
	"bytes"
	"os"
	"path"
	"testing"

	"github.com/hangtiancheng/yukino.go/components/lsm_tree/wal"
)

// A crash mid-append leaves a torn trailing record in the WAL. Restore must
// keep the intact prefix instead of refusing to open the tree.
func Test_WAL_RestoreTornTail(t *testing.T) {
	dir := t.TempDir()
	conf, err := NewConfig(dir, WithMaxLevel(4))
	if err != nil {
		t.Fatal(err)
	}

	walPath := path.Join(dir, "walfile", "0.wal")
	writer, err := wal.NewWALWriter(walPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Write([]byte("key1"), []byte("val1")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Write([]byte("key2"), []byte("val2")); err != nil {
		t.Fatal(err)
	}
	writer.Close()

	// Append a partial record: header of a third entry with a truncated body.
	f, err := os.OpenFile(walPath, os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{4, 4, 'k', '3'}); err != nil { // keyLen=4 but only 2 body bytes follow
		t.Fatal(err)
	}
	f.Close()

	tree, err := NewTree(conf)
	if err != nil {
		t.Fatalf("NewTree must survive a torn WAL tail, got err: %v", err)
	}
	defer tree.Close()

	for _, kv := range [][2]string{{"key1", "val1"}, {"key2", "val2"}} {
		v, ok, err := tree.Get([]byte(kv[0]))
		if err != nil || !ok || !bytes.Equal(v, []byte(kv[1])) {
			t.Fatalf("Get(%s) = (%q, %v, %v), want %s", kv[0], v, ok, err, kv[1])
		}
	}
	if _, ok, err := tree.Get([]byte("k3")); err != nil || ok {
		t.Fatalf("torn record must be dropped, got ok: %v, err: %v", ok, err)
	}
}
