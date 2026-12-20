package yukino_cache

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	clientv3 "go.etcd.io/etcd/client/v3"
)

type pickerDiscoveryStub struct {
	clientv3.KV
	clientv3.Watcher
	gets      int
	revisions []int64
}

func (s *pickerDiscoveryStub) Get(context.Context, string, ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	s.gets++
	if s.gets == 2 {
		return nil, errors.New("snapshot unavailable")
	}
	return &clientv3.GetResponse{Header: &etcdserverpb.ResponseHeader{Revision: int64(10 * s.gets)}}, nil
}

func (s *pickerDiscoveryStub) Watch(_ context.Context, key string, opts ...clientv3.OpOption) clientv3.WatchChan {
	s.revisions = append(s.revisions, clientv3.OpGet(key, opts...).Rev())
	ch := make(chan clientv3.WatchResponse)
	close(ch)
	return ch
}

func TestPickerRetriesSnapshotBeforeResumingWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stub := new(pickerDiscoveryStub)
		client := clientv3.NewCtxClient(ctx)
		client.KV, client.Watcher = stub, stub
		picker := &ClientPicker{etcdCli: client, ctx: ctx}
		if err := picker.startServiceDiscovery(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2500 * time.Millisecond)
		synctest.Wait()
		if !slices.Equal(stub.revisions, []int64{11, 31}) {
			t.Fatalf("watch revisions = %v", stub.revisions)
		}
	})
}
