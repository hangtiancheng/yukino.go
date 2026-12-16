package lsm_tree

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hangtiancheng/yukino.go/components/lsm_tree/memtable"
)

type memTableCompactItem struct {
	walFile  string
	memTable memtable.MemTable
}

func (t *Tree) compact() {
	defer close(t.compactDone)

	for {
		select {
		case <-t.stopChan:
			return
		case <-t.memCompactC:
			t.compactMemTable()
		case level := <-t.levelCompactC:
			t.compactLevel(level)
		}
	}
}

func (t *Tree) compactLevel(level int) {
	if len(t.nodes[level]) == 0 {
		return
	}

	pickedNodes := t.pickCompactNodes(level)
	if len(pickedNodes) == 0 {
		return
	}

	kvs, err := t.pickedNodesToKVs(pickedNodes)
	if err != nil || len(kvs) == 0 {
		return
	}

	// Build the entire replacement before changing either searchable level.
	seq := t.levelToSeq[level+1].Load()
	limit := t.conf.SSTSize * uint64(math.Pow10(level+1))
	var outputs []*Node
	for len(kvs) > 0 {
		seq++
		node, n, err := t.writeCompactNode(level+1, seq, kvs, limit)
		if err != nil {
			for _, output := range outputs {
				output.Destroy()
			}
			return
		}
		outputs = append(outputs, node)
		kvs = kvs[n:]
	}
	t.replaceNodes(level, pickedNodes, outputs)
	t.tryTriggerCompact(level + 1)
}

func (t *Tree) pickCompactNodes(level int) []*Node {
	// L0 is ordered by age. Always move an oldest prefix, otherwise
	// an older overlapping table left in L0 can shadow a newer value.
	source := t.nodes[level][:len(t.nodes[level])/2+1]
	startKey, endKey := source[0].Start(), source[0].End()
	for _, node := range source[1:] {
		if bytes.Compare(node.Start(), startKey) < 0 {
			startKey = node.Start()
		}
		if bytes.Compare(node.End(), endKey) > 0 {
			endKey = node.End()
		}
	}
	var picked []*Node
	for _, node := range t.nodes[level+1] {
		if bytes.Compare(endKey, node.Start()) >= 0 && bytes.Compare(startKey, node.End()) <= 0 {
			picked = append(picked, node)
		}
	}
	// The source values overwrite the older destination values.
	return append(picked, source...)
}

func (t *Tree) pickedNodesToKVs(pickedNodes []*Node) ([]*KV, error) {
	memtable := t.conf.MemTableConstructor()
	if memtable == nil {
		return nil, fmt.Errorf("memtable constructor returned nil")
	}
	for _, node := range pickedNodes {
		kvs, err := node.GetAll()
		if err != nil {
			return nil, err
		}
		for _, kv := range kvs {
			memtable.Put(kv.Key, kv.Value)
		}
	}

	_kvs := memtable.All()
	kvs := make([]*KV, 0, len(_kvs))
	for _, kv := range _kvs {
		kvs = append(kvs, &KV{
			Key:   kv.Key,
			Value: kv.Value,
		})
	}

	return kvs, nil
}

func (t *Tree) writeCompactNode(level int, seq int32, kvs []*KV, limit uint64) (*Node, int, error) {
	file := t.sstFile(level, seq)
	w, err := NewSSTWriter(file, t.conf)
	if err != nil {
		return nil, 0, err
	}
	n := 0
	for n < len(kvs) && w.Size() <= limit {
		w.Append(kvs[n].Key, kvs[n].Value)
		n++
	}
	size, filters, index := w.Finish()
	closeErr := w.Close()
	if w.Err() != nil {
		return nil, 0, w.Err()
	}
	if closeErr != nil {
		_ = os.Remove(path.Join(t.conf.Dir, file))
		return nil, 0, closeErr
	}
	reader, err := NewSSTReader(file, t.conf)
	if err != nil {
		_ = os.Remove(path.Join(t.conf.Dir, file))
		return nil, 0, err
	}
	return NewNode(t.conf, file, reader, level, seq, size, filters, index), n, nil
}

func (t *Tree) replaceNodes(level int, nodes, outputs []*Node) {
	removed := make(map[*Node]bool, len(nodes))
	for _, node := range nodes {
		removed[node] = true
	}
	dest := level + 1
	t.levelLocks[level].Lock()
	t.levelLocks[dest].Lock()
	for i := level; i <= dest; i++ {
		t.nodes[i] = slices.DeleteFunc(t.nodes[i], func(n *Node) bool { return removed[n] })
	}
	t.nodes[dest] = append(t.nodes[dest], outputs...)
	slices.SortFunc(t.nodes[dest], func(a, b *Node) int { return bytes.Compare(a.End(), b.End()) })
	t.levelToSeq[dest].Store(outputs[len(outputs)-1].seq)
	t.levelLocks[dest].Unlock()
	t.levelLocks[level].Unlock()

	t.destroyWG.Add(1)
	go func() {
		defer t.destroyWG.Done()
		for _, node := range nodes {
			node.Destroy()
		}
	}()
}

func (t *Tree) compactMemTable() {
	t.dataLock.RLock()
	if len(t.rOnlyMemTable) == 0 {
		t.dataLock.RUnlock()
		return
	}
	item := t.rOnlyMemTable[0]
	t.dataLock.RUnlock()

	if err := t.flushMemTable(item.memTable); err != nil {
		return
	}

	t.dataLock.Lock()
	t.rOnlyMemTable[0] = nil
	t.rOnlyMemTable = t.rOnlyMemTable[1:]
	if len(t.rOnlyMemTable) > 0 {
		t.notifyFlush()
	}
	t.dataLock.Unlock()

	_ = os.Remove(item.walFile)
}

func (t *Tree) flushMemTable(memTable memtable.MemTable) error {
	if memTable.EntriesCnt() == 0 {
		return nil
	}
	seq := t.levelToSeq[0].Load() + 1

	sstWriter, err := NewSSTWriter(t.sstFile(0, seq), t.conf)
	if err != nil {
		return err
	}
	defer sstWriter.Close()

	for _, kv := range memTable.All() {
		sstWriter.Append(kv.Key, kv.Value)
	}

	size, blockToFilter, index := sstWriter.Finish()
	if err := sstWriter.Err(); err != nil {
		return err
	}
	if err := sstWriter.Close(); err != nil {
		_ = os.Remove(path.Join(t.conf.Dir, t.sstFile(0, seq)))
		return err
	}

	if err := t.insertNode(0, seq, size, blockToFilter, index); err != nil {
		_ = os.Remove(path.Join(t.conf.Dir, t.sstFile(0, seq)))
		return err
	}
	t.tryTriggerCompact(0)
	return nil
}

func (t *Tree) tryTriggerCompact(level int) {
	if level == len(t.nodes)-1 {
		return
	}

	var size uint64
	for _, node := range t.nodes[level] {
		size += node.size
	}

	if size <= t.conf.SSTSize*uint64(math.Pow10(level))*uint64(t.conf.SSTNumPerLevel) {
		return
	}

	go func() {
		select {
		case t.levelCompactC <- level:
		case <-t.stopChan:
		}
	}()
}

func (t *Tree) insertNodeWithReader(sstReader *SSTReader, level int, seq int32, size uint64, blockToFilter map[uint64][]byte, index []*Index) {
	file := t.sstFile(level, seq)
	t.levelToSeq[level].Store(seq)

	newNode := NewNode(t.conf, file, sstReader, level, seq, size, blockToFilter, index)
	if level == 0 {
		t.levelLocks[0].Lock()
		t.nodes[level] = append(t.nodes[level], newNode)
		t.levelLocks[0].Unlock()
		return
	}

	t.levelLocks[level].Lock()
	insertAt := sort.Search(len(t.nodes[level]), func(i int) bool {
		return bytes.Compare(t.nodes[level][i].End(), newNode.End()) > 0
	})
	t.nodes[level] = append(t.nodes[level], nil)
	copy(t.nodes[level][insertAt+1:], t.nodes[level][insertAt:])
	t.nodes[level][insertAt] = newNode
	t.levelLocks[level].Unlock()
}

func (t *Tree) insertNode(level int, seq int32, size uint64, blockToFilter map[uint64][]byte, index []*Index) error {
	if level < 0 || level >= len(t.nodes) {
		return fmt.Errorf("invalid sst level: %d", level)
	}
	file := t.sstFile(level, seq)
	sstReader, err := NewSSTReader(file, t.conf)
	if err != nil {
		return err
	}
	if len(index) == 0 {
		sstReader.Close()
		return fmt.Errorf("sst %s has no index", file)
	}

	t.insertNodeWithReader(sstReader, level, seq, size, blockToFilter, index)
	return nil
}

func (t *Tree) sstFile(level int, seq int32) string {
	return fmt.Sprintf("%d_%d.sst", level, seq)
}

func (t *Tree) walFile() string {
	return path.Join(t.conf.Dir, "walfile", fmt.Sprintf("%d.wal", t.memTableIndex))
}

func walFileToMemTableIndex(walFile string) int {
	rawIndex := strings.ReplaceAll(walFile, ".wal", "")
	index, _ := strconv.Atoi(rawIndex)
	return index
}
