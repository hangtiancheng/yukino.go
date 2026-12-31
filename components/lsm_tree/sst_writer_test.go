package lsm_tree

import (
	"testing"
)

func Test_SSTWriter(t *testing.T) {
	conf, err := NewConfig(t.TempDir(), WithSSTDataBlockSize(16))
	if err != nil {
		t.Error(err)
		return
	}
	sstWriter, err := NewSSTWriter("test.sst", conf)
	if err != nil {
		t.Error(err)
		return
	}
	defer sstWriter.Close()

	sstWriter.Append([]byte("a"), []byte("b"))
	sstWriter.Append([]byte("ab"), []byte("cd"))
	sstWriter.Append([]byte("e"), []byte("f"))
	sstWriter.Append([]byte("ef"), []byte("gh"))

	_, blockToFilter, index := sstWriter.Finish()
	if err := sstWriter.Err(); err != nil {
		t.Fatal(err)
	}
	if len(blockToFilter) != 2 {
		t.Errorf("unexpect filter len: %d", len(blockToFilter))
	}

	if _, ok := blockToFilter[0]; !ok {
		t.Error("miss filter key: 0")
	}

	if _, ok := blockToFilter[16]; !ok {
		t.Error("miss filter key: 16")
	}

	if len(index) != 3 {
		t.Fatalf("unexpected index length: %d", len(index))
	}

	if string(index[0].Key) != "`" || index[0].PrevBlockOffset != 0 || index[0].PrevBlockSize != 0 {
		t.Errorf("invalid index0: %+v, key: %s", index[0], index[0].Key)
	}

	if string(index[1].Key) != "e" || index[1].PrevBlockOffset != 0 || index[1].PrevBlockSize != 16 {
		t.Errorf("invalid index1: %+v", index[1])
	}

	// The last block holds only "ef" and "gh" plus three one-byte lengths.
	if string(index[2].Key) != "ef" || index[2].PrevBlockOffset != 16 || index[2].PrevBlockSize != 7 {
		t.Errorf("invalid index2: %+v", index[2])
	}
}

func TestInterleavedSSTWriters(t *testing.T) {
	conf, err := NewConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writers := make(map[string]*SSTWriter)
	for _, name := range []string{"0_1.sst", "0_2.sst"} {
		w, err := NewSSTWriter(name, conf)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		w.Append([]byte(name), []byte("v"))
		writers[name] = w
	}
	for name, w := range writers {
		_, filters, _ := w.Finish()
		if w.Err() != nil || len(filters) != 1 || !conf.Filter.Exist(filters[0], []byte(name)) {
			t.Fatalf("%s lost its data block: %v", name, w.Err())
		}
		reader, err := NewSSTReader(name, conf)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		rows, err := reader.ReadData()
		if err != nil || len(rows) != 1 || string(rows[0].Key) != name {
			t.Fatalf("%s: %v %v", name, rows, err)
		}
	}
}

func TestUnfinishedWriterPreservesPublishedSST(t *testing.T) {
	conf, err := NewConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const name = "0_1.sst"
	w, err := NewSSTWriter(name, conf)
	if err != nil {
		t.Fatal(err)
	}
	w.Append([]byte("k"), []byte("v"))
	w.Finish()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	replacement, err := NewSSTWriter(name, conf)
	if err != nil {
		t.Fatal(err)
	}
	if err := replacement.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := NewSSTReader(name, conf)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	rows, err := reader.ReadData()
	if err != nil || len(rows) != 1 || string(rows[0].Value) != "v" {
		t.Fatalf("%v %v", rows, err)
	}
}
