package stockfish

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestStockfishIntegration(t *testing.T) {
	binary := os.Getenv("STOCKFISH_TEST_BINARY")
	if binary == "" {
		var err error
		binary, err = exec.LookPath("stockfish")
		if err != nil {
			t.Skip("stockfish is unavailable; set STOCKFISH_TEST_BINARY to run integration tests")
		}
	}
	const jobTimeout = time.Second
	client := openTestClient(t, Config{
		BinaryPath: binary, ShowWDL: true, HashPolicy: ResetGame, JobTimeout: jobTimeout,
	})
	info := client.EngineInfo()
	t.Logf("engine: %s", info.Name)
	if !strings.Contains(info.Name, "Stockfish") || info.Author == "" || info.Options["MultiPV"].Type != "spin" {
		t.Fatalf("unexpected identification: %+v", info)
	}

	ctx := context.Background()
	result, err := client.Evaluate(ctx, EvalRequest{
		FEN: afterE4FEN, Nodes: 8000,
		SearchMoves: []string{"c7c5", "e7e5"}, MultiPV: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.SideToMove != Black || len(result.Lines) != 2 ||
		result.Lines[0].PV[0] != result.BestMove || result.Stats.Nodes == nil || *result.Stats.Nodes < 500 ||
		*result.Stats.Nodes > 20000 ||
		result.Stats.NPS == nil || result.Stats.Time == nil || result.Stats.HashFull == nil ||
		result.SelDepth == 0 || result.Interrupted {
		t.Fatalf("bad node-limited MultiPV result: %+v", result)
	}
	for _, line := range result.Lines {
		if line.PV[0] != "c7c5" && line.PV[0] != "e7e5" {
			t.Fatalf("search returned an unrestricted move: %+v", line)
		}
		if line.ScoreCP == nil || line.Mate != nil {
			t.Fatalf("expected a centipawn score: %+v", line)
		}
		if info.Options["UCI_ShowWDL"].Type == "check" {
			if line.WDL == nil || line.WDL.Win+line.WDL.Draw+line.WDL.Loss != 1000 {
				t.Fatalf("expected a per-mille WDL distribution: %+v", line)
			}
		}
	}
	complete, err := client.Evaluate(ctx, EvalRequest{
		FEN: initialFEN, MultiPV: 4, Depth: 4, SearchMoves: []string{"d2d4", "e2e4"},
	})
	if err != nil || len(complete.Lines) != 2 || complete.Depth != 4 {
		t.Fatalf("bad depth-limited MultiPV result: %+v, %v", complete, err)
	}

	fenResult, err := client.Evaluate(ctx, EvalRequest{
		FEN: "rnbqkbnr/ppp1pppp/8/3p4/3P4/8/PPP1PPPP/RNBQKBNR w KQkq - 0 2", SearchMoves: []string{"c2c4"},
		Depth: 4, HashPolicy: ReuseHash,
	})
	if err != nil || fenResult.BestMove != "c2c4" || fenResult.SideToMove != White || fenResult.Depth != 4 {
		t.Fatalf("bad FEN result: %+v, %v", fenResult, err)
	}

	checkmate, err := client.Evaluate(ctx, EvalRequest{
		FEN: "7k/6Q1/6K1/8/8/8/8/8 b - - 0 1", Depth: 2, MultiPV: 3,
	})
	if err != nil || !isNoMove(checkmate.BestMove) || checkmate.Mate == nil || *checkmate.Mate != 0 ||
		checkmate.ScoreCP != nil || len(checkmate.Lines) != 0 {
		t.Fatalf("bad checkmate result: %+v, %v", checkmate, err)
	}

	mateInOne, err := client.Evaluate(ctx, EvalRequest{
		FEN: "7k/8/5KQ1/8/8/8/8/8 w - - 0 1", Depth: 4,
	})
	if err != nil || mateInOne.BestMove != "g6g7" || mateInOne.Mate == nil ||
		*mateInOne.Mate != 1 || mateInOne.ScoreCP != nil || mateInOne.SideToMove != White {
		t.Fatalf("bad mate-in-one result: %+v, %v", mateInOne, err)
	}

	t.Run("search limits", func(t *testing.T) {
		testStockfishSearchLimits(t, client, jobTimeout)
	})
}

func testStockfishSearchLimits(t *testing.T, client *Client, jobTimeout time.Duration) {
	const moveTime = 100 * time.Millisecond
	for _, test := range []struct {
		name       string
		request    EvalRequest
		depth      int
		timed      bool
		nodeBudget bool
	}{
		{name: "depth only", request: EvalRequest{Depth: 8}, depth: 8},
		{name: "movetime only", request: EvalRequest{MoveTime: moveTime}, timed: true},
		{name: "depth wins", request: EvalRequest{Depth: 5, MoveTime: 500 * time.Millisecond}, depth: 5},
		{name: "movetime wins", request: EvalRequest{Depth: 100, MoveTime: moveTime}, timed: true},
		{name: "nodes win", request: EvalRequest{Depth: 100, Nodes: 8000, MoveTime: 500 * time.Millisecond}, nodeBudget: true},
		{name: "implicit movetime", request: EvalRequest{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.request.FEN = initialFEN
			result, err := client.Evaluate(context.Background(), test.request)
			if err != nil || result.BestMove == "" || result.Interrupted || result.Stats.Time == nil {
				t.Fatalf("search did not complete: %+v, %v", result, err)
			}
			t.Logf("depth %d, engine time %v", result.Depth, *result.Stats.Time)
			if test.depth > 0 && result.Depth != test.depth {
				t.Errorf("reached depth %d, want %d", result.Depth, test.depth)
			}
			if test.timed && (result.Depth >= 100 || *result.Stats.Time < moveTime/2 || *result.Stats.Time > 4*moveTime) {
				t.Errorf("movetime did not stop the search near %v: %+v", moveTime, result)
			}
			if test.nodeBudget && (result.Stats.Nodes == nil || *result.Stats.Nodes < 1000 ||
				*result.Stats.Nodes > 20000 || result.Depth >= test.request.Depth) {
				t.Errorf("node budget did not stop the search: %+v", result)
			}
		})
	}

	t.Run("caller deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		result, err := client.Evaluate(ctx, EvalRequest{FEN: initialFEN, MoveTime: 500 * time.Millisecond})
		if !errors.Is(err, context.DeadlineExceeded) || !result.Interrupted {
			t.Fatalf("caller deadline did not interrupt the search: %+v, %v", result, err)
		}
	})

	t.Run("job timeout", func(t *testing.T) {
		request := EvalRequest{FEN: initialFEN, MoveTime: 3 * jobTimeout}
		result, err := client.Evaluate(context.Background(), request)
		if !errors.Is(err, context.DeadlineExceeded) || !result.Interrupted {
			t.Fatalf("job timeout did not interrupt the search: %+v, %v", result, err)
		}
		followup, err := client.Evaluate(context.Background(), EvalRequest{FEN: initialFEN, Depth: 5})
		if err != nil || followup.Depth != 5 || followup.Interrupted {
			t.Fatalf("search after timeout: %+v, %v", followup, err)
		}
	})
}
