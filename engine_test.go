package stockfish

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

type evalResponse struct {
	result EvalResult
	err    error
}

const mockEngineLog = "GO_STOCKFISH_TEST_ENGINE_LOG"

func TestMain(m *testing.M) {
	if logPath := os.Getenv(mockEngineLog); logPath != "" {
		runMockEngine(logPath, os.Getenv("GO_STOCKFISH_TEST_ENGINE_MODE"))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runMockEngine(logPath, mode string) {
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		os.Exit(2)
	}
	defer log.Close()

	input := bufio.NewScanner(os.Stdin)
	stopAcknowledged := true
	for input.Scan() {
		command := input.Text()
		fmt.Fprintln(log, command)
		parts := strings.Fields(command)
		switch parts[0] {
		case "uci":
			fmt.Println("id name Mock Stockfish")
			fmt.Println("id author Go test")
			if mode != "minimal" {
				fmt.Println("option name Threads type spin default 1 min 1 max 8")
				fmt.Println("option name Hash type spin default 16 min 1 max 32")
				fmt.Println("option name MultiPV type spin default 1 min 1 max 3")
				fmt.Println("option name UCI_ShowWDL type check default false")
				fmt.Println("option name Mock Mode type combo default first choice var first choice var second choice")
			}
			fmt.Println("uciok")
		case "isready":
			fmt.Println("readyok")
		case "position":
			if command == "position fen "+invalidBoardFEN {
				fmt.Printf("info string CRITICAL ERROR: Command `%s` failed. Reason: mocked position error\n", command)
				return
			}
		case "go":
			switch command {
			case "go nodes 999", "go nodes 998":
				stopAcknowledged = command == "go nodes 999"
				fmt.Println("info depth 6 multipv 1 score cp 28 nodes 400 pv e2e4")
				fmt.Println("info depth 6 multipv 2 score cp 22 nodes 400 pv d2d4")
				fmt.Println("info depth 6 multipv 3 score cp 15 nodes 400 pv g1f3")
			case "go nodes 997":
				fmt.Println("info depth 7 multipv 1 score cp 17 pv d2d4")
				fmt.Println("bestmove d2d4")
			case "go nodes 42 searchmoves e7e5 c7c5 d7d5":
				fmt.Println("info string depth 99 score mate 999")
				fmt.Println("info depth 9 seldepth 16 multipv 1 score cp -15 wdl 11 969 20 nodes 630 nps 315000 hashfull 1 time 2 pv e7e5 g1f3")
				fmt.Println("info depth 9 multipv 2 score cp -20 pv c7c5")
				fmt.Println("info depth 9 multipv 3 score cp -25 pv d7d5")
				fmt.Println("bestmove e7e5 ponder g1f3")
			default:
				fmt.Println("info depth 2 score cp 12 pv e2e4")
				fmt.Println("bestmove e2e4")
			}
		case "stop":
			if stopAcknowledged {
				fmt.Println("info depth 7 multipv 1 score cp 15 lowerbound nodes 550 pv d2d4 d7d5")
				fmt.Println("bestmove d2d4 ponder d7d5")
			}
		case "quit":
			return
		}
	}
}

func mockConfig(t *testing.T, mode string) (Config, string) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := t.TempDir() + string(os.PathSeparator) + "commands.log"
	t.Setenv(mockEngineLog, logPath)
	t.Setenv("GO_STOCKFISH_TEST_ENGINE_MODE", mode)
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	return Config{BinaryPath: binary}, logPath
}

func mockLookAtLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func openTestClient(t *testing.T, cfg Config) *Client {
	t.Helper()
	client, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return client
}

func TestMockEngineCapabilities(t *testing.T) {
	cfg, log := mockConfig(t, "modern")
	cfg.ShowWDL = true
	client := openTestClient(t, cfg)
	info := client.EngineInfo()
	if info.Name != "Mock Stockfish" || info.Author != "Go test" || info.Options["MultiPV"].Max != 3 {
		t.Fatalf("bad engine handshake: %+v", info)
	}
	info.Options["Mock Mode"].Variants[0] = "changed"
	delete(info.Options, "UCI_ShowWDL")
	if copy := client.EngineInfo(); copy.Options["Mock Mode"].Variants[0] != "first choice" || copy.Options["UCI_ShowWDL"].Type != "check" {
		t.Fatal("options snapshot exposed mutable engine state")
	}

	req := EvalRequest{FEN: afterE4FEN, Nodes: 42, MultiPV: 3, SearchMoves: []string{"e7e5", "c7c5", "d7d5"}, HashPolicy: ResetGame}
	result, err := client.Evaluate(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if result.BestMove != "e7e5" || result.Ponder != "g1f3" || result.SideToMove != Black ||
		result.ScoreCP == nil || *result.ScoreCP != -15 || result.Mate != nil || result.SelDepth != 16 ||
		len(result.Lines) != 3 || result.WDL == nil ||
		result.Stats.Nodes == nil || *result.Stats.Nodes != 630 {
		t.Fatalf("unexpected evaluation: %+v", result)
	}
	req.HashPolicy = ReuseHash
	if _, err := client.Evaluate(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Evaluate(context.Background(), EvalRequest{FEN: initialFEN, Nodes: 42, MultiPV: 4}); err == nil {
		t.Fatal("accepted MultiPV above engine option range")
	}
	transcript := mockLookAtLog(t, log)
	want := "setoption name MultiPV value 3\nucinewgame\nisready\nposition fen " + afterE4FEN + "\ngo nodes 42 searchmoves e7e5 c7c5 d7d5\n"
	if !strings.Contains(transcript, want) || !strings.Contains(transcript, "setoption name UCI_ShowWDL value true\n") ||
		strings.Count(transcript, "uci\n") != 1 || strings.Count(transcript, "ucinewgame\n") != 1 ||
		strings.Count(transcript, "isready\n") != 2 || strings.Count(transcript, "position ") != 2 {
		t.Fatalf("unexpected command sequence:\n%s", transcript)
	}
}

func TestMockEngineMissingOptionalSettings(t *testing.T) {
	cfg, log := mockConfig(t, "minimal")
	cfg.ShowWDL = true
	client := openTestClient(t, cfg)
	result, err := client.Evaluate(context.Background(), EvalRequest{FEN: initialFEN, Nodes: 10})
	if err != nil || result.WDL != nil || result.BestMove != "e2e4" {
		t.Fatalf("minimal engine: %+v, %v", result, err)
	}
	if _, err := client.Evaluate(context.Background(), EvalRequest{FEN: initialFEN, MultiPV: 2, Nodes: 10}); err == nil {
		t.Fatal("multi-line search accepted for engine missing MultiPV")
	}
	if transcript := mockLookAtLog(t, log); strings.Contains(transcript, "setoption") {
		t.Fatalf("sent unsupported options:\n%s", transcript)
	}
}

func TestExplicitBinaryPathDoesNotFallBack(t *testing.T) {
	cfg, _ := mockConfig(t, "minimal")
	t.Setenv("PATH", t.TempDir()+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := resolveBinaryPath(cfg.BinaryPath + ".missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected an explicit missing executable error, got %v", err)
	}
}

func TestMockInterruptedSearch(t *testing.T) {
	for _, test := range []struct {
		name        string
		nodes       int64
		acknowledge bool
	}{
		{"acknowledged", 999, true},
		{"unresponsive", 998, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg, log := mockConfig(t, "modern")
			client := openTestClient(t, cfg)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			finished := make(chan evalResponse, 1)
			go func() {
				result, err := client.Evaluate(ctx, EvalRequest{FEN: initialFEN, Nodes: test.nodes, MultiPV: 3})
				finished <- evalResponse{result: result, err: err}
			}()
			command := fmt.Sprintf("go nodes %d\n", test.nodes)
			waitForCondition(t, func() bool { return strings.Contains(mockLookAtLog(t, log), command) })
			cancel()

			var response evalResponse
			select {
			case response = <-finished:
			case <-time.After(4 * time.Second):
				t.Fatal("cancelled search did not return")
			}
			result := response.result
			if !errors.Is(response.err, context.Canceled) || !result.Interrupted {
				t.Fatalf("missing cancellation status: %+v", response)
			}
			if test.acknowledge {
				if result.BestMove != "d2d4" || result.Ponder != "d7d5" ||
					len(result.Lines) != 1 || result.Depth != 7 || result.ScoreBound != LowerBound {
					t.Fatalf("incorrect stopped result: %+v", result)
				}
			} else if result.BestMove != "" || len(result.Lines) != 3 || result.Depth != 6 {
				t.Fatalf("incorrect partial result: %+v", result)
			}

			followup, err := client.Evaluate(context.Background(), EvalRequest{FEN: initialFEN, Nodes: 997})
			if err != nil || followup.Interrupted || followup.BestMove != "d2d4" || followup.Depth != 7 {
				t.Fatalf("next search: %+v, %v", followup, err)
			}
			transcript := mockLookAtLog(t, log)
			wantStarts := 1
			if !test.acknowledge {
				wantStarts = 2
			}
			if strings.Count(transcript, "uci\n") != wantStarts || strings.Count(transcript, "stop\n") != 1 {
				t.Fatalf("wrong stop and restart handshake:\n%s", transcript)
			}
		})
	}
}

func TestMockQueuedCancellation(t *testing.T) {
	cfg, log := mockConfig(t, "modern")
	cfg.QueueSize = 1
	client := openTestClient(t, cfg)
	activeCtx, stopActive := context.WithCancel(context.Background())
	defer stopActive()
	active := make(chan error, 1)
	go func() {
		_, err := client.Evaluate(activeCtx, EvalRequest{FEN: initialFEN, Nodes: 999})
		active <- err
	}()
	waitForCondition(t, func() bool { return strings.Contains(mockLookAtLog(t, log), "go nodes 999\n") })

	queuedCtx, stopQueued := context.WithCancel(context.Background())
	defer stopQueued()
	queued := make(chan evalResponse, 1)
	go func() {
		result, err := client.Evaluate(queuedCtx, EvalRequest{FEN: initialFEN, Nodes: 777})
		queued <- evalResponse{result: result, err: err}
	}()
	waitForCondition(t, func() bool { return len(client.jobs) == 1 })
	if _, err := client.Evaluate(context.Background(), EvalRequest{FEN: initialFEN, Nodes: 888}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("expected full queue, got %v", err)
	}
	stopQueued()
	select {
	case response := <-queued:
		if !errors.Is(response.err, context.Canceled) || !response.result.Interrupted || len(response.result.Lines) != 0 {
			t.Fatalf("bad queued cancellation: %+v", response)
		}
	case <-time.After(time.Second):
		t.Fatal("queued cancellation waited for the active search")
	}
	stopActive()
	if err := <-active; !errors.Is(err, context.Canceled) {
		t.Fatalf("active cancellation: %v", err)
	}
	waitForCondition(t, func() bool { return len(client.jobs) == 0 })
	if transcript := mockLookAtLog(t, log); strings.Contains(transcript, "nodes 777") || strings.Contains(transcript, "nodes 888") {
		t.Fatalf("a cancelled or rejected job ran:\n%s", transcript)
	}
}

func TestMockEnginePositionError(t *testing.T) {
	cfg, log := mockConfig(t, "modern")
	client := openTestClient(t, cfg)
	_, err := client.Evaluate(context.Background(), EvalRequest{FEN: invalidBoardFEN, Nodes: 996, MultiPV: 2})
	if !errors.Is(err, ErrInvalidPosition) || !strings.Contains(err.Error(), "mocked position error") {
		t.Fatalf("engine position diagnostic was lost: %v", err)
	}
	if transcript := mockLookAtLog(t, log); strings.Count(transcript, "uci\n") != 1 {
		t.Fatalf("invalid position was retried:\n%s", transcript)
	}
	if result, err := client.Evaluate(context.Background(), EvalRequest{FEN: initialFEN, Nodes: 997}); err != nil || result.BestMove != "d2d4" {
		t.Fatalf("engine did not recover for the next job: %+v, %v", result, err)
	}
}

func TestMockWorkerPool(t *testing.T) {
	cfg, log := mockConfig(t, "modern")
	cfg.PoolSize = 2
	cfg.AllowUnsafeCPUOvercommit = true
	client := openTestClient(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan evalResponse, cfg.PoolSize)
	for i := 0; i < cfg.PoolSize; i++ {
		go func() {
			result, err := client.Evaluate(ctx, EvalRequest{FEN: initialFEN, Nodes: 999})
			finished <- evalResponse{result: result, err: err}
		}()
	}
	waitForCondition(t, func() bool { return strings.Count(mockLookAtLog(t, log), "go nodes 999\n") == cfg.PoolSize })
	cancel()
	for i := 0; i < cfg.PoolSize; i++ {
		select {
		case response := <-finished:
			if !errors.Is(response.err, context.Canceled) || response.result.BestMove != "d2d4" {
				t.Fatalf("incorrect concurrent result: %+v", response)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("concurrent search did not return")
		}
	}
	if transcript := mockLookAtLog(t, log); strings.Count(transcript, "uci\n") != cfg.PoolSize {
		t.Fatalf("unexpected subprocess count:\n%s", transcript)
	}
}

func waitForCondition(t *testing.T, condition func() bool) {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for !condition() {
		select {
		case <-timer.C:
			t.Fatal("mock engine condition timed out")
		case <-ticker.C:
		}
	}
}
