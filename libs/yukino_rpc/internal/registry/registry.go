package registry

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	client_v3 "go.etcd.io/etcd/client/v3"
)

type Instance struct {
	Addr string
}

type Registry struct {
	client *client_v3.Client
	prefix string

	mu       sync.RWMutex
	services map[string]map[string]Instance

	ctx    context.Context
	cancel context.CancelFunc
}

func NewRegistry(endpoints []string) (*Registry, error) {
	cli, err := client_v3.New(client_v3.Config{
		Endpoints:   endpoints,
		DialTimeout: 5 * time.Second,
	})
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &Registry{
		client:   cli,
		prefix:   "/github.com/hangtiancheng/yukino.go/libs/yukino_rpc/services/",
		services: make(map[string]map[string]Instance),
		ctx:      ctx,
		cancel:   cancel,
	}, nil
}

func (r *Registry) Register(service string, ins Instance, ttl int64) error {
	leaseResp, err := r.client.Grant(r.ctx, ttl)
	if err != nil {
		return err
	}

	key := fmt.Sprintf("%s%s/%s", r.prefix, service, ins.Addr)

	_, err = r.client.Put(r.ctx, key, ins.Addr, client_v3.WithLease(leaseResp.ID))
	if err != nil {
		return err
	}

	ch, err := r.client.KeepAlive(r.ctx, leaseResp.ID)
	if err != nil {
		return err
	}

	go func() {
		for {
			_, ok := <-ch
			if !ok {
				return
			}
		}
	}()

	return nil
}

func (r *Registry) Discover(service string) ([]Instance, error) {
	return r.DiscoverContext(context.Background(), service)
}

// DiscoverContext bounds the initial lookup by ctx. The registry owns the
// subsequent watch, which stays active across individual RPCs.
func (r *Registry) DiscoverContext(ctx context.Context, service string) ([]Instance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if instances := r.copyInstances(service); instances != nil {
		return instances, nil
	}

	key := r.prefix + service + "/"
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	instances, rev, err := r.snapshot(ctx, key)
	if err != nil {
		return nil, err
	}
	// Another caller may have installed a newer snapshot during the Get.
	r.mu.Lock()
	if _, exists := r.services[service]; !exists {
		r.services[service] = instances
		go r.watch(service, key, rev)
	}
	r.mu.Unlock()
	return r.copyInstances(service), nil
}

func (r *Registry) snapshot(ctx context.Context, key string) (map[string]Instance, int64, error) {
	resp, err := r.client.Get(ctx, key, client_v3.WithPrefix())
	if err != nil {
		return nil, 0, err
	}
	instances := make(map[string]Instance, len(resp.Kvs))
	for _, kv := range resp.Kvs {
		addr := string(kv.Value)
		instances[addr] = Instance{Addr: addr}
	}
	return instances, resp.Header.Revision, nil
}

func (r *Registry) watch(service, key string, rev int64) {
	for r.ctx.Err() == nil {
		events := r.client.Watch(r.ctx, key, client_v3.WithPrefix(), client_v3.WithRev(rev+1))
		for resp := range events {
			if resp.Canceled || resp.Err() != nil {
				break
			}
			r.mu.Lock()
			for _, event := range resp.Events {
				switch event.Type {
				case client_v3.EventTypePut:
					addr := string(event.Kv.Value)
					r.services[service][addr] = Instance{Addr: addr}
				case client_v3.EventTypeDelete:
					delete(r.services[service], strings.TrimPrefix(string(event.Kv.Key), key))
				}
			}
			r.mu.Unlock()
		}

		// A dropped or compacted watch may have missed removals.
		for {
			select {
			case <-r.ctx.Done():
				return
			case <-time.After(time.Second):
			}
			instances, latest, err := r.snapshot(r.ctx, key)
			if err != nil {
				continue
			}
			r.mu.Lock()
			r.services[service] = instances
			r.mu.Unlock()
			rev = latest
			break
		}
	}
}

func (r *Registry) copyInstances(service string) []Instance {
	r.mu.RLock()
	cached, ok := r.services[service]
	if !ok {
		r.mu.RUnlock()
		return nil
	}
	instances := make([]Instance, 0, len(cached))
	for _, ins := range cached {
		instances = append(instances, ins)
	}
	r.mu.RUnlock()

	// Position-based balancers need a stable order between updates.
	slices.SortFunc(instances, func(a, b Instance) int { return strings.Compare(a.Addr, b.Addr) })
	return instances
}

func (r *Registry) Close() error {
	if r.cancel != nil {
		r.cancel()
	}
	if r.client == nil {
		return nil
	}
	return r.client.Close()
}
