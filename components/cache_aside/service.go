package cache_aside

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

type Service struct {
	opts   *Options
	cache  Cache
	db     DB
	mu     sync.Mutex
	active map[string]*keyState
}

// Keep a generation only while operations on this key overlap. Database reads
// can run concurrently, but publishing a result must serialize with invalidation.
type keyState struct {
	refs       int
	mu         sync.RWMutex
	generation uint64
	writers    int
}

func (s *Service) track(key string) (*keyState, func()) {
	s.mu.Lock()
	state := s.active[key]
	if state == nil {
		state = &keyState{}
		s.active[key] = state
	}
	state.refs++
	s.mu.Unlock()
	return state, func() {
		s.mu.Lock()
		state.refs--
		if state.refs == 0 {
			delete(s.active, key)
		}
		s.mu.Unlock()
	}
}

func NewService(cache Cache, db DB, opts ...Option) *Service {
	s := Service{
		cache:  cache,
		active: make(map[string]*keyState),
		db:     db,
		opts:   &Options{},
	}

	for _, opt := range opts {
		if opt != nil {
			opt(s.opts)
		}
	}

	repair(s.opts)
	return &s
}

func (s *Service) Put(ctx context.Context, obj Object) error {
	if s == nil || s.opts == nil {
		return errors.New("cache service is not initialized")
	}
	if ctx == nil || obj == nil {
		return errors.New("context and object are required")
	}
	if s.cache == nil || s.db == nil {
		return errors.New("cache and database are required")
	}
	key := obj.Key()
	if key == "" {
		return errors.New("object key is empty")
	}
	state, release := s.track(key)
	defer release()
	state.mu.Lock()
	state.writers++
	state.mu.Unlock()
	defer func() {
		state.mu.Lock()
		state.writers--
		state.generation++
		state.mu.Unlock()
	}()
	if err := s.cache.Disable(ctx, key, s.opts.disableExpireSeconds); err != nil {
		return err
	}

	defer func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := s.cache.Enable(ctx, key, s.opts.enableDelayMillis); err != nil {
				s.opts.logger.Errorf("enable fail, key: %s, err: %v", key, err)
			}
		}()
	}()

	if err := s.cache.Del(ctx, key); err != nil {
		return err
	}

	return s.db.Put(ctx, obj)
}

func (s *Service) Get(ctx context.Context, obj Object) (useCache bool, err error) {
	if s == nil || s.opts == nil {
		return false, errors.New("cache service is not initialized")
	}
	if ctx == nil || obj == nil {
		return false, errors.New("context and object are required")
	}
	if s.cache == nil || s.db == nil {
		return false, errors.New("cache and database are required")
	}
	key := obj.Key()
	if key == "" {
		return false, errors.New("object key is empty")
	}
	v, err := s.cache.Get(ctx, key)
	if err != nil && !errors.Is(err, ErrorCacheMiss) {
		return false, err
	}

	if err == nil {
		if v == NullData {
			return true, ErrorDataNotExist
		}
		if strings.TrimRight(v, "\x00") == NullData {
			v = v[:len(v)-1]
		}
		return true, obj.Read(v)
	}

	state, release := s.track(key)
	defer release()
	state.mu.RLock()
	generation := state.generation
	state.mu.RUnlock()
	if err = s.db.Get(ctx, obj); err != nil && !errors.Is(err, ErrorDBMiss) {
		return false, err
	}

	var result error
	if errors.Is(err, ErrorDBMiss) {
		v, result = NullData, ErrorDataNotExist
	} else {
		v, err = obj.Write()
		if err != nil {
			return false, err
		}
		if strings.TrimRight(v, "\x00") == NullData {
			v += "\x00"
		}
	}

	state.mu.RLock()
	defer state.mu.RUnlock()
	if state.writers == 0 && state.generation == generation {
		if _, err := s.cache.PutWhenEnable(ctx, key, v, s.opts.CacheExpireSeconds()); err != nil {
			s.opts.logger.Errorf("cache fill failed, key: %s, err: %v", key, err)
		}
	}
	return false, result
}
