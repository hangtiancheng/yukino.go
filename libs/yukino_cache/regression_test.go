package yukino_cache

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/hangtiancheng/yukino.go/libs/yukino_cache/pb"
)

func TestLRUStoreMaxBytesEviction(t *testing.T) {
	s := NewStore(StoreOptions{
		MaxBytes:        64,
		BucketCount:     1,
		CapPerBucket:    64,
		Level2Cap:       64,
		CleanupInterval: time.Hour,
	})
	defer s.Close()

	for i := range 5 {
		key := fmt.Sprintf("k%03d", i)
		if err := s.Set(key, testValue(strings.Repeat("v", 12))); err != nil {
			t.Fatalf("Set returned error: %v", err)
		}
	}

	total := s.caches[0][0].bytes + s.caches[0][1].bytes
	if total > 64 {
		t.Fatalf("bucket bytes = %d, want <= 64", total)
	}
	if _, ok := s.Get("k000"); ok {
		t.Fatal("oldest entry should have been evicted by the byte budget")
	}
	if _, ok := s.Get("k004"); !ok {
		t.Fatal("newest entry should survive")
	}
}

func TestLRUStoreSetInvalidatesL2Copy(t *testing.T) {
	s := NewStore(StoreOptions{BucketCount: 1, CapPerBucket: 2, Level2Cap: 4, CleanupInterval: time.Hour})
	defer s.Close()

	if err := s.Set("k", testValue("v1")); err != nil {
		t.Fatalf("Set returned error: %v", err)
	}
	if _, ok := s.Get("k"); !ok {
		t.Fatal("Get(k) should hit")
	}
	if err := s.Set("k", testValue("v2")); err != nil {
		t.Fatalf("Set returned error: %v", err)
	}

	if err := s.Set("x1", testValue("v")); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("x2", testValue("v")); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("x3", testValue("v")); err != nil {
		t.Fatal(err)
	}

	if got, ok := s.Get("k"); ok && got == testValue("v1") {
		t.Fatal("stale L2 value v1 resurfaced after Set(k, v2)")
	}
}

func TestLRUStoreExpiredReadFiresOnEvicted(t *testing.T) {
	var mu sync.Mutex
	var evicted []string
	s := NewStore(StoreOptions{
		BucketCount:     1,
		CapPerBucket:    4,
		Level2Cap:       4,
		CleanupInterval: time.Hour,
		OnEvicted: func(key string, value Value) {
			mu.Lock()
			evicted = append(evicted, key)
			mu.Unlock()
		},
	})
	defer s.Close()

	if err := s.SetWithExpiration("gone", testValue("v"), 150*time.Millisecond); err != nil {
		t.Fatalf("SetWithExpiration returned error: %v", err)
	}
	time.Sleep(400 * time.Millisecond)
	if _, ok := s.Get("gone"); ok {
		t.Fatal("expired key returned a hit")
	}

	mu.Lock()
	defer mu.Unlock()
	count := 0
	for _, k := range evicted {
		if k == "gone" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("OnEvicted fired %d times for expired key, want 1", count)
	}
}

func TestSingleFlightPanicIsRecovered(t *testing.T) {
	var g SingleFlightGroup

	_, err := g.Do("boom", func() (any, error) {
		panic("kaboom")
	})
	if err == nil || !strings.Contains(err.Error(), "kaboom") {
		t.Fatalf("expected panic error, got %v", err)
	}

	v, err := g.Do("boom", func() (any, error) { return "ok", nil })
	if err != nil || v != "ok" {
		t.Fatalf("Do after panic = %v, %v", v, err)
	}
}

func TestGroupGetterPanicReturnsError(t *testing.T) {
	DestroyAllGroups()
	group := NewGroup("group-panic", 1024, GetterFunc(func(ctx context.Context, key string) ([]byte, error) {
		panic("getter exploded")
	}))
	defer group.Close()

	if _, err := group.Get(context.Background(), "key"); err == nil {
		t.Fatal("expected error from panicking getter")
	}
}

func TestNewGroupPanicsOnDuplicate(t *testing.T) {
	DestroyAllGroups()
	getter := GetterFunc(func(ctx context.Context, key string) ([]byte, error) { return []byte("v"), nil })
	g := NewGroup("group-dup", 1024, getter)
	defer g.Close()

	defer func() {
		if recover() == nil {
			t.Fatal("expected panic on duplicate registration")
		}
	}()
	NewGroup("group-dup", 1024, getter)
}

func TestPeerOriginatedGetDoesNotForward(t *testing.T) {
	DestroyAllGroups()
	group := NewGroup("group-peer-get", 1024, GetterFunc(func(ctx context.Context, key string) ([]byte, error) {
		return []byte("local"), nil
	}))
	defer group.Close()
	group.RegisterPeers(&fakePeerPicker{peer: &fakePeer{getFunc: func(group, key string) ([]byte, error) {
		return nil, errors.New("must not forward a peer request")
	}}, ok: true})

	view, err := group.Get(withPeerRequest(context.Background()), "key")
	if err != nil || view.String() != "local" {
		t.Fatalf("peer-originated Get = %q, %v", view.String(), err)
	}
	if group.Stats()["peer_misses"].(int64) != 0 {
		t.Fatalf("peer request was forwarded: %+v", group.Stats())
	}
}

func TestGroupSelfPickLoadsLocally(t *testing.T) {
	DestroyAllGroups()
	loads := 0
	group := NewGroup("group-self-pick", 1024, GetterFunc(func(ctx context.Context, key string) ([]byte, error) {
		loads++
		return []byte("local"), nil
	}))
	defer group.Close()
	group.RegisterPeers(&fakePeerPicker{peer: nil, ok: true, isSelf: true})

	view, err := group.Get(context.Background(), "key")
	if err != nil || view.String() != "local" || loads != 1 {
		t.Fatalf("self-owned Get = %q, %v, loads=%d", view.String(), err, loads)
	}
}

func TestLoadDoubleChecksCache(t *testing.T) {
	DestroyAllGroups()
	loads := 0
	group := NewGroup("group-double-check", 1024, GetterFunc(func(ctx context.Context, key string) ([]byte, error) {
		loads++
		return []byte("v"), nil
	}))
	defer group.Close()

	if _, err := group.Get(context.Background(), "key"); err != nil {
		t.Fatal(err)
	}
	view, err := group.load(context.Background(), "key")
	if err != nil || view.String() != "v" {
		t.Fatalf("load = %q, %v", view.String(), err)
	}
	if loads != 1 {
		t.Fatalf("getter ran %d times, want 1", loads)
	}
}

func TestAddrFromEventKey(t *testing.T) {
	p := &ClientPicker{svcName: "svc"}
	if got := p.addrFromEventKey([]byte("/services/svc/10.0.0.1:9001")); got != "10.0.0.1:9001" {
		t.Fatalf("addrFromEventKey = %q", got)
	}
}

func TestCacheConcurrentUseWithClose(t *testing.T) {
	for range 20 {
		c := NewCache(CacheOptions{MaxBytes: 1 << 20, CleanupTime: time.Hour})
		var wg sync.WaitGroup
		for w := range 4 {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for j := range 50 {
					key := fmt.Sprintf("w%d-%d", w, j)
					c.Add(key, ByteView{b: []byte("v")})
					c.Get(context.Background(), key)
					c.Delete(key)
				}
			}(w)
		}
		c.Close()
		wg.Wait()
	}
}

func TestStatsAlignmentCounters(t *testing.T) {
	DestroyAllGroups()
	ctx := context.Background()
	group := NewGroup("group-stats-align", 1024, GetterFunc(func(ctx context.Context, key string) ([]byte, error) {
		return []byte("value"), nil
	}))
	defer group.Close()

	if _, err := group.Get(ctx, "key"); err != nil {
		t.Fatal(err)
	}
	if _, err := group.Get(ctx, "key"); err != nil {
		t.Fatal(err)
	}

	stats := group.Stats()
	if stats["gets"].(int64) != 2 {
		t.Fatalf("gets = %v, want 2", stats["gets"])
	}
	if stats["loads"].(int64) != 1 || stats["loads_deduped"].(int64) != 1 {
		t.Fatalf("loads = %v, loads_deduped = %v, want 1/1", stats["loads"], stats["loads_deduped"])
	}
	if stats["server_requests"].(int64) != 0 {
		t.Fatalf("server_requests = %v, want 0", stats["server_requests"])
	}
	if stats["cache_bytes"].(int64) <= 0 {
		t.Fatalf("cache_bytes = %v, want > 0", stats["cache_bytes"])
	}
	if _, ok := stats["cache_evictions"]; !ok {
		t.Fatal("cache_evictions missing from stats")
	}

	srv := &Server{}
	if _, err := srv.Get(ctx, &pb.Request{Group: "group-stats-align", Key: "key"}); err != nil {
		t.Fatalf("server Get returned error: %v", err)
	}
	if got := group.Stats()["server_requests"].(int64); got != 1 {
		t.Fatalf("server_requests = %d, want 1", got)
	}
}

func TestWalkStopsAcrossLevelsAndBuckets(t *testing.T) {
	s := NewStore(StoreOptions{BucketCount: 2})
	defer s.Close()
	for _, k := range []string{"a", "b", "c", "d"} {
		if err := s.Set(k, testValue("v")); err != nil {
			t.Fatal(err)
		}
	}
	s.Get("b")
	count := 0
	s.Walk(func(Entry) bool { count++; return false })
	if count != 1 {
		t.Fatalf("visited %d entries after stopping", count)
	}
}

func TestCacheClearBeforeFirstWrite(t *testing.T) {
	c := NewCache(DefaultCacheOptions())
	defer c.Close()
	c.Get(t.Context(), "missing")
	c.Clear()
	if got := c.Stats()["misses"]; got != int64(0) {
		t.Fatalf("misses=%v", got)
	}
}

func TestGroupWaiterCancellation(t *testing.T) {
	ready, release := make(chan struct{}), make(chan struct{})
	g := NewGroup(t.Name(), 1024, GetterFunc(func(context.Context, string) ([]byte, error) {
		close(ready)
		<-release
		return []byte("ok"), nil
	}))
	defer g.Close()
	leader := make(chan error, 1)
	go func() { _, err := g.Get(t.Context(), "key"); leader <- err }()
	<-ready
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	waiter := make(chan error, 1)
	go func() { _, err := g.Get(ctx, "key"); waiter <- err }()
	select {
	case err := <-waiter:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("waiter error = %v", err)
		}
	case <-time.After(time.Second):
		t.Error("waiter blocked after deadline")
	}
	close(release)
	if err := <-leader; err != nil {
		t.Fatal(err)
	}
}

func TestWalkCanDeleteCurrentEntry(t *testing.T) {
	s := NewStore(StoreOptions{BucketCount: 1})
	defer s.Close()
	if err := s.Set("key", nil); err != nil {
		t.Fatal(err)
	}
	s.Walk(func(e Entry) bool {
		if e.Size != 0 || !s.Delete(e.Key) {
			t.Fatalf("unexpected entry %+v", e)
		}
		return true
	})
	if s.Len() != 0 {
		t.Fatal("entry was not deleted")
	}
}
