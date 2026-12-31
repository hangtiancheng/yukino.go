package kvserver

import (
	"testing"
	"time"

	"github.com/hangtiancheng/yukino.go/apps/raft_kv/raft"
)

func TestRejectCorruptSnapshot(t *testing.T) {
	ps, err := raft.NewPersister(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := ps.Save(nil, []byte("broken")); err != nil {
		t.Fatal(err)
	}
	kv, err := NewKVServer(0, 0, nil, ps, nil, nil)
	if kv != nil || err == nil {
		t.Fatal("started with unreadable snapshot")
	}
}

func TestStopOnApplyFailure(t *testing.T) {
	for _, msg := range []raft.ApplyMsg{{SnapshotValid: true, Snapshot: []byte("broken")}, {CommandValid: true, Command: []byte("broken")}} {
		ps, err := raft.NewPersister(t.TempDir(), 0)
		if err != nil {
			t.Fatal(err)
		}
		ch := make(chan raft.ApplyMsg, 1)
		rf, err := raft.NewRaft([]*raft.Peer{nil}, 0, ps, ch, nil)
		if err != nil {
			t.Fatal(err)
		}
		kv, err := NewKVServer(0, -1, rf, ps, ch, nil)
		if err != nil {
			rf.Kill()
			t.Fatal(err)
		}
		ch <- msg
		done := make(chan struct{})
		go func() { kv.applyWG.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			kv.Stop()
			rf.Kill()
			t.Fatal("continued applying after corrupt entry")
		}
		kv.Stop()
		rf.Kill()
	}
}

func TestRejectSnapshotFromDifferentLogPosition(t *testing.T) {
	ps, err := raft.NewPersister(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := new(KVServer).makeSnapShot(17)
	if err != nil {
		t.Fatal(err)
	}
	if err = ps.Save(nil, snapshot); err != nil {
		t.Fatal(err)
	}
	ch := make(chan raft.ApplyMsg, 1)
	rf, err := raft.NewRaft([]*raft.Peer{nil}, 0, ps, ch, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rf.Kill()
	kv, err := NewKVServer(0, -1, rf, ps, ch, nil)
	if kv != nil {
		kv.Stop()
	}
	if err == nil {
		t.Fatal("accepted a snapshot ahead of the Raft log")
	}
}
