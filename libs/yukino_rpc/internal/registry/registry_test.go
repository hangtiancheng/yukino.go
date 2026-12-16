package registry

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
)

func TestCopyInstances(t *testing.T) {
	r := &Registry{
		services: map[string]map[string]Instance{
			"srv": {
				"a": {Addr: "a"},
				"b": {Addr: "b"},
			},
		},
	}
	got := r.copyInstances("srv")
	if len(got) != 2 {
		t.Fatalf("instances len = %d, want 2", len(got))
	}
	got[0].Addr = "changed"
	again := r.copyInstances("srv")
	if again[0].Addr == "changed" || again[1].Addr == "changed" {
		t.Fatal("copyInstances should not expose internal storage")
	}
}

func TestDiscoverReturnsCachedCopy(t *testing.T) {
	r := &Registry{
		services: map[string]map[string]Instance{
			"srv": {"a": {Addr: "a"}},
		},
	}
	got, err := r.Discover("srv")
	if err != nil {
		t.Fatalf("Discover returned error: %v", err)
	}
	got[0].Addr = "changed"
	again, err := r.Discover("srv")
	if err != nil {
		t.Fatalf("Discover returned error: %v", err)
	}
	if again[0].Addr != "a" {
		t.Fatalf("cached instance mutated: %v", again)
	}
}

func TestCloseWithNilClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Registry{ctx: ctx, cancel: cancel}
	if err := r.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("Close should cancel context")
	}
	if err := (&Registry{}).Close(); err != nil {
		t.Fatalf("Close nil registry returned error: %v", err)
	}
}

type discoveryStub struct {
	clientv3.KV
	clientv3.Watcher
	gets      int
	revisions []int64
}

func (s *discoveryStub) Get(context.Context, string, ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	s.gets++
	addr := "old"
	if s.gets > 1 {
		addr = "new"
	}
	return &clientv3.GetResponse{
		Header: &etcdserverpb.ResponseHeader{Revision: int64(10 * s.gets)},
		Kvs:    []*mvccpb.KeyValue{{Value: []byte(addr)}},
	}, nil
}

func (s *discoveryStub) Watch(_ context.Context, key string, opts ...clientv3.OpOption) clientv3.WatchChan {
	s.revisions = append(s.revisions, clientv3.OpGet(key, opts...).Rev())
	ch := make(chan clientv3.WatchResponse)
	close(ch)
	return ch
}

func TestDiscoverResumesFromFreshSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stub := new(discoveryStub)
		client := clientv3.NewCtxClient(ctx)
		client.KV, client.Watcher = stub, stub
		r := &Registry{client: client, ctx: ctx, services: make(map[string]map[string]Instance)}
		if got, err := r.Discover("srv"); err != nil || len(got) != 1 || got[0].Addr != "old" {
			t.Fatalf("initial = %v, %v", got, err)
		}
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()
		if got, err := r.Discover("srv"); err != nil || len(got) != 1 || got[0].Addr != "new" {
			t.Fatalf("resync = %v, %v", got, err)
		}
		if revs := stub.revisions; len(revs) != 2 || revs[0] != 11 || revs[1] != 21 {
			t.Fatalf("watch revisions = %v", revs)
		}
	})
}

type blockedLookup struct{ clientv3.KV }

func (blockedLookup) Get(ctx context.Context, _ string, _ ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestDiscoveryHonorsCallDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		client := clientv3.NewCtxClient(ctx)
		client.KV = blockedLookup{}
		r := &Registry{client: client, ctx: ctx}
		call, stop := context.WithTimeout(ctx, time.Millisecond)
		defer stop()
		if _, err := r.DiscoverContext(call, "srv"); err != context.DeadlineExceeded || ctx.Err() != nil {
			t.Fatalf("lookup error = %v, registry context = %v", err, ctx.Err())
		}
	})
}
