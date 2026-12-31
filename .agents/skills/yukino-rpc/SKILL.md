---
name: yukino-rpc
description: >
  Build, modify, or debug the Go TCP RPC module
  github.com/hangtiancheng/yukino.go/libs/yukino_rpc.
  Use for its pkg/rpc client/server APIs, reflection handlers, server streams,
  binary framing, codecs, etcd registry, discovery, balancing, and resilience.
  This skill targets yukino_rpc rather than grpc-go.
---

# yukino_rpc

Source root: `libs/yukino_rpc/`. The public framework import is
`github.com/hangtiancheng/yukino.go/libs/yukino_rpc/pkg/rpc`.
`pkg/api` contains sample services; the implementation is under `internal/`.
Transport is a custom TCP protocol. Read the relevant implementation before
changing behavior; dependencies and toolchain requirements come from
`go.mod` and the repository's `go.work`.

## Source guide

| Work                                                       | Read                                                                                                                                                                                                                                                        |
| ---------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Public aliases, Dial/options, Invoke/InvokeAsync/NewStream | [pkg/rpc/rpc.go](../../../libs/yukino_rpc/pkg/rpc/rpc.go), [pkg/rpc/client.go](../../../libs/yukino_rpc/pkg/rpc/client.go), [pkg/rpc/stream.go](../../../libs/yukino_rpc/pkg/rpc/stream.go)                                                                 |
| Public server, reflected method dispatch, shutdown         | [pkg/rpc/server.go](../../../libs/yukino_rpc/pkg/rpc/server.go), [internal/server/handler.go](../../../libs/yukino_rpc/internal/server/handler.go), [internal/server/server.go](../../../libs/yukino_rpc/internal/server/server.go)                         |
| Wire encoding and body codecs                              | [internal/protocol](../../../libs/yukino_rpc/internal/protocol), [internal/codec](../../../libs/yukino_rpc/internal/codec)                                                                                                                                  |
| Futures, streams, framing, connection reuse                | [internal/transport](../../../libs/yukino_rpc/internal/transport)                                                                                                                                                                                           |
| Registry-mode call paths and discovery                     | [internal/client](../../../libs/yukino_rpc/internal/client), [internal/registry/registry.go](../../../libs/yukino_rpc/internal/registry/registry.go)                                                                                                        |
| Balancers, circuit breaker, limiter                        | [internal/load_balance](../../../libs/yukino_rpc/internal/load_balance), [internal/breaker/breaker.go](../../../libs/yukino_rpc/internal/breaker/breaker.go), [internal/limiter/token_bucket.go](../../../libs/yukino_rpc/internal/limiter/token_bucket.go) |

## Public API and mode selection

`Dial(target, opts...) (*ClientConn, error)` validates the codec and builds
a lazy connection pool; it does not establish the TCP connection.
Options are `WithTimeout`, `WithDialCodec`, `WithRegistry`, and
`WithLoadBalancer`. Defaults are JSON and five seconds.

| Mode                               | Behavior                                                                                                                                                                   |
| ---------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Static, without a non-nil registry | Uses target directly and one pool. No client limiter, circuit breaker, discovery, or load-balancer selection.                                                              |
| Registry, with `WithRegistry(reg)` | Ignores target, discovers by service name on each call, uses the default round-robin or supplied LoadBalancer, and creates address pools and per-service/address breakers. |

Both modes reject nonpositive timeouts.

- `Invoke(ctx, service, method, args, reply) error` is unary and adds the
  configured timeout to the caller context.
- `InvokeAsync(ctx, service, method, args) (*Future, error)` returns after sending.
  The configured timeout and caller cancellation can complete the future.
  Completion removes pending state. OnComplete supports multiple callbacks.
  Wait returns raw bytes and GetResult decodes into the supplied reply.
- `NewStream(ctx, service, method, args) (ClientStream, error)` opens a
  server stream. Setup uses the configured timeout.
  The caller context controls its lifetime. The public interface has `Recv(any) error` and
  `Context()`; cancel the supplied context to abandon it.
- `ClientConn.Close()` closes pools and stops its client limiter, but
  does not close a supplied Registry. Close the registry through its owner.

## Server methods and codec behavior

`NewServer(opts...) *Server` defaults to JSON and panics on invalid codec
options. `WithCodec` sets the fallback for a request whose CodecType is zero;
a non-zero request CodecType selects the codec per request.

`Register(name, service)` stores the supplied receiver and overwrites a
previous registration under the same name. It does not validate methods.
Register a pointer when handlers have pointer receivers. Calls resolve
exported methods by name and accept these shapes:

```text
Method(ctx context.Context, req *Request) (*Reply, error)
Method(req *Request, reply *Reply) error
Method(req *Request, stream rpc.ServerStream) error
```

The stream interface exposes `Send(any) error` and `Context()`.
Only server streaming is implemented. Handler panics during the reflective
call become error responses. Unary handlers run synchronously in the
connection read loop; streaming handlers run in separate goroutines.
A slow unary call delays later requests on that connection.

- Handler contexts belong to the connection. Closing a connection cancels
  its context. Cancellation of one client RPC is local.
- Unary handlers retain reply pointers for encoding. Use generated message
  pointers with CodecProto. Typed nil pointers encode as null in JSON.
- Errors crossing the wire are plain Header.Error strings reconstructed
  with `errors.New`; server error types and identities are not preserved.

## Framing, timeouts, and stream behavior

Frames contain a ten-byte prefix:
big-endian `uint16 Magic = 0x1234`, `uint32 HeaderLen`,
`uint32 BodyLen`, then a JSON header and encoded body.
Header fields include RequestID, ServiceName, MethodName, Error, CodecType,
Compression, and optional StreamFlag. Framework send paths use gzip bodies;
no public compression option is exposed.

- Responses are demultiplexed by RequestID and StreamFlag:
  None=0 for unary, Data=1, End=2, Error=3 for streams.
  A stream request has no distinguishing request flag; the reflected server
  signature decides the response convention. Match Invoke/NewStream to that
  signature.
- Dispatch errors can arrive as unary errors before stream setup.
  The client routes them to the matching stream by request ID.
- The header limit is 64 KiB, the decoded body limit is 16 MiB and the
  wire body limit is 17 MiB to allow gzip overhead.
- Each address pool currently allows one TCP connection. Stream data uses
  a 64-frame buffer; a full buffer blocks the shared client read loop,
  delaying other responses on the socket. Consume promptly.
- The pool observes context cancellation while waiting and dialing. The
  dialer also limits connection setup to five seconds. A partial frame write
  closes the connection. Unary completion releases pending state.
- There is no application heartbeat. TCP closure fails pending futures and
  streams. Socket Close sets `SetLinger(0)` for TCP connections.

## Registry and resilience

`NewRegistry(endpoints)` creates an etcd client.
`Register(service, rpc.Instance{Addr: addr}, ttl)` writes a leased address
under `/github.com/hangtiancheng/yukino.go/libs/yukino_rpc/services/`;
TTL is in seconds. Keepalive closure ends its drain goroutine without
re-registering. `Registry.Close()` cancels its work and closes the etcd client.

Discover loads a snapshot, then watches from the following revision.
A stopped watch triggers a fresh snapshot. Cached instances are copied
and sorted by address for position-based load balancers.

- Pools and per-service/address breakers are retained until the client is
  closed; discovery removal does not evict them.
- The server and registry client each have a quota of 10000 requests,
  replenished in full on a one-second ticker. Despite the TokenBucket name,
  the implementation is a periodic full reset, not continuous refill.
- Registry client breakers use ten recorded outcomes, failure ratio 0.6,
  and five seconds open, then admit one half-open probe.
  Unary outcomes are recorded via futures. A stream records its outcome
  at termination or when Recv observes it. Cancellation is tracked separately.

`Serve(listener)` accepts TCP connections. `GracefulStop()` closes the
listener, interrupts idle reads, and waits for active handlers/streams,
without an internal deadline. `Stop()` closes sockets without waiting for
handlers; it can be used as a timed fallback. Stop the server to release
its limiter. Serve returns unexpected accept errors.

## Example and verification

```go
package rpcexample

import (
    "context"

    rpc "github.com/hangtiancheng/yukino.go/libs/yukino_rpc/pkg/rpc"
)

type Args struct{ A, B int }
type Reply struct{ Result int }
type Math struct{}

func (*Math) Add(ctx context.Context, args *Args) (*Reply, error) {
    return &Reply{Result: args.A + args.B}, nil
}

func NewMathServer() *rpc.Server {
    server := rpc.NewServer()
    server.Register("Math", &Math{})
    return server
}

func Add(ctx context.Context, conn *rpc.ClientConn, a, b int) (int, error) {
    var reply Reply
    err := conn.Invoke(ctx, "Math", "Add", &Args{A: a, B: b}, &reply)
    return reply.Result, err
}
```

The server's owner supplies a `net.Listener` to Serve and shuts it down.
The client is obtained with `rpc.Dial(addr)` and closed by its owner.
From `libs/yukino_rpc`, run `go test ./...`.
Existing tests use ephemeral loopback listeners, `net.Pipe`, and offline
registry maps; they do not require a running etcd cluster.
Use deadlines in streaming tests and verify both handler shape and call mode.
