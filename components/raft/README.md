<div align="center">

# raft

**Raft you can read in one sitting — plus a key-value store on top.**

A from-scratch Go implementation of the Raft consensus algorithm (leader election, log replication, cluster membership changes, `ReadIndex`) exposed through a small HTTP key-value API.

[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Module](https://img.shields.io/badge/module-components%2Fraft-blue)](go.mod)

</div>

---

> [!WARNING]
> This is a **demo / teaching implementation**. The transport is stubbed out (messages are produced but not actually shipped between processes) and the default storage is in-memory. Do not use it for real data.

## Local development

Run `go test -race ./...` before changing election or replication logic. The HTTP demo accepts PUT and POST with bodies up to 1 MiB. Node IDs must be positive decimal integers. Query parameters are excluded from keys. A successful response confirms handoff to the local proxy. Consensus may still be pending. The [Raft KV application](../../apps/raft_kv/README.md) has a separate implementation and test suite. Run both when comparing behavior.

[Workspace commands](../../README.md#development)

## Architecture

```text
      HTTP API  (PUT /<key>, POST /<nodeID>)
           │                    │
     proposeC              confChangeC
           │                    │
           └────────┬───────────┘
                    V
             ┌─────────────┐        Ready()         ┌──────────────┐
             │ raftProxy   │ <───────────────────── │   raft.Node  │
             │  (driver)   │                        │  (core FSM)  │
             └──────┬──────┘                        └──────┬───────┘
                    │ commitC                              │
                    V                                      V
             ┌─────────────┐                        ┌──────────────┐
             │  kvStore    │                        │ raft.Storage │
             │ state mach. │                        │ (in-memory)  │
             └─────────────┘                        └──────────────┘
```

- **root package** — the consensus core. Pure state machine, no networking: `raft`, `follower.go`, `candidate.go`, `leader.go`, `log.go`, `progress.go`, `read.go`, `storage.go`, `node.go`, `ready.go`.
- **`proxy.go`** — the driver. Ticks the node, drains `Ready()`, applies committed entries, and calls `Advance()`.
- **`kv_store.go`** — the application state machine; consumes `commitC`.
- **`http_api.go`** — client-facing HTTP surface.

## Features

- **Full election state machine** — Follower, PreCandidate, Candidate, Leader, with randomized election timeouts and pre-vote to avoid disruptive servers.
- **Log replication** — leader append, follower append/heartbeat handling, match/next index tracking per peer, and commit-index advancement by quorum.
- **Membership changes** — `ConfChangeAddNode` / `ConfChangeRemoveNode` applied through the log.
- **ReadIndex** — linearizable reads without appending to the log.
- **Storage abstraction** — `Storage` interface with a ready-to-use `MemoryStorage`.
- **Batching by design** — the `Ready()` / `Advance()` cycle groups hard state, entries, messages, and committed entries into one atomic-ish unit of work.

## Run

```bash
go run ./cmd/raftkv
# HTTP API on :8091
```

## HTTP API

| Request                                 | Effect                                          |
| --------------------------------------- | ----------------------------------------------- |
| `PUT /<key>` — body is the value        | Propose a write through Raft.                   |
| `POST /<nodeID>` — body is node context | Propose a `ConfChangeAddNode` for that node ID. |

```bash
# propose a write
curl -X PUT http://localhost:8091/name -d 'yukino'

# add node 2 to the cluster
curl -X POST http://localhost:8091/2 -d 'node-2-context'
```

Committed entries are delivered on `commitC` and applied by `kvStore`.

## Embedding it

The core is a `Node` you can drive from any transport:

```go
c := raft.Config{
	ID:            1,
	ElectionTick:  10,
	HeartbeatTick: 1,
	Storage:       raft.NewMemoryStorage(),
}

node := raft.StartNode(&c, []raft.Peer{{ID: 1}})

go func() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		node.Tick()
	}
}()

for {
	select {
	case <-node.Ready():
		// The node has already persisted entries and HardState.
		// Send messages to peers and apply committed entries before Advance.
		node.Advance()
	}
}

_ = node.Propose(ctx, []byte("key=value"))
_ = node.ProposeConfChange(ctx, raft.ConfChange{NodeID: 2, Type: raft.ConfChangeAddNode})
_ = node.ReadIndex(ctx, nil)
```

## Core types

| Type         | Purpose                                                                                                                          |
| ------------ | -------------------------------------------------------------------------------------------------------------------------------- |
| `Node`       | Public driver interface: `Tick`, `Campaign`, `Propose`, `ProposeConfChange`, `ReadIndex`, `ApplyConfChange`, `Ready`, `Advance`. |
| `Config`     | Node ID, tick counts, storage, and election knobs.                                                                               |
| `Entry`      | A log entry (`Index`, `Term`, `Type`, `Data`).                                                                                   |
| `Message`    | The wire-level Raft RPC union (append, vote, heartbeat, snapshot, read index, …).                                                |
| `HardState`  | Durable `Term` / `Vote` / `Commit`.                                                                                              |
| `SoftState`  | Volatile `Lead` / `RaftState`.                                                                                                   |
| `ConfChange` | Membership operation applied through the log.                                                                                    |
| `Storage`    | Interface for term, entries, last index, and hard-state persistence.                                                             |

## Testing

```bash
go test ./...
```

## License

[MIT](../../LICENSE) © hangtiancheng
