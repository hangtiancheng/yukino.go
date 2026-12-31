package yukino_cache

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"sync"
	"sync/atomic"
	"time"
)

var (
	groupsMu sync.RWMutex
	groups   = make(map[string]*Group)
)

var ErrKeyRequired = errors.New("key is required")
var ErrValueRequired = errors.New("value is required")
var ErrGroupClosed = errors.New("cache group is closed")

type peerRequestContextKey struct{}

type Getter interface {
	Get(ctx context.Context, key string) ([]byte, error)
}

type GetterFunc func(ctx context.Context, key string) ([]byte, error)

func (f GetterFunc) Get(ctx context.Context, key string) ([]byte, error) {
	return f(ctx, key)
}

type Group struct {
	name       string
	getter     Getter
	mainCache  *Cache
	peersMu    sync.RWMutex
	peers      PeerPicker
	loader     *SingleFlightGroup
	fillMu     sync.RWMutex // coordinates cache fills with explicit mutations
	expiration time.Duration
	closed     atomic.Int32
	stats      groupStats
}

type groupStats struct {
	gets           atomic.Int64
	loads          atomic.Int64
	loadsDeduped   atomic.Int64
	localHits      atomic.Int64
	localMisses    atomic.Int64
	peerHits       atomic.Int64
	peerMisses     atomic.Int64
	loaderHits     atomic.Int64
	loaderErrors   atomic.Int64
	serverRequests atomic.Int64
	loadDuration   atomic.Int64
}

type GroupOption func(*Group)

func WithExpiration(d time.Duration) GroupOption {
	return func(g *Group) {
		g.expiration = d
	}
}

func WithPeers(peers PeerPicker) GroupOption {
	return func(g *Group) {
		g.peers = peers
	}
}

func WithCacheOptions(opts CacheOptions) GroupOption {
	return func(g *Group) {
		g.mainCache = NewCache(opts)
	}
}

func NewGroup(name string, cacheBytes int64, getter Getter, opts ...GroupOption) *Group {
	if getter == nil {
		panic("nil Getter")
	}

	cacheOpts := DefaultCacheOptions()
	cacheOpts.MaxBytes = cacheBytes

	g := &Group{
		name:      name,
		getter:    getter,
		mainCache: NewCache(cacheOpts),
		loader:    &SingleFlightGroup{},
	}

	for _, opt := range opts {
		opt(g)
	}

	groupsMu.Lock()
	defer groupsMu.Unlock()

	if _, exists := groups[name]; exists {
		panic("duplicate registration of group " + name)
	}

	groups[name] = g
	log.Printf("Created cache group [%s] with cacheBytes=%d, expiration=%v", name, cacheBytes, g.expiration)

	if addr := g.mainCache.opts.DashboardAddr; addr != "" {
		StartDashboard(addr)
	}

	return g
}

func GetGroup(name string) *Group {
	groupsMu.RLock()
	defer groupsMu.RUnlock()
	return groups[name]
}

func (g *Group) Get(ctx context.Context, key string) (ByteView, error) {
	if g.closed.Load() == 1 {
		return ByteView{}, ErrGroupClosed
	}
	if key == "" {
		return ByteView{}, ErrKeyRequired
	}

	g.stats.gets.Add(1)

	view, ok := g.mainCache.Get(ctx, key)
	if ok {
		g.stats.localHits.Add(1)
		return view, nil
	}

	g.stats.localMisses.Add(1)
	return g.load(ctx, key)
}

func (g *Group) Set(ctx context.Context, key string, value []byte) error {
	if g.closed.Load() == 1 {
		return ErrGroupClosed
	}
	if key == "" {
		return ErrKeyRequired
	}
	if len(value) == 0 {
		return ErrValueRequired
	}

	view := ByteView{b: cloneBytes(value)}
	g.mutate(key, func(e *evictions) { g.store(key, view, e) })

	if !isPeerRequest(ctx) {
		if peers := g.getPeers(); peers != nil {
			go g.syncToPeers(peers, "set", key, view)
		}
	}

	return nil
}

func (g *Group) Delete(ctx context.Context, key string) error {
	if g.closed.Load() == 1 {
		return ErrGroupClosed
	}
	if key == "" {
		return ErrKeyRequired
	}

	g.mutate(key, func(e *evictions) { g.mainCache.remove(key, e) })

	if !isPeerRequest(ctx) {
		if peers := g.getPeers(); peers != nil {
			go g.syncToPeers(peers, "delete", key, ByteView{})
		}
	}

	return nil
}

// mutate retires older loads before allowing their results to be cached.
func (g *Group) mutate(key string, fn func(*evictions)) {
	e := evictions{notify: g.mainCache.opts.OnEvicted}
	defer e.flush()
	g.fillMu.Lock()
	defer g.fillMu.Unlock()
	fn(&e)
	g.loader.m.Delete(key)
}

const peerSyncTimeout = 3 * time.Second

func (g *Group) syncToPeers(peers PeerPicker, op string, key string, value ByteView) {
	peer, ok, isSelf := peers.PickPeer(key)
	if !ok || isSelf || peer == nil {
		return
	}

	syncCtx, cancel := context.WithTimeout(withPeerRequest(context.Background()), peerSyncTimeout)
	defer cancel()

	var err error
	switch op {
	case "set":
		err = peer.Set(syncCtx, g.name, key, value.ByteSlice())
	case "delete":
		_, err = peer.Delete(g.name, key)
	default:
		err = fmt.Errorf("unsupported peer sync operation %q", op)
	}

	if err != nil {
		log.Printf("[YukinoCache] failed to sync %s to peer: %v", op, err)
	}
}

func (g *Group) Clear() {
	if g.closed.Load() == 1 {
		return
	}
	e := evictions{notify: g.mainCache.opts.OnEvicted}
	defer e.flush()
	g.fillMu.Lock()
	defer g.fillMu.Unlock()
	g.mainCache.clear(&e)
	g.loader.m.Clear()
	log.Printf("[YukinoCache] cleared cache for group [%s]", g.name)
}

func (g *Group) Close() error {
	if !g.closed.CompareAndSwap(0, 1) {
		return nil
	}

	if g.mainCache != nil {
		g.mainCache.Close()
	}

	groupsMu.Lock()
	if groups[g.name] == g {
		delete(groups, g.name)
	}
	groupsMu.Unlock()

	log.Printf("[YukinoCache] closed cache group [%s]", g.name)
	return nil
}

func (g *Group) store(key string, view ByteView, e *evictions) {
	g.mainCache.add(key, view, expirationAfter(g.expiration), e)
}

func (g *Group) load(ctx context.Context, key string) (ByteView, error) {
	startTime := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	e := evictions{notify: g.mainCache.opts.OnEvicted}
	defer e.flush()
	viewInterface, err := g.loader.do(ctx, key, func(active *call) (any, error) {
		if view, ok := g.mainCache.get(key, &e); ok {
			return view, nil
		}

		g.stats.loadsDeduped.Add(1)

		view, err := g.loadData(ctx, key)
		if err != nil {
			return ByteView{}, err
		}

		// A mutation may have retired this load while the getter was running.
		g.fillMu.RLock()
		defer g.fillMu.RUnlock()
		if current, _ := g.loader.m.Load(key); current == active {
			g.store(key, view, &e)
		}
		return view, nil
	})

	loadDuration := time.Since(startTime).Nanoseconds()
	g.stats.loadDuration.Add(loadDuration)
	g.stats.loads.Add(1)

	if err != nil {
		g.stats.loaderErrors.Add(1)
		return ByteView{}, err
	}

	view, ok := viewInterface.(ByteView)
	if !ok {
		g.stats.loaderErrors.Add(1)
		return ByteView{}, fmt.Errorf("unexpected load result type %T", viewInterface)
	}
	return view, nil
}

func (g *Group) loadData(ctx context.Context, key string) (ByteView, error) {
	if peers := g.getPeers(); peers != nil && !isPeerRequest(ctx) {
		peer, ok, isSelf := peers.PickPeer(key)
		if ok && !isSelf && peer != nil {
			value, err := g.getFromPeer(ctx, peer, key)
			if err == nil {
				g.stats.peerHits.Add(1)
				return value, nil
			}

			if ctx.Err() != nil {
				return ByteView{}, ctx.Err()
			}
			g.stats.peerMisses.Add(1)
			log.Printf("[YukinoCache] failed to get from peer: %v", err)
		}
	}

	bytes, err := g.getter.Get(ctx, key)
	if err != nil {
		return ByteView{}, fmt.Errorf("failed to get data: %w", err)
	}

	g.stats.loaderHits.Add(1)
	return ByteView{b: cloneBytes(bytes)}, nil
}

func (g *Group) getFromPeer(ctx context.Context, peer Peer, key string) (ByteView, error) {
	var bytes []byte
	var err error
	if contextual, ok := peer.(interface {
		GetContext(context.Context, string, string) ([]byte, error)
	}); ok {
		bytes, err = contextual.GetContext(ctx, g.name, key)
	} else {
		bytes, err = peer.Get(g.name, key)
	}
	if err != nil {
		return ByteView{}, fmt.Errorf("failed to get from peer: %w", err)
	}
	return ByteView{b: cloneBytes(bytes)}, nil
}

func (g *Group) RegisterPeers(peers PeerPicker) {
	g.peersMu.Lock()
	defer g.peersMu.Unlock()
	if g.peers != nil {
		panic("RegisterPeers called more than once")
	}
	g.peers = peers
	log.Printf("[YukinoCache] registered peers for group [%s]", g.name)
}

func (g *Group) getPeers() PeerPicker {
	g.peersMu.RLock()
	defer g.peersMu.RUnlock()
	return g.peers
}

func (g *Group) Stats() map[string]any {
	stats := map[string]any{
		"name":            g.name,
		"closed":          g.closed.Load() == 1,
		"expiration":      g.expiration,
		"gets":            g.stats.gets.Load(),
		"loads":           g.stats.loads.Load(),
		"loads_deduped":   g.stats.loadsDeduped.Load(),
		"local_hits":      g.stats.localHits.Load(),
		"local_misses":    g.stats.localMisses.Load(),
		"peer_hits":       g.stats.peerHits.Load(),
		"peer_misses":     g.stats.peerMisses.Load(),
		"loader_hits":     g.stats.loaderHits.Load(),
		"loader_errors":   g.stats.loaderErrors.Load(),
		"server_requests": g.stats.serverRequests.Load(),
	}

	totalGets := stats["local_hits"].(int64) + stats["local_misses"].(int64)
	if totalGets > 0 {
		stats["hit_rate"] = float64(stats["local_hits"].(int64)) / float64(totalGets)
	}

	totalLoads := stats["loads"].(int64)
	if totalLoads > 0 {
		stats["avg_load_time_ms"] = float64(g.stats.loadDuration.Load()) / float64(totalLoads) / float64(time.Millisecond)
	}

	if g.mainCache != nil {
		cacheStats := g.mainCache.Stats()
		for k, v := range cacheStats {
			stats["cache_"+k] = v
		}
	}

	return stats
}

func (g *Group) DashboardEnabled() bool {
	return g.mainCache != nil && g.mainCache.DashboardEnabled()
}

func (g *Group) Entries() []Entry {
	if g.closed.Load() == 1 || g.mainCache == nil {
		return nil
	}
	return g.mainCache.Entries()
}

func GetAllGroups() map[string]*Group {
	groupsMu.RLock()
	defer groupsMu.RUnlock()

	result := make(map[string]*Group, len(groups))
	maps.Copy(result, groups)
	return result
}

func ListGroups() []string {
	groupsMu.RLock()
	defer groupsMu.RUnlock()

	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	return names
}

func DestroyGroup(name string) bool {
	groupsMu.Lock()
	g, exists := groups[name]
	if exists {
		delete(groups, name)
	}
	groupsMu.Unlock()

	if !exists {
		return false
	}
	_ = g.Close()
	log.Printf("[YukinoCache] destroyed cache group [%s]", name)
	return true
}

func DestroyAllGroups() {
	groupsMu.Lock()
	toClose := make([]*Group, 0, len(groups))
	for _, g := range groups {
		toClose = append(toClose, g)
	}
	groups = make(map[string]*Group)
	groupsMu.Unlock()

	for _, g := range toClose {
		_ = g.Close()
		log.Printf("[YukinoCache] destroyed cache group [%s]", g.name)
	}
}

func withPeerRequest(ctx context.Context) context.Context {
	return context.WithValue(ctx, peerRequestContextKey{}, true)
}

func isPeerRequest(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	value, ok := ctx.Value(peerRequestContextKey{}).(bool)
	return ok && value
}
