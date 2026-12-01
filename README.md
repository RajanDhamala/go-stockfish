# go-stockfish

A Go library for analyzing chess positions with a pool of persistent Stockfish processes.

## Quick start

Run the example with your Stockfish executable.

```sh
go run ./examples/basic -binary "$HOME/stockfish-optimized/stockfish/stockfish-linux-x86-64-universal"
```

Set `Config.BinaryPath` to select an executable in Go. An empty path looks up `stockfish` in `PATH`. Open a client with `stockfish.New` and call `Close` when finished.

```go
result, err := client.Evaluate(ctx, stockfish.EvalRequest{
    FEN:   "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1",
    Depth: 16,
})
```

## Search options

- Use `Depth` for search depth, `MoveTime` for engine time, or `Nodes` for a node budget. You can combine them and Stockfish stops at the first limit it reaches. Node counts can overshoot the target.
- `JobTimeout` defaults to 10 seconds and includes queue time for single requests. When both `MoveTime` and `Nodes` are omitted, the engine gets a time limit slightly below `JobTimeout`. A caller deadline or job timeout can return partial results with `Interrupted` set.
- Supply a valid `FEN`. The library sends it as supplied and leaves chess legality to Stockfish. Use `SearchMoves` to restrict the candidate moves Stockfish searches.
- Scores and optional WDL are from `SideToMove` at the search root. `Lines` can contain a partial MultiPV report. Enable WDL with `Config.ShowWDL` and discover engine options with `client.EngineInfo()`.
- `PoolSize` controls concurrent searches. When the queue fills, `Evaluate` returns `ErrQueueFull`. Workers reuse their own hash by default. Use `stockfish.ResetGame` for fresh search state.

## Worker routing and batches

Worker IDs run from `0` through `PoolSize-1`. `EvaluateOn(ctx, id, request)` prefers that worker and can fall back to another idle worker. `EvalResult.WorkerID` tells you which worker ran the search.

```go
preferred := 0
results, err := client.EvaluateBatch(ctx, requests, stockfish.BatchOptions{
    SameWorker:      true,
    PreferredWorker: &preferred,
})
```

`SameWorker: true` runs the entire batch sequentially on one worker, which can reuse its hash across nearby positions. With `SameWorker: false`, available workers can process positions concurrently. `PreferredWorker` is optional. Results follow input order and each has its own `Err`. A batch uses one queue slot. The caller context covers the whole batch, and `JobTimeout` applies to each search once assigned.

## Tests

```sh
STOCKFISH_TEST_BINARY="$HOME/stockfish-optimized/stockfish/stockfish-linux-x86-64-universal" go test ./...
```

Without `STOCKFISH_TEST_BINARY`, integration tests use `stockfish` from `PATH` when available.
