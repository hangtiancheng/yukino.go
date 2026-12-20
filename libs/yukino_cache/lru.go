package yukino_cache

import (
	"math"
	"sync"
	"time"
)

const maxExpireAt = math.MaxInt64

type Entry struct {
	Key      string
	Size     int
	ExpireAt int64
	Level    int
}

type lruStore struct {
	locks          []sync.Mutex
	caches         [][2]*cache
	onEvicted      func(key string, value Value)
	cleanupTick    *time.Ticker
	closeCh        chan struct{}
	closeOnce      sync.Once
	maxBucketBytes int64
	mask           int32
}

func NewStore(opts StoreOptions) *lruStore {
	if opts.BucketCount == 0 {
		opts.BucketCount = 16
	}
	if opts.CapPerBucket == 0 {
		opts.CapPerBucket = 512
	}
	if opts.Level2Cap == 0 {
		opts.Level2Cap = 256
	}
	if opts.CleanupInterval <= 0 {
		opts.CleanupInterval = time.Minute
	}

	mask := int(MaskOfNextPowOf2(opts.BucketCount))

	var maxBucketBytes int64
	if opts.MaxBytes > 0 {
		maxBucketBytes = opts.MaxBytes / int64(mask+1)
		if maxBucketBytes <= 0 {
			maxBucketBytes = 1
		}
	}

	s := &lruStore{
		locks:          make([]sync.Mutex, mask+1),
		caches:         make([][2]*cache, mask+1),
		onEvicted:      opts.OnEvicted,
		cleanupTick:    time.NewTicker(opts.CleanupInterval),
		closeCh:        make(chan struct{}),
		maxBucketBytes: maxBucketBytes,
		mask:           int32(mask),
	}

	for i := range s.caches {
		s.caches[i][0] = Create(opts.CapPerBucket)
		s.caches[i][1] = Create(opts.Level2Cap)
	}

	go s.cleanupLoop()

	return s
}

// Collect removals under lock and run user callbacks only after the outer
// operation has released its bucket, cache and group locks.
type evictions struct {
	notify func(string, Value)
	items  []node
}

func (e *evictions) add(nd node) {
	if e != nil && e.notify != nil {
		e.items = append(e.items, nd)
	}
}

func (e *evictions) flush() {
	for _, nd := range e.items {
		e.notify(nd.k, nd.v)
	}
}

func (s *lruStore) Get(key string) (Value, bool) {
	e := evictions{notify: s.onEvicted}
	defer e.flush()
	return s.get(key, &e)
}

func (s *lruStore) get(key string, e *evictions) (Value, bool) {
	idx := HashBKRD(key) & s.mask
	s.locks[idx].Lock()
	defer s.locks[idx].Unlock()

	l1, l2 := s.caches[idx][0], s.caches[idx][1]
	if nd, ok := l1.take(key); ok {
		if Now() >= nd.expireAt {
			e.add(nd)
			return nil, false
		}
		l2.put(key, nd.v, nd.expireAt, e)
		return nd.v, true
	}
	if nd, pos := l2.peek(key); nd != nil {
		if Now() >= nd.expireAt {
			expired, _ := l2.take(key)
			e.add(expired)
			return nil, false
		}
		l2.moveToFront(pos)
		return nd.v, true
	}
	return nil, false
}

func (s *lruStore) Set(key string, value Value) error {
	return s.SetWithExpiration(key, value, 0)
}

func (s *lruStore) SetWithExpiration(key string, value Value, expiration time.Duration) error {
	e := evictions{notify: s.onEvicted}
	defer e.flush()
	s.set(key, value, expirationAfter(expiration), &e)
	return nil
}

func expirationAfter(ttl time.Duration) int64 {
	if ttl > 0 {
		if now := Now(); now <= maxExpireAt-int64(ttl) {
			return now + int64(ttl)
		}
	}
	return maxExpireAt
}

func (s *lruStore) set(key string, value Value, expireAt int64, e *evictions) {
	idx := HashBKRD(key) & s.mask
	s.locks[idx].Lock()
	defer s.locks[idx].Unlock()

	l1, l2 := s.caches[idx][0], s.caches[idx][1]
	l2.take(key)
	l1.put(key, value, expireAt, e)
	for s.maxBucketBytes > 0 && l1.bytes+l2.bytes > s.maxBucketBytes {
		if !l1.evictOldest(e) && !l2.evictOldest(e) {
			break
		}
	}
}

func (s *lruStore) Delete(key string) bool {
	e := evictions{notify: s.onEvicted}
	defer e.flush()
	return s.remove(key, &e)
}

func (s *lruStore) remove(key string, e *evictions) bool {
	idx := HashBKRD(key) & s.mask
	s.locks[idx].Lock()
	defer s.locks[idx].Unlock()
	for _, level := range s.caches[idx] {
		if nd, ok := level.take(key); ok {
			e.add(nd)
			return true
		}
	}
	return false
}

func (s *lruStore) Clear() {
	e := evictions{notify: s.onEvicted}
	defer e.flush()
	s.purge(maxExpireAt, &e)
}

func (s *lruStore) purge(cutoff int64, e *evictions) {
	for i, levels := range s.caches {
		s.locks[i].Lock()
		for _, level := range levels {
			for key, pos := range level.hashMap {
				if level.m[pos-1].expireAt <= cutoff {
					nd, _ := level.take(key)
					e.add(nd)
				}
			}
		}
		s.locks[i].Unlock()
	}
}

func (s *lruStore) Len() int {
	count := 0
	for i, levels := range s.caches {
		s.locks[i].Lock()
		count += len(levels[0].hashMap) + len(levels[1].hashMap)
		s.locks[i].Unlock()
	}
	return count
}

// Walk snapshots one bucket at a time so callbacks may access the store.
// Returning false stops the entire walk.
func (s *lruStore) Walk(fn func(Entry) bool) {
	var entries []Entry
	for i := range s.caches {
		entries = entries[:0]
		s.locks[i].Lock()
		// Promotion and writes keep the two levels disjoint.
		for level := 1; level >= 0; level-- {
			s.caches[i][level].walk(func(key string, value Value, expireAt int64) bool {
				entry := Entry{Key: key, ExpireAt: expireAt, Level: level}
				if value != nil {
					entry.Size = value.Len()
				}
				entries = append(entries, entry)
				return true
			})
		}
		s.locks[i].Unlock()
		for _, entry := range entries {
			if !fn(entry) {
				return
			}
		}
	}
}

func (s *lruStore) Bytes() int64 {
	var total int64
	for i := range s.caches {
		s.locks[i].Lock()
		total += s.caches[i][0].bytes + s.caches[i][1].bytes
		s.locks[i].Unlock()
	}
	return total
}

func (s *lruStore) Evictions() int64 {
	var total int64
	for i := range s.caches {
		s.locks[i].Lock()
		total += s.caches[i][0].nevict + s.caches[i][1].nevict
		s.locks[i].Unlock()
	}
	return total
}

func (s *lruStore) Close() {
	s.closeOnce.Do(func() {
		if s.cleanupTick != nil {
			s.cleanupTick.Stop()
		}
		close(s.closeCh)
	})
}

const p, n = uint16(0), uint16(1)

func Now() int64 { return time.Now().UnixNano() }

func HashBKRD(s string) (hash int32) {
	for i := 0; i < len(s); i++ {
		hash = hash*131 + int32(s[i])
	}

	return hash
}

func MaskOfNextPowOf2(cap uint16) uint16 {
	if cap > 0 && cap&(cap-1) == 0 {
		return cap - 1
	}

	cap |= cap >> 1
	cap |= cap >> 2
	cap |= cap >> 4

	return cap | (cap >> 8)
}

type node struct {
	k        string
	v        Value
	expireAt int64
}

type cache struct {
	doubleLink [][2]uint16
	m          []node
	hashMap    map[string]uint16
	bytes      int64
	nevict     int64
	last       uint16
	free       uint16 // head of the free list, linked through doubleLink[idx][n]
}

func Create(cap uint16) *cache {
	return &cache{
		doubleLink: make([][2]uint16, int(cap)+1),
		m:          make([]node, cap),
		hashMap:    make(map[string]uint16, cap),
		last:       0,
	}
}

func entryBytes(key string, val Value) int64 {
	if val == nil {
		return int64(len(key))
	}
	return int64(len(key)) + int64(val.Len())
}

func (c *cache) put(key string, val Value, expireAt int64, e *evictions) {
	if nd, idx := c.peek(key); nd != nil {
		c.bytes += entryBytes(key, val) - entryBytes(nd.k, nd.v)
		nd.v, nd.expireAt = val, expireAt
		c.moveToFront(idx)
		return
	}

	if len(c.hashMap) == len(c.m) {
		c.evictOldest(e)
	}
	idx := c.free
	if idx != 0 {
		c.free = c.doubleLink[idx][n]
	} else {
		c.last++
		idx = c.last
	}
	c.pushFront(idx)
	c.m[idx-1] = node{k: key, v: val, expireAt: expireAt}
	c.hashMap[key] = idx
	c.bytes += entryBytes(key, val)
}

func (c *cache) peek(key string) (*node, uint16) {
	if idx, ok := c.hashMap[key]; ok {
		return &c.m[idx-1], idx
	}
	return nil, 0
}

// take unlinks the entry and releases both the key and value. Only live
// entries remain in the index and the recency list.
func (c *cache) take(key string) (node, bool) {
	idx, ok := c.hashMap[key]
	if !ok {
		return node{}, false
	}
	nd := c.m[idx-1]
	delete(c.hashMap, key)
	c.m[idx-1] = node{}
	c.bytes -= entryBytes(nd.k, nd.v)
	prev, next := c.doubleLink[idx][p], c.doubleLink[idx][n]
	c.doubleLink[prev][n] = next
	c.doubleLink[next][p] = prev
	c.doubleLink[idx] = [2]uint16{0, c.free}
	c.free = idx
	return nd, true
}

func (c *cache) evictOldest(e *evictions) bool {
	idx := c.doubleLink[0][p]
	if idx == 0 {
		return false
	}
	nd, _ := c.take(c.m[idx-1].k)
	c.nevict++
	e.add(nd)
	return true
}

func (c *cache) walk(walker func(key string, value Value, expireAt int64) bool) {
	for idx := c.doubleLink[0][n]; idx != 0; idx = c.doubleLink[idx][n] {
		if c.m[idx-1].expireAt > 0 && !walker(c.m[idx-1].k, c.m[idx-1].v, c.m[idx-1].expireAt) {
			return
		}
	}
}

func (c *cache) pushFront(idx uint16) {
	head := c.doubleLink[0][n]
	c.doubleLink[idx] = [2]uint16{0, head}
	c.doubleLink[head][p] = idx
	c.doubleLink[0][n] = idx
}

func (c *cache) moveToFront(idx uint16) {
	prev, next := c.doubleLink[idx][p], c.doubleLink[idx][n]
	if prev == 0 {
		return
	}
	c.doubleLink[prev][n] = next
	c.doubleLink[next][p] = prev
	c.pushFront(idx)
}

func (s *lruStore) cleanupLoop() {
	for {
		select {
		case <-s.cleanupTick.C:
			e := evictions{notify: s.onEvicted}
			s.purge(Now(), &e)
			e.flush()
		case <-s.closeCh:
			return
		}
	}
}
