# go-stockfish

Production-oriented Go package for communicating with Stockfish using persistent pooled engine workers.

## Usage

```go
client, err := stockfish.New(context.Background(), stockfish.Config{
    PoolSize:         2,
    QueueSize:        16,
    PerEngineThreads: 1,
    TotalHashMB:      128,
    MaxMultiPV:       5,
})
if err != nil { /* handle */ }
defer client.Close(context.Background())

result, err := client.Evaluate(context.Background(), stockfish.EvalRequest{
    FEN:      "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1",
    MoveTime: 300 * time.Millisecond,
    // Depth:   16, // optional: depth search with movetime fallback
    MultiPV:  3,
})
if err != nil { /* handle */ }

fmt.Println(result.BestMove) // top line (MultiPV=1)
for _, line := range result.Lines {
    fmt.Printf("line=%d depth=%d pv=%v cp=%v mate=%v\n", line.MultiPV, line.Depth, line.PV, line.ScoreCP, line.Mate)
}
```

## Security and reliability hardening

- FEN input is normalized and validated as single-line data to prevent command-injection via newline-separated UCI commands.
- `MaxMultiPV` bounds per-request line count (`EvalRequest.MultiPV`) to prevent resource abuse.
- Depth-based requests use `go depth <N> movetime <ms>` so they still have a time fallback (`MoveTime` or `JobTimeout`, default 10s).
- Engine process wait state is synchronized to avoid races in concurrent shutdown/error paths.

## Architecture

1. `Client` owns a bounded job queue and a pool of long-lived `Engine` workers.
2. Each worker keeps one Stockfish subprocess alive and evaluates jobs sequentially over UCI.
3. `Evaluate` enqueues requests with context deadlines; workers send UCI commands and parse `info`/`bestmove` output.
4. `EvalResult` exposes both the primary line (`PV`, `ScoreCP`/`Mate`) and full multi-line analysis (`Lines`).
5. On engine failure, workers restart engines with bounded retries (`MaxRestarts`) and continue serving queued requests.

## Concurrency

`New` starts `PoolSize` persistent Stockfish processes; it does not spawn a new
process for each request. Concurrent calls to `Evaluate` are distributed across
the workers, with at most `PoolSize` positions analyzed at once and `QueueSize`
additional requests waiting.

Enqueueing is non-blocking, so a saturated client returns `ErrQueueFull` rather
than waiting for capacity. For large batches, use bounded caller concurrency
near `PoolSize` and treat the queue as a short burst buffer. CPU usage is roughly
`PoolSize * PerEngineThreads`, while hash memory remains fixed by the configured
per-engine or total hash limit.

## Configuration defaults

| Option | Default | Purpose |
| --- | --- | --- |
| `PoolSize` | `1` | Number of persistent Stockfish processes and concurrent analyses. |
| `QueueSize` | `PoolSize * 4` | Number of requests that may wait behind active workers. |
| `PerEngineThreads` | `1` | Stockfish search threads assigned to each engine process. |
| `PerEngineHashMB` | `16` MB | Hash memory per engine when `TotalHashMB` is not set. |
| `TotalHashMB` | unset | Total hash target divided across the engine pool when positive. |
| `MaxMultiPV` | `5` | Maximum accepted `MultiPV` value per request. |
| `JobTimeout` | `10s` | Maximum lifetime of an evaluation, including queue time. |
| `StartTimeout` | `5s` | Time allowed for an engine to complete UCI startup. |
| `ShutdownTimeout` | `5s` | Time allowed for an engine to stop cleanly. |
| `MaxRestarts` | `1` | Bounded engine restart retry setting after a failure. |
| `AllowUnsafeCPUOvercommit` | `false` | Allows configured engine threads to exceed the detected CPU count. |

Call `Close` when the client is no longer needed. Closing cancels the client,
stops its workers, and shuts down all persistent Stockfish processes.
