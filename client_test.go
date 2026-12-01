package stockfish

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestEvaluateOnWorker(t *testing.T) {
	cfg, log := mockConfig(t, "modern")
	cfg.PoolSize, cfg.AllowUnsafeCPUOvercommit = 2, true
	client := openTestClient(t, cfg)
	for _, w := range client.workers {
		if cap(w.jobs) != 1 {
			t.Fatalf("worker %d queue capacity is %d", w.id, cap(w.jobs))
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	active := make(chan evalResponse, 1)
	go func() {
		result, err := client.EvaluateOn(ctx, 0, EvalRequest{FEN: initialFEN, Nodes: 999})
		active <- evalResponse{result: result, err: err}
	}()
	waitForCondition(t, func() bool { return strings.Contains(mockLookAtLog(t, log), "go nodes 999\n") })

	request := EvalRequest{FEN: initialFEN, Nodes: 997}
	if result, err := client.EvaluateOn(nil, 0, request); err != nil || result.WorkerID != 1 {
		t.Fatalf("wanted fallback to worker 1: %+v, %v", result, err)
	}
	preferred := 0
	batch, err := client.EvaluateBatch(nil, []EvalRequest{request, request}, BatchOptions{
		SameWorker: true, PreferredWorker: &preferred,
	})
	if err != nil || len(batch) != 2 || batch[0].Err != nil || batch[1].Err != nil ||
		batch[0].Result.WorkerID != 1 || batch[1].Result.WorkerID != 1 {
		t.Fatalf("wanted the entire batch to fall back to worker 1: %+v, %v", batch, err)
	}
	cancel()
	response := <-active
	if !errors.Is(response.err, context.Canceled) || response.result.WorkerID != 0 {
		t.Fatalf("wanted running search on worker 0: %+v", response)
	}
	if result, err := client.EvaluateOn(nil, 0, request); err != nil || result.WorkerID != 0 {
		t.Fatalf("wanted idle preferred worker 0: %+v, %v", result, err)
	}
	if result, err := client.EvaluateOn(nil, 2, request); err == nil || result.WorkerID != -1 {
		t.Fatalf("accepted an out-of-range worker: %+v, %v", result, err)
	}
}

func TestEvaluateBatchSameWorker(t *testing.T) {
	cfg, log := mockConfig(t, "modern")
	cfg.PoolSize, cfg.AllowUnsafeCPUOvercommit = 2, true
	client := openTestClient(t, cfg)
	preferred := 1
	results, err := client.EvaluateBatch(nil, []EvalRequest{
		{FEN: initialFEN, Nodes: 997},
		{FEN: invalidBoardFEN, Nodes: 996},
		{FEN: initialFEN, Nodes: 20},
	}, BatchOptions{SameWorker: true, PreferredWorker: &preferred})
	if err != nil || len(results) != 3 {
		t.Fatalf("batch failed: %+v, %v", results, err)
	}
	if results[0].Err != nil || results[0].Result.BestMove != "d2d4" ||
		!errors.Is(results[1].Err, ErrInvalidPosition) ||
		results[2].Err != nil || results[2].Result.BestMove != "e2e4" {
		t.Fatalf("wanted ordered results including the individual error: %+v", results)
	}
	for i, item := range results {
		if item.Result.WorkerID != preferred {
			t.Fatalf("position %d ran on worker %d, want %d", i, item.Result.WorkerID, preferred)
		}
	}
	transcript := mockLookAtLog(t, log)
	if strings.Count(transcript, "uci\n") != 3 || strings.Contains(transcript, "ucinewgame\n") {
		t.Fatalf("expected one restart and no hash resets:\n%s", transcript)
	}
}

func TestEvaluateBatchDistributedCancellation(t *testing.T) {
	cfg, log := mockConfig(t, "modern")
	cfg.PoolSize, cfg.AllowUnsafeCPUOvercommit = 2, true
	cfg.QueueSize = 1
	client := openTestClient(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var results []BatchResult
	var err error
	preferred := 0
	go func() {
		defer close(done)
		results, err = client.EvaluateBatch(ctx, []EvalRequest{
			{FEN: initialFEN, Nodes: 999},
			{FEN: initialFEN, Nodes: 999},
			{FEN: initialFEN, Nodes: 997},
		}, BatchOptions{PreferredWorker: &preferred})
	}()
	waitForCondition(t, func() bool { return strings.Count(mockLookAtLog(t, log), "go nodes 999\n") == 2 })
	cancel()
	<-done
	if !errors.Is(err, context.Canceled) || len(results) != 3 {
		t.Fatalf("wanted partial batch results: %+v, %v", results, err)
	}
	for index, id := range []int{0, 1, -1} {
		item := results[index]
		if !errors.Is(item.Err, context.Canceled) || !item.Result.Interrupted || item.Result.WorkerID != id {
			t.Fatalf("position %d should be canceled with worker ID %d: %+v", index, id, item)
		}
		if id >= 0 && item.Result.BestMove != "d2d4" {
			t.Fatalf("position %d lost its stopped search output: %+v", index, item)
		}
	}
	if strings.Contains(mockLookAtLog(t, log), "go nodes 997\n") {
		t.Fatal("a position began searching after its batch was canceled")
	}
}
