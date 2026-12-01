package main

import (
	"testing"
	"time"

	"github.com/hangtiancheng/yukino.go/components/raft"
)

// End-to-end: a proposal must travel through the raft node, get committed on
// the single-node cluster, and be applied to the kv store via commitC. The
// proxy used to drop Ready without applying CommittedEntries, so nothing was
// ever stored.
func TestProxyAppliesCommittedEntries(t *testing.T) {
	proposeC := make(chan string, 1)
	confChangeC := make(chan raft.ConfChange)
	commitC := newRaftProxy(1, []string{"node1"}, proposeC, confChangeC)
	store := newKVStore(proposeC, commitC)

	deadline := time.After(10 * time.Second)
	nextPropose := time.Now()
	for {
		store.RLock()
		v, ok := store.core["/hello"]
		store.RUnlock()
		if ok {
			if v != "world" {
				t.Fatalf(`core["/hello"] = %q, want "world"`, v)
			}
			return
		}

		// Proposals made before the leader is elected are dropped by design,
		// so keep proposing until the entry is applied.
		if time.Now().After(nextPropose) {
			store.Propose("/hello", "world")
			nextPropose = time.Now().Add(200 * time.Millisecond)
		}

		select {
		case <-deadline:
			t.Fatal("proposal was never committed and applied")
		case <-time.After(10 * time.Millisecond):
		}
	}
}
