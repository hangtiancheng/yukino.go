package lsm_tree

import (
	"bytes"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/hangtiancheng/yukino.go/components/lsm_tree/memtable"
	"github.com/hangtiancheng/yukino.go/components/lsm_tree/wal"
)

type Tree struct {
	conf *Config

	dataLock sync.RWMutex

	levelLocks []sync.RWMutex

	memTable memtable.MemTable

	rOnlyMemTable []*memTableCompactItem

	walWriter *wal.WALWriter

	nodes [][]*Node

	memCompactC chan struct{}

	levelCompactC chan int

	stopChan chan struct{}

	memTableIndex int

	levelToSeq []atomic.Int32

	closeOnce sync.Once

	compactDone chan struct{}

	destroyWG sync.WaitGroup
}

func NewTree(conf *Config) (*Tree, error) {
	if conf == nil {
		return nil, fmt.Errorf("nil lsm tree config")
	}
	repair(conf)
	if err := conf.check(); err != nil {
		return nil, err
	}
	t := Tree{
		conf:          conf,
		memCompactC:   make(chan struct{}, 1),
		levelCompactC: make(chan int),
		stopChan:      make(chan struct{}),
		levelToSeq:    make([]atomic.Int32, conf.MaxLevel),
		nodes:         make([][]*Node, conf.MaxLevel),
		levelLocks:    make([]sync.RWMutex, conf.MaxLevel),
	}

	if err := t.constructTree(); err != nil {
		t.Close()
		return nil, err
	}

	t.compactDone = make(chan struct{})
	go t.compact()

	if err := t.constructMemtable(); err != nil {
		t.Close()
		return nil, err
	}

	return &t, nil
}

func (t *Tree) Close() {
	t.closeOnce.Do(func() {
		close(t.stopChan)

		if t.compactDone != nil {
			<-t.compactDone
		}

		t.destroyWG.Wait()

		t.dataLock.Lock()
		if t.walWriter != nil {
			t.walWriter.Close()
		}
		t.dataLock.Unlock()

		for i := 0; i < len(t.nodes); i++ {
			t.levelLocks[i].Lock()
			for j := 0; j < len(t.nodes[i]); j++ {
				t.nodes[i][j].Close()
			}
			t.levelLocks[i].Unlock()
		}
	})
}

func (t *Tree) Put(key, value []byte) error {
	t.dataLock.Lock()
	defer t.dataLock.Unlock()

	if err := t.walWriter.Write(key, value); err != nil {
		return err
	}

	t.memTable.Put(key, value)

	if uint64(t.memTable.Size()*5/4) <= t.conf.SSTSize {
		return nil
	}

	return t.refreshMemTableLocked()
}

func (t *Tree) Get(key []byte) ([]byte, bool, error) {
	t.dataLock.RLock()
	value, ok := t.memTable.Get(key)
	if ok {
		t.dataLock.RUnlock()
		return value, true, nil
	}

	for _, v := range slices.Backward(t.rOnlyMemTable) {
		value, ok = v.memTable.Get(key)
		if ok {
			t.dataLock.RUnlock()
			return value, true, nil
		}
	}
	t.dataLock.RUnlock()

	var err error
	t.levelLocks[0].RLock()
	for _, v := range slices.Backward(t.nodes[0]) {
		if value, ok, err = v.Get(key); err != nil {
			t.levelLocks[0].RUnlock()
			return nil, false, err
		}
		if ok {
			t.levelLocks[0].RUnlock()
			return value, true, nil
		}
	}
	t.levelLocks[0].RUnlock()

	for level := 1; level < len(t.nodes); level++ {
		t.levelLocks[level].RLock()
		node, ok := t.levelBinarySearch(level, key, 0, len(t.nodes[level])-1)
		if !ok {
			t.levelLocks[level].RUnlock()
			continue
		}
		if value, ok, err = node.Get(key); err != nil {
			t.levelLocks[level].RUnlock()
			return nil, false, err
		}
		if ok {
			t.levelLocks[level].RUnlock()
			return value, true, nil
		}
		t.levelLocks[level].RUnlock()
	}

	return nil, false, nil
}

func (t *Tree) refreshMemTableLocked() error {
	oldItem := memTableCompactItem{
		walFile:  t.walFile(),
		memTable: t.memTable,
	}
	oldWriter := t.walWriter
	t.memTableIndex++
	if err := t.newMemTable(); err != nil {
		t.memTableIndex--
		return err
	}
	t.rOnlyMemTable = append(t.rOnlyMemTable, &oldItem)
	t.notifyFlush()
	return oldWriter.Close()
}

// Notifications may coalesce. The queue under dataLock determines flush order.
func (t *Tree) notifyFlush() {
	select {
	case t.memCompactC <- struct{}{}:
	default:
	}
}

func (t *Tree) levelBinarySearch(level int, key []byte, start, end int) (*Node, bool) {
	// A separator can be smaller than the preceding table's last key.
	// Locate the first inclusive upper bound before checking the separator.
	nodes := t.nodes[level]
	for start <= end {
		mid := start + (end-start)/2
		if bytes.Compare(nodes[mid].endKey, key) < 0 {
			start = mid + 1
		} else {
			end = mid - 1
		}
	}
	if start >= len(nodes) || (len(key) > 0 && bytes.Compare(nodes[start].startKey, key) >= 0) {
		return nil, false
	}
	return nodes[start], true
}

func (t *Tree) newMemTable() error {
	memTable := t.conf.MemTableConstructor()
	if memTable == nil {
		return fmt.Errorf("memtable constructor returned nil")
	}
	walWriter, err := wal.NewWALWriter(t.walFile())
	if err != nil {
		return err
	}
	t.walWriter = walWriter
	t.memTable = memTable
	return nil
}
