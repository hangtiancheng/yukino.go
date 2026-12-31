package consistent_hash

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"sync"
	"testing"
	"time"

	chredis "github.com/hangtiancheng/yukino.go/components/consistent_hash/redis"
	go_redis "github.com/redis/go-redis/v9"
)

func startRedisRing(t *testing.T, key string) *chredis.RedisHashRing {
	t.Helper()

	redisServer, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server not installed; skipping integration test")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cmd := exec.Command(redisServer,
		"--port", strconv.Itoa(port),
		"--bind", "127.0.0.1",
		"--dir", t.TempDir(),
		"--save", "",
		"--appendonly", "no",
	)
	if err := cmd.Start(); err != nil {
		t.Skipf("failed to start redis-server: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	client := chredis.NewClient("tcp", fmt.Sprintf("127.0.0.1:%d", port), "")
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := client.Get(ctx, "__startup_probe__"); err == nil || errors.Is(err, go_redis.Nil) {
			return chredis.NewRedisHashRing(key, client)
		}
		time.Sleep(50 * time.Millisecond)
	}

	t.Fatal("redis-server did not become ready")
	return nil
}

// flakyRing injects one-shot failures into HashRing operations.
type flakyRing struct {
	HashRing

	mu          sync.Mutex
	failRingAdd int // fail the next N ring Add calls
	failRem     int // fail the next N Rem calls
}

func (f *flakyRing) Add(ctx context.Context, score int32, nodeID string) error {
	f.mu.Lock()
	if f.failRingAdd > 0 {
		f.failRingAdd--
		f.mu.Unlock()
		return errors.New("injected ring Add failure")
	}
	f.mu.Unlock()
	return f.HashRing.Add(ctx, score, nodeID)
}

func (f *flakyRing) Rem(ctx context.Context, score int32, nodeID string) error {
	f.mu.Lock()
	if f.failRem > 0 {
		f.failRem--
		f.mu.Unlock()
		return errors.New("injected Rem failure")
	}
	f.mu.Unlock()
	return f.HashRing.Rem(ctx, score, nodeID)
}

func TestConsistentHash_RedisLifecycle(t *testing.T) {
	ring := startRedisRing(t, "lifecycle")
	rec := &recordingMigrator{}
	ch := NewConsistentHash(ring, NewFnvHasher(), rec.migrate, WithReplicas(2), WithLockExpireSeconds(10))
	ctx := context.Background()

	if err := ch.AddNode(ctx, "node_a", 1); err != nil {
		t.Fatal(err)
	}
	if err := ch.AddNode(ctx, "node_b", 1); err != nil {
		t.Fatal(err)
	}

	assigned := make(map[string]string, 64)
	for i := 0; i < 64; i++ {
		key := fmt.Sprintf("data_key_%d", i)
		node, err := ch.GetNode(ctx, key)
		if err != nil {
			t.Fatalf("GetNode(%s): %v", key, err)
		}
		assigned[key] = node
	}

	var nodeBKeys int
	for _, node := range assigned {
		if node == "node_b" {
			nodeBKeys++
		}
	}
	if nodeBKeys == 0 {
		t.Fatal("no keys were routed to node_b; test scenario is degenerate")
	}

	before := rec.total()
	if err := ch.RemoveNode(ctx, "node_b"); err != nil {
		t.Fatal(err)
	}
	if rec.total() == before {
		t.Fatal("RemoveNode(node_b) did not migrate any data")
	}

	// Every key previously owned by node_b must now route to node_a, and the
	// migration callbacks must have covered exactly those keys.
	migrated := make(map[string]struct{})
	for _, call := range rec.callsSince(before) {
		if call.from != "node_b" || call.to != "node_a" {
			t.Fatalf("unexpected migration %s -> %s", call.from, call.to)
		}
		for key := range call.dataKeys {
			if _, dup := migrated[key]; dup {
				t.Fatalf("key %q migrated twice", key)
			}
			migrated[key] = struct{}{}
		}
	}
	for key, node := range assigned {
		if node != "node_b" {
			continue
		}
		if _, ok := migrated[key]; !ok {
			t.Fatalf("key %q owned by node_b was not migrated", key)
		}
		if got, err := ch.GetNode(ctx, key); err != nil || got != "node_a" {
			t.Fatalf("after RemoveNode, GetNode(%s) = (%q, %v), want node_a", key, got, err)
		}
	}

	nodes, err := ring.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := nodes["node_b"]; ok {
		t.Fatalf("node_b still registered after RemoveNode: %v", nodes)
	}
}

// A RemoveNode that fails halfway must stay retryable: the node remains
// registered, already-moved data keys keep their migration callbacks, and the
// retry completes the removal without migrating any key twice.
func TestConsistentHash_RemoveNodeRetryAfterFailure(t *testing.T) {
	ring := &flakyRing{HashRing: startRedisRing(t, "retry_remove")}
	rec := &recordingMigrator{}
	ch := NewConsistentHash(ring, NewFnvHasher(), rec.migrate, WithReplicas(1), WithLockExpireSeconds(10))
	ctx := context.Background()

	if err := ch.AddNode(ctx, "node_a", 1); err != nil {
		t.Fatal(err)
	}
	if err := ch.AddNode(ctx, "node_b", 1); err != nil {
		t.Fatal(err)
	}

	ownedByB := make(map[string]struct{})
	for i := 0; i < 64; i++ {
		key := fmt.Sprintf("data_key_%d", i)
		node, err := ch.GetNode(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if node == "node_b" {
			ownedByB[key] = struct{}{}
		}
	}
	if len(ownedByB) == 0 {
		t.Fatal("no keys were routed to node_b; test scenario is degenerate")
	}

	ring.mu.Lock()
	ring.failRem = 1
	ring.mu.Unlock()

	if err := ch.RemoveNode(ctx, "node_b"); err == nil {
		t.Fatal("RemoveNode must surface the injected Rem failure")
	}

	// The node must still be registered so the operation can be retried.
	nodes, err := ring.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := nodes["node_b"]; !ok {
		t.Fatalf("node_b was deregistered despite the failure: %v", nodes)
	}

	// The keys whose bookkeeping already moved must have been migrated.
	firstAttemptMigrated := make(map[string]struct{})
	for _, call := range rec.callsSince(0) {
		for key := range call.dataKeys {
			firstAttemptMigrated[key] = struct{}{}
		}
	}
	for key := range firstAttemptMigrated {
		if _, ok := ownedByB[key]; !ok {
			t.Fatalf("migrated key %q was never owned by node_b", key)
		}
	}

	before := rec.total()
	if err := ch.RemoveNode(ctx, "node_b"); err != nil {
		t.Fatalf("retry of RemoveNode failed: %v", err)
	}

	// Across both attempts every node_b key is migrated exactly once.
	all := make(map[string]struct{})
	for _, call := range rec.callsSince(0) {
		if call.from != "node_b" || call.to != "node_a" {
			t.Fatalf("unexpected migration %s -> %s", call.from, call.to)
		}
		for key := range call.dataKeys {
			if _, dup := all[key]; dup {
				t.Fatalf("key %q migrated twice across retries", key)
			}
			all[key] = struct{}{}
		}
	}
	if len(all) != len(ownedByB) {
		t.Fatalf("migrated %d keys, want %d", len(all), len(ownedByB))
	}
	_ = before

	for key := range ownedByB {
		if got, err := ch.GetNode(ctx, key); err != nil || got != "node_a" {
			t.Fatalf("after retry, GetNode(%s) = (%q, %v), want node_a", key, got, err)
		}
	}
	nodes, err = ring.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := nodes["node_b"]; ok {
		t.Fatalf("node_b still registered after retry: %v", nodes)
	}
}

// A AddNode that fails halfway must roll the ring back so the node can be
// added again cleanly.
func TestConsistentHash_AddNodeRollbackAfterFailure(t *testing.T) {
	ring := &flakyRing{HashRing: startRedisRing(t, "rollback_add")}
	rec := &recordingMigrator{}
	ch := NewConsistentHash(ring, NewFnvHasher(), rec.migrate, WithReplicas(2), WithLockExpireSeconds(10))
	ctx := context.Background()

	if err := ch.AddNode(ctx, "node_a", 1); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 32; i++ {
		if _, err := ch.GetNode(ctx, fmt.Sprintf("data_key_%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	// Fail a ring insertion once; AddNode must undo everything it did for
	// node_b before the migration callbacks run.
	ring.mu.Lock()
	ring.failRingAdd = 1
	ring.mu.Unlock()

	if err := ch.AddNode(ctx, "node_b", 1); err == nil {
		t.Fatal("AddNode must surface the injected failure")
	}

	nodes, err := ring.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := nodes["node_b"]; ok {
		t.Fatalf("node_b still registered after rolled-back AddNode: %v", nodes)
	}
	if rec.total() != 0 {
		t.Fatal("no migration should run for a rolled-back AddNode")
	}

	// node_a must still serve every key, and AddNode(node_b) must succeed now.
	for i := 0; i < 32; i++ {
		key := fmt.Sprintf("data_key_%d", i)
		if got, err := ch.GetNode(ctx, key); err != nil || got != "node_a" {
			t.Fatalf("GetNode(%s) = (%q, %v), want node_a after rollback", key, got, err)
		}
	}
	if err := ch.AddNode(ctx, "node_b", 1); err != nil {
		t.Fatalf("AddNode after rollback failed: %v", err)
	}
	if rec.total() == 0 {
		t.Fatal("retried AddNode(node_b) did not migrate any data")
	}
}
