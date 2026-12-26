package redis

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"testing"
	"time"

	go_redis "github.com/redis/go-redis/v9"
)

func startRedisServer(t *testing.T) *Client {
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

	client := NewClient("tcp", fmt.Sprintf("127.0.0.1:%d", port), "")
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := client.Get(ctx, "__startup_probe__"); err == nil || errors.Is(err, go_redis.Nil) {
			return client
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("redis-server did not become ready")
	return nil
}

func TestRedisHashRing_Primitives(t *testing.T) {
	client := startRedisServer(t)
	ring := NewRedisHashRing("it_primitives", client)
	ctx := context.Background()

	// A missing score yields an empty node list without error.
	if nodes, err := ring.Node(ctx, 100); err != nil || len(nodes) != 0 {
		t.Fatalf("Node(missing) = (%v, %v), want empty", nodes, err)
	}

	// Add is idempotent and keeps colliding node ids in one member list.
	if err := ring.Add(ctx, 100, "a_0"); err != nil {
		t.Fatal(err)
	}
	if err := ring.Add(ctx, 100, "a_0"); err != nil {
		t.Fatal(err)
	}
	if nodes, err := ring.Node(ctx, 100); err != nil || len(nodes) != 1 || nodes[0] != "a_0" {
		t.Fatalf("Node(100) = (%v, %v), want [a_0]", nodes, err)
	}
	if err := ring.Add(ctx, 100, "b_0"); err != nil {
		t.Fatal(err)
	}
	if nodes, err := ring.Node(ctx, 100); err != nil || len(nodes) != 2 {
		t.Fatalf("Node(100) = (%v, %v), want [a_0 b_0]", nodes, err)
	}

	// Rem removes one id, then is idempotent for missing score/node.
	if err := ring.Rem(ctx, 100, "a_0"); err != nil {
		t.Fatal(err)
	}
	if nodes, err := ring.Node(ctx, 100); err != nil || len(nodes) != 1 || nodes[0] != "b_0" {
		t.Fatalf("Node(100) = (%v, %v), want [b_0]", nodes, err)
	}
	if err := ring.Rem(ctx, 100, "a_0"); err != nil {
		t.Fatalf("Rem of a missing node id = %v, want nil", err)
	}
	if err := ring.Rem(ctx, 999, "zzz"); err != nil {
		t.Fatalf("Rem of a missing score = %v, want nil", err)
	}

	// Removing the last id deletes the score entirely.
	if err := ring.Rem(ctx, 100, "b_0"); err != nil {
		t.Fatal(err)
	}
	if nodes, err := ring.Node(ctx, 100); err != nil || len(nodes) != 0 {
		t.Fatalf("Node(100) after full rem = (%v, %v), want empty", nodes, err)
	}

	// Ceiling/Floor with wrap-around.
	for score, id := range map[int32]string{100: "a_0", 300: "c_0", 500: "e_0"} {
		if err := ring.Add(ctx, score, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ query, want int32 }{{100, 100}, {200, 300}, {501, 100}, {50, 100}} {
		if got, err := ring.Ceiling(ctx, tc.query); err != nil || got != tc.want {
			t.Fatalf("Ceiling(%d) = (%d, %v), want %d", tc.query, got, err, tc.want)
		}
	}
	for _, tc := range []struct{ query, want int32 }{{100, 100}, {200, 100}, {99, 500}} {
		if got, err := ring.Floor(ctx, tc.query); err != nil || got != tc.want {
			t.Fatalf("Floor(%d) = (%d, %v), want %d", tc.query, got, err, tc.want)
		}
	}

	// Replica + data key bookkeeping.
	if err := ring.AddNodeToReplica(ctx, "a", 5); err != nil {
		t.Fatal(err)
	}
	if nodes, err := ring.Nodes(ctx); err != nil || nodes["a"] != 5 {
		t.Fatalf("Nodes() = (%v, %v), want a:5", nodes, err)
	}
	keys := map[string]struct{}{"k1": {}, "k2": {}}
	if err := ring.AddNodeToDataKeys(ctx, "a", keys); err != nil {
		t.Fatal(err)
	}
	if got, err := ring.DataKeys(ctx, "a"); err != nil || len(got) != 2 {
		t.Fatalf("DataKeys(a) = (%v, %v), want 2 keys", got, err)
	}
	if err := ring.DeleteNodeToDataKeys(ctx, "a", map[string]struct{}{"k1": {}}); err != nil {
		t.Fatal(err)
	}
	if got, err := ring.DataKeys(ctx, "a"); err != nil || len(got) != 1 {
		t.Fatalf("DataKeys(a) = (%v, %v), want 1 key", got, err)
	}
	if err := ring.DeleteNodeToDataKeys(ctx, "a", map[string]struct{}{"k2": {}}); err != nil {
		t.Fatal(err)
	}
	if err := ring.DeleteNodeToReplica(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if nodes, err := ring.Nodes(ctx); err != nil || len(nodes) != 0 {
		t.Fatalf("Nodes() = (%v, %v), want empty", nodes, err)
	}

	// Distributed lock: held against other owners, released by the owner.
	if err := ring.Lock(ctx, 5); err != nil {
		t.Fatal(err)
	}
	otherOwner := make(chan error, 1)
	go func() {
		otherOwner <- ring.Lock(context.Background(), 5)
	}()
	select {
	case err := <-otherOwner:
		if err == nil {
			t.Fatal("Lock by another goroutine must fail while held")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Lock by another goroutine blocked")
	}
	if err := ring.Unlock(ctx); err != nil {
		t.Fatal(err)
	}
}
