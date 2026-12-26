<div align="center">

# time_wheel

**Efficient delayed scheduling — in memory, and across a cluster.**

Two scheduling primitives in one module: a classic in-process **timing wheel** for millions of local timers, and a **Redis-backed delay queue** that fires HTTP callbacks at second-level precision.

[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Module](https://img.shields.io/badge/module-components%2Ftime__wheel-blue)](go.mod)

</div>

## Local development

Call `Stop` from the owning goroutine after producers have stopped. It waits for running callbacks, so calling it inside a callback would wait for itself. Set `REDIS_TEST_ADDR` to exercise the delayed queue with `go test -count=1 ./...`.

[Workspace commands](../../README.md#development)

## Why a timing wheel?

A heap of `time.Timer`s costs `O(log n)` per insert and gives you one goroutine (or one timer) per task. A timing wheel buckets tasks by slot and advances a cursor each tick — inserts are `O(1)`, and a single goroutine drives every task.

```text
slot:   [0]   [1]   [2]   [3]   [4]   [5]   [6]   [7]   [8]   [9]
              ^
           curSlot ──> tick every `interval`

task scheduled at now + 3*interval     -> slot 3, cycle 0
task scheduled at now + 12*interval    -> slot 2, cycle 1
```

Tasks that wrap past the end of the wheel carry a `cycle` counter and only fire when the cursor reaches them on the correct revolution.

## Features

### `TimeWheel` — in-process

- **O(1) insert and remove** via a slot array of linked lists, plus a `key → element` index for cancellation.
- **Cycle-aware scheduling** — `executeAt` is converted to `(pos, cycle)` so arbitrarily far-future tasks work with a small wheel.
- **Panic-isolated tasks** — the driver goroutine recovers and logs instead of dying, keeping the wheel alive.
- **Idempotent `Stop`** — guarded by `sync.Once`; stops the ticker and closes the run loop.

### `RedisDelayQueue` — distributed

- **Shared schedule**. One sorted set holds JSON tasks scored by fractional Unix seconds. A hash maps each key to the latest serialized task. Both use the Redis Cluster hash tag `{wheel}`.
- **Replacement and cancellation**. Lua removes the previous member before scheduling a replacement. Cancellation removes the indexed member by key.
- **Claim and dispatch**. Each tick examines up to 1,000 due entries and atomically claims those matching the index. The callback runs after removal. A crash after claim can lose delivery, so keep a durable source of work and reconcile missing callbacks.
- **HTTP callback execution** — each due task is a `RedisDelayTask` describing an HTTP request; tasks run concurrently with panic isolation.

## Install

```bash
go get github.com/hangtiancheng/yukino.go/components/time_wheel
```

## Quick start

### In-process wheel

```go
wheel := time_wheel.NewTimeWheel(10, 500*time.Millisecond) // 10 slots, 500ms per tick
defer wheel.Stop()

wheel.AddTask("send-reminder", func() {
	log.Println("reminder fired")
}, time.Now().Add(3*time.Second))

// cancel before it fires
wheel.RemoveTask("send-reminder")
```

### Redis delay queue

```go
client := redis.NewClient("tcp", "localhost:6379", "")

delayQueue := time_wheel.NewRedisDelayQueue(client, time_wheel_http.NewClient())
defer delayQueue.Stop()

ctx := context.Background()

err := delayQueue.AddTask(ctx, "order-42-timeout", &time_wheel.RedisDelayTask{
	CallbackURL: "https://internal.example.com/orders/42/timeout",
	Method:      http.MethodPost,
	Req:         map[string]any{"orderID": 42},
	Header:      map[string]string{"X-Source": "time-wheel"},
}, time.Now().Add(30*time.Minute))
```

```go
// cancel the task before it fires
err = delayQueue.RemoveTask(ctx, "order-42-timeout", time.Now().Add(30*time.Minute))
```

> [!IMPORTANT]
> Cancellation is keyed by task ID. The time argument is ignored. A delayed cancellation can remove a newer schedule with the same ID.

## API

### `TimeWheel`

| Method                            | Description                                                     |
| --------------------------------- | --------------------------------------------------------------- |
| `NewTimeWheel(slotNum, interval)` | Build and start the wheel. Defaults: `10` slots, `1s` interval. |
| `AddTask(key, task, executeAt)`   | Schedule `task` under `key`.                                    |
| `RemoveTask(key)`                 | Cancel by key.                                                  |
| `Stop()`                          | Stop the wheel.                                                 |

### `RedisDelayQueue`

| Method                                   | Description                                |
| ---------------------------------------- | ------------------------------------------ |
| `NewRedisDelayQueue(redisClient, httpClient)` | Build and start the delay queue.            |
| `AddTask(ctx, key, task, executeAt)`     | Validate and enqueue a callback task.      |
| `RemoveTask(ctx, key, executeAt)`        | Remove the current schedule by key. |
| `Stop()`                                 | Stop the delay queue.                      |

`RedisDelayTask` fields: `Key`, `CallbackURL`, `Method` (`GET`/`POST` only), `Req`, `Header`.

### Lua scripts

See [the Lua scripts](time_wheel_lua.go) for the exact ordering of index checks and removals. A claimed task cannot be cancelled by deleting its schedule.

## Testing

```bash
go test ./...
```

The local wheel runs without dependencies. Set `REDIS_TEST_ADDR` for the claim script test. Set `WHEEL_TEST_REDIS_ADDR` for the end-to-end HTTP callback test. Use an isolated Redis instance because the worker claims due tasks from the shared wheel. The HTTP helper caps decoded JSON responses at 1 MiB.

## Layout

```
time_wheel/
├── time_wheel.go        # in-process timing wheel
├── redis_delay_queue.go # Redis-backed delay queue
├── time_wheel_lua.go    # atomic Lua scripts
└── pkg/
    ├── http/            # small JSON HTTP client used for callbacks
    ├── redis/           # minimal Redis client surface
    └── util/            # time formatting helpers
```

## License

[MIT](../../LICENSE) © hangtiancheng
