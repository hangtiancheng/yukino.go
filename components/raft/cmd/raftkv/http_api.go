package main

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/hangtiancheng/yukino.go/components/raft"
)

type service struct {
	proposeC    chan<- string
	confChangeC chan<- raft.ConfChange
	kvStore     *kvStore
}

func newService(kvStore *kvStore, proposeC chan<- string, confChangeC chan<- raft.ConfChange) *service {
	return &service{
		proposeC:    proposeC,
		confChangeC: confChangeC,
		kvStore:     kvStore,
	}
}

func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		w.Header().Set("Allow", "PUT, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	key := r.URL.Path
	if len(key) < 2 || key[0] != '/' {
		http.Error(w, "missing key or node ID", http.StatusBadRequest)
		return
	}
	var nodeID uint64
	if r.Method == http.MethodPost {
		var err error
		nodeID, err = strconv.ParseUint(key[1:], 10, 64)
		if err != nil || nodeID == 0 {
			http.Error(w, "invalid node ID", http.StatusBadRequest)
			return
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "read request body", http.StatusInternalServerError)
		return
	}
	ctx := r.Context()
	if ctx.Err() != nil {
		return
	}
	if r.Method == http.MethodPut {
		s.kvStore.propose(ctx, key, string(body))
		return
	}
	select {
	case s.confChangeC <- raft.ConfChange{NodeID: nodeID, Type: raft.ConfChangeAddNode, Context: body}:
	case <-ctx.Done():
	}
}

func serveHttpApi(port int, s *service) {
	srv := http.Server{
		Addr:    ":" + strconv.Itoa(port),
		Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
	}

	if err := srv.ListenAndServe(); err != nil {
		panic(err)
	}
}
