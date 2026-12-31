package consistent_hash

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/hangtiancheng/yukino.go/components/consistent_hash/local"
)

func TestFnvHasher(t *testing.T) {
	hasher := NewFnvHasher()
	// FNV-1a 32-bit vectors reduced modulo MaxInt32, including the high bit.
	for key, want := range map[string]int32{"": 18652614, "abc": 440920331, "hello": 1335831723} {
		if got := hasher.Encrypt(key); got != want {
			t.Errorf("Encrypt(%q) = %d, want %d", key, got, want)
		}
	}
}

type stubEncryptor struct {
	scores map[string]int32
}

func newStubEncryptor(scores map[string]int32) *stubEncryptor {
	return &stubEncryptor{scores: scores}
}

func (s *stubEncryptor) Encrypt(origin string) int32 {
	if score, ok := s.scores[origin]; ok {
		return score
	}
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(origin))
	return int32(hasher.Sum32() % math.MaxInt32)
}

type recordingMigrator struct {
	mu    sync.Mutex
	calls []migrationCall
}

type migrationCall struct {
	from     string
	to       string
	dataKeys map[string]struct{}
}

func (r *recordingMigrator) migrate(_ context.Context, dataKeys map[string]struct{}, from, to string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, migrationCall{from: from, to: to, dataKeys: dataKeys})
	return nil
}

func (r *recordingMigrator) callsSince(n int) []migrationCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]migrationCall(nil), r.calls[n:]...)
}

func (r *recordingMigrator) total() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func TestConsistentHash_lifecycle(t *testing.T) {
	scores := map[string]int32{
		"node_a_0": 100, "node_a_1": 300, "node_a_2": 500, "node_a_3": 700, "node_a_4": 900,
		"node_b_0": 200, "node_b_1": 400, "node_b_2": 600, "node_b_3": 800, "node_b_4": 1000,
		"d00": 150, "d01": 250, "d02": 350, "d03": 450, "d04": 550,
		"d05": 650, "d06": 750, "d07": 850, "d08": 50, "d09": 950,
	}
	nodeBKeys := map[string]bool{"d00": true, "d02": true, "d04": true, "d06": true, "d09": true}

	ring := local.NewSkiplistHashRing()
	rec := &recordingMigrator{}
	ch := NewConsistentHash(ring, newStubEncryptor(scores), rec.migrate, WithReplicas(5))
	ctx := context.Background()

	if _, err := ch.GetNode(ctx, "d00"); err == nil {
		t.Fatal("GetNode on an empty ring should fail")
	}

	if err := ch.AddNode(ctx, "node_a", 0); err != nil {
		t.Fatal(err)
	}

	if err := ch.AddNode(ctx, "node_a", 1); err == nil || err.Error() != "repeat node" {
		t.Fatalf("duplicate AddNode error = %v, want repeat node", err)
	}

	for key := range scores {
		if len(key) != 3 {
			continue
		}
		node, err := ch.GetNode(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if node != "node_a" {
			t.Fatalf("GetNode(%s) = %q, want node_a", key, node)
		}
	}

	before := rec.total()
	if err := ch.AddNode(ctx, "node_b", 1); err != nil {
		t.Fatal(err)
	}

	addCalls := rec.callsSince(before)
	migrated := map[string]bool{}
	for _, call := range addCalls {
		if call.to != "node_b" || call.from != "node_a" {
			t.Fatalf("AddNode migration %s -> %s, want node_a -> node_b", call.from, call.to)
		}
		for dataKey := range call.dataKeys {
			if migrated[dataKey] {
				t.Fatalf("key %q migrated twice on AddNode", dataKey)
			}
			migrated[dataKey] = true
		}
	}
	for dataKey := range nodeBKeys {
		if !migrated[dataKey] {
			t.Fatalf("key %q was not migrated to node_b", dataKey)
		}
	}
	if len(migrated) != len(nodeBKeys) {
		t.Fatalf("unexpected keys migrated: %v", migrated)
	}

	for dataKey, want := range map[string]string{
		"d00": "node_b", "d01": "node_a", "d02": "node_b", "d03": "node_a",
		"d04": "node_b", "d05": "node_a", "d06": "node_b", "d07": "node_a",
		"d08": "node_a", "d09": "node_b",
	} {
		if node, err := ch.GetNode(ctx, dataKey); err != nil {
			t.Fatal(err)
		} else if node != want {
			t.Fatalf("GetNode(%s) = %q, want %q", dataKey, node, want)
		}
	}

	if err := ch.RemoveNode(ctx, "node_x"); err == nil || err.Error() != "invalid node id" {
		t.Fatalf("RemoveNode of unknown node error = %v, want invalid node id", err)
	}

	before = rec.total()
	if err := ch.RemoveNode(ctx, "node_b"); err != nil {
		t.Fatal(err)
	}

	removeCalls := rec.callsSince(before)
	migrated = map[string]bool{}
	for _, call := range removeCalls {
		if call.from != "node_b" || call.to != "node_a" {
			t.Fatalf("RemoveNode migration %s -> %s, want node_b -> node_a", call.from, call.to)
		}
		for dataKey := range call.dataKeys {
			if migrated[dataKey] {
				t.Fatalf("key %q migrated twice on RemoveNode", dataKey)
			}
			migrated[dataKey] = true
		}
	}
	if len(migrated) != len(nodeBKeys) {
		t.Fatalf("RemoveNode migrated %v, want exactly node_b's keys", migrated)
	}

	for dataKey := range scores {
		if len(dataKey) != 3 {
			continue
		}
		if node, err := ch.GetNode(ctx, dataKey); err != nil {
			t.Fatal(err)
		} else if node != "node_a" {
			t.Fatalf("after RemoveNode, GetNode(%s) = %q, want node_a", dataKey, node)
		}
	}
}

func TestConsistentHash_concurrent(t *testing.T) {
	ring := local.NewSkiplistHashRing()
	ch := NewConsistentHash(ring, NewFnvHasher(), func(_ context.Context, _ map[string]struct{}, _, _ string) error {
		return nil
	}, WithReplicas(5))
	ctx := context.Background()

	if err := ch.AddNode(ctx, "seed", 1); err != nil {
		t.Fatal(err)
	}

	const workers = 4
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			nodeID := fmt.Sprintf("node_%d", w)
			if err := ch.AddNode(ctx, nodeID, 1); err != nil {
				t.Errorf("AddNode: %v", err)
				return
			}
			for i := 0; i < 50; i++ {
				if _, err := ch.GetNode(ctx, fmt.Sprintf("key_%d_%d", w, i)); err != nil {
					t.Errorf("GetNode: %v", err)
					return
				}
			}
			if err := ch.RemoveNode(ctx, nodeID); err != nil {
				t.Errorf("RemoveNode: %v", err)
				return
			}
		}(w)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("concurrent AddNode/GetNode/RemoveNode deadlocked")
	}

	nodes, err := ring.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		t.Fatalf("nodes after churn = %v, want only the seed", nodes)
	}
}

func TestRemoveAdjacentReplicasOnce(t *testing.T) {
	for _, second := range []int32{100, 200} {
		rec := &recordingMigrator{}
		ring := local.NewSkiplistHashRing()
		ch := NewConsistentHash(ring, newStubEncryptor(map[string]int32{"a_0": 100, "a_1": second, "b_0": 300, "b_1": 400, "key": 80}), rec.migrate, WithReplicas(2))
		ctx := t.Context()
		for _, id := range []string{"a", "b"} {
			if err := ch.AddNode(ctx, id, 1); err != nil {
				t.Fatal(err)
			}
		}
		if id, err := ch.GetNode(ctx, "key"); err != nil || id != "a" {
			t.Fatal(id, err)
		}
		if err := ch.RemoveNode(ctx, "a"); err != nil {
			t.Fatal(err)
		}
		if calls := rec.callsSince(0); len(calls) != 1 || calls[0].to != "b" {
			t.Fatalf("score %d: calls %+v", second, calls)
		}
	}
}

func TestRemoveRetryAfterMigratorFailure(t *testing.T) {
	fail := true
	ring := local.NewSkiplistHashRing()
	ch := NewConsistentHash(ring, newStubEncryptor(map[string]int32{"a_0": 100, "b_0": 200, "key": 80}), func(context.Context, map[string]struct{}, string, string) error {
		if fail {
			return fmt.Errorf("unavailable")
		}
		return nil
	}, WithReplicas(1))
	ctx := t.Context()
	for _, id := range []string{"a", "b"} {
		if err := ch.AddNode(ctx, id, 1); err != nil {
			t.Fatal(err)
		}
	}
	if id, err := ch.GetNode(ctx, "key"); err != nil || id != "a" {
		t.Fatal(id, err)
	}
	if err := ch.RemoveNode(ctx, "a"); err == nil {
		t.Fatal("missing migration error")
	}
	if id, err := ch.GetNode(ctx, "key"); err != nil || id != "a" {
		t.Fatalf("owner after failure: %q, %v", id, err)
	}
	fail = false
	if err := ch.RemoveNode(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if keys, err := ring.DataKeys(ctx, "b"); err != nil || len(keys) != 1 {
		t.Fatalf("keys after retry: %v %v", keys, err)
	}
}

func TestFailedAddCompensatesSuccessfulMoves(t *testing.T) {
	ctx := t.Context()
	ring := local.NewSkiplistHashRing()
	rec := &recordingMigrator{}
	ch := NewConsistentHash(ring, newStubEncryptor(map[string]int32{"a_0": 100, "a_1": 300, "b_0": 50, "b_1": 250, "x": 40, "y": 210}), func(ctx context.Context, keys map[string]struct{}, from, to string) error {
		if _, ok := keys["y"]; ok {
			return fmt.Errorf("move failed")
		}
		return rec.migrate(ctx, keys, from, to)
	}, WithReplicas(2))
	if err := ch.AddNode(ctx, "a", 1); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"x", "y"} {
		if _, err := ch.GetNode(ctx, key); err != nil {
			t.Fatal(err)
		}
	}
	if err := ch.AddNode(ctx, "b", 1); err == nil {
		t.Fatal("missing callback error")
	}
	if calls := rec.callsSince(0); len(calls) != 2 || calls[0].to != "b" || calls[1].to != "a" {
		t.Fatalf("moves: %+v", calls)
	}
	if nodes, err := ring.Nodes(ctx); err != nil || len(nodes) != 1 || nodes["a"] != 2 {
		t.Fatalf("nodes: %v, %v", nodes, err)
	}
}

type failReplicaDelete struct{ HashRing }

func (r failReplicaDelete) DeleteNodeToReplica(ctx context.Context, id string) error {
	if err := r.HashRing.DeleteNodeToReplica(ctx, id); err != nil {
		return err
	}
	return fmt.Errorf("lost response")
}

func TestRemoveRollbackAfterReplicaDelete(t *testing.T) {
	ring := failReplicaDelete{local.NewSkiplistHashRing()}
	rec := &recordingMigrator{}
	ch := NewConsistentHash(ring, newStubEncryptor(map[string]int32{"a_0": 100, "b_0": 100, "key": 80}), rec.migrate, WithReplicas(1))
	ctx := t.Context()
	for _, id := range []string{"a", "b"} {
		if err := ch.AddNode(ctx, id, 1); err != nil {
			t.Fatal(err)
		}
	}
	if id, err := ch.GetNode(ctx, "key"); err != nil || id != "a" {
		t.Fatalf("owner %q: %v", id, err)
	}
	if err := ch.RemoveNode(ctx, "a"); err == nil {
		t.Fatal("expected remove failure")
	}
	nodes, _ := ring.Nodes(ctx)
	owners, _ := ring.Node(ctx, 100)
	a, _ := ring.DataKeys(ctx, "a")
	b, _ := ring.DataKeys(ctx, "b")
	calls := rec.callsSince(0)
	if _, ok := a["key"]; !ok || len(b) != 0 || nodes["a"] != 1 || len(owners) != 2 || owners[0] != "a_0" || len(calls) != 0 {
		t.Fatalf("rollback: nodes=%v owners=%v a=%v b=%v migrations=%v", nodes, owners, a, b, calls)
	}
}
