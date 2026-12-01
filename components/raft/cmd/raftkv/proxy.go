package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/hangtiancheng/yukino.go/components/raft"
)

type raftProxy struct {
	proposeC    <-chan string
	confChangeC <-chan raft.ConfChange
	commitC     chan<- *string
	id          uint64
	peers       []string

	node raft.Node

	storage raft.Storage
}

func newRaftProxy(id uint64, peers []string, proposeC <-chan string, confChangeC <-chan raft.ConfChange) <-chan *string {
	commitC := make(chan *string)
	r := raftProxy{
		proposeC:    proposeC,
		confChangeC: confChangeC,
		commitC:     commitC,
		id:          id,
		peers:       peers,
		storage:     raft.NewMemoryStorage(),
	}

	go r.run()
	return commitC
}

func (r *raftProxy) run() {
	peers := make([]raft.Peer, 0, len(r.peers))
	for i := range r.peers {
		peers = append(peers, raft.Peer{ID: uint64(i + 1)})
	}

	c := raft.Config{
		ID:            uint64(r.id),
		ElectionTick:  10,
		HeartbeatTick: 1,
		Storage:       r.storage,
	}

	r.node = raft.StartNode(&c, peers)

	go r.listen()
}

func (r *raftProxy) listen() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	go r.listenRequest()

	for {
		select {
		case <-ticker.C:
			r.node.Tick()

		case rd := <-r.node.Ready():
			r.applyReady(rd)
			r.node.Advance()
		}
	}
}

// applyReady feeds committed entries to the state machine (and membership
// changes back into the node). Hard state and unstable entries are persisted
// by the node itself when Advance is called; message transport between
// processes is intentionally stubbed in this demo.
func (r *raftProxy) applyReady(rd raft.Ready) {
	for _, entry := range rd.CommittedEntries {
		switch entry.Type {
		case raft.EntryConfChange:
			var cc raft.ConfChange
			if err := json.Unmarshal(entry.Data, &cc); err != nil {
				continue
			}
			r.node.ApplyConfChange(cc)
		case raft.EntryNormal:
			if len(entry.Data) == 0 {
				// Leader no-op entry.
				continue
			}
			data := string(entry.Data)
			r.commitC <- &data
		}
	}
}

func (r *raftProxy) listenRequest() {
	for {
		select {
		case prop, ok := <-r.proposeC:
			if !ok {
				return
			}
			r.node.Propose(context.Background(), []byte(prop))

		case cc, ok := <-r.confChangeC:
			if !ok {
				return
			}
			r.node.ProposeConfChange(context.Background(), cc)
		}
	}

}
