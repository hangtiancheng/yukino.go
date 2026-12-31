package yukino_cache

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
)

type ConsistentHashMap struct {
	mu         sync.RWMutex
	config     *ConHashConfig
	keys       []int
	hashMap    map[int][]string
	nodeHashes map[string][]int
	nodeCounts map[string]*int64
}

func NewConsistentHash(opts ...ConHashOption) *ConsistentHashMap {
	m := &ConsistentHashMap{
		config:     DefaultConHashConfig,
		hashMap:    make(map[int][]string),
		nodeHashes: make(map[string][]int),
		nodeCounts: make(map[string]*int64),
	}

	for _, opt := range opts {
		opt(m)
	}
	return m
}

type ConHashOption func(*ConsistentHashMap)

func WithConsistentHashConfig(config *ConHashConfig) ConHashOption {
	return func(m *ConsistentHashMap) {
		if config != nil {
			m.config = config
		}
	}
}

func (m *ConsistentHashMap) Add(nodes ...string) error {
	if len(nodes) == 0 {
		return errors.New("no nodes provided")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, node := range nodes {
		if node == "" {
			continue
		}
		m.addNodeLocked(node, m.config.DefaultReplicas)
	}
	sort.Ints(m.keys)
	return nil
}

func (m *ConsistentHashMap) Remove(node string) error {
	if node == "" {
		return errors.New("invalid node")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	return m.removeNodeLocked(node)
}

func (m *ConsistentHashMap) Get(key string) string {
	if key == "" {
		return ""
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	if len(m.keys) == 0 {
		return ""
	}

	hash := int(m.config.HashFunc([]byte(key)))
	idx := sort.Search(len(m.keys), func(i int) bool {
		return m.keys[i] >= hash
	})
	if idx == len(m.keys) {
		idx = 0
	}

	node := m.hashMap[m.keys[idx]][0]
	if counter, ok := m.nodeCounts[node]; ok {
		atomic.AddInt64(counter, 1)
	}
	return node
}

func (m *ConsistentHashMap) addNodeLocked(node string, replicas int) {
	if _, exists := m.nodeHashes[node]; exists {
		return
	}

	hashes := make([]int, 0, replicas)
	for i := range replicas {
		hash := int(m.config.HashFunc(fmt.Appendf(nil, "%s-%d", node, i)))
		// Tie-break deterministically, even when peers discover nodes in
		// different orders. Keep the other owners for later removals.
		owners := m.hashMap[hash]
		pos, found := slices.BinarySearch(owners, node)
		if found {
			continue
		}
		if len(owners) == 0 {
			m.keys = append(m.keys, hash)
		}
		m.hashMap[hash] = slices.Insert(owners, pos, node)
		hashes = append(hashes, hash)
	}
	m.nodeHashes[node] = hashes
	if _, ok := m.nodeCounts[node]; !ok {
		m.nodeCounts[node] = new(int64)
	}
}

func (m *ConsistentHashMap) removeNodeLocked(node string) error {
	hashes, ok := m.nodeHashes[node]
	if !ok {
		return fmt.Errorf("node %s not found", node)
	}

	toRemove := make(map[int]struct{}, len(hashes))
	for _, hash := range hashes {
		owners := m.hashMap[hash]
		if len(owners) == 1 {
			delete(m.hashMap, hash)
			toRemove[hash] = struct{}{}
		} else {
			pos, _ := slices.BinarySearch(owners, node)
			m.hashMap[hash] = slices.Delete(owners, pos, pos+1)
		}
	}

	kept := m.keys[:0]
	for _, k := range m.keys {
		if _, drop := toRemove[k]; !drop {
			kept = append(kept, k)
		}
	}
	m.keys = kept

	delete(m.nodeHashes, node)
	delete(m.nodeCounts, node)
	return nil
}

func (m *ConsistentHashMap) GetStats() map[string]float64 {
	m.mu.RLock()
	defer m.mu.RUnlock()

	stats := make(map[string]float64, len(m.nodeCounts))
	var total float64
	for node, counter := range m.nodeCounts {
		count := float64(atomic.LoadInt64(counter))
		stats[node] = count
		total += count
	}
	if total == 0 {
		return map[string]float64{}
	}
	for node := range stats {
		stats[node] /= total
	}
	return stats
}
