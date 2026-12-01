package stockfish

import (
	"errors"
	"testing"
	"time"
)

const initialFEN = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"
const afterE4FEN = "rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq - 0 1"
const invalidBoardFEN = "invalid b - - 0 1"

func TestPrepareSearch(t *testing.T) {
	cfg := validatedConfig{jobTimeout: 10 * time.Second, maxMultiPV: 5, hashPolicy: ReuseHash}
	for _, test := range []struct {
		name                string
		request             EvalRequest
		position, goCommand string
		side                Color
	}{
		{"legacy depth", EvalRequest{FEN: initialFEN, Depth: 12}, "position fen " + initialFEN, "go depth 12 movetime 9900", White},
		{"default time", EvalRequest{FEN: initialFEN}, "position fen " + initialFEN, "go movetime 9900", White},
		{"black to move", EvalRequest{FEN: afterE4FEN, Nodes: 1000, SearchMoves: []string{"e7e5"}, MultiPV: 5}, "position fen " + afterE4FEN, "go nodes 1000 searchmoves e7e5", Black},
		{"FEN with combined limits", EvalRequest{FEN: initialFEN, Depth: 16, Nodes: 6000000000, MoveTime: time.Microsecond, SearchMoves: []string{"c2c4", "g1f3"}, MultiPV: 2}, "position fen " + initialFEN, "go depth 16 nodes 6000000000 movetime 1 searchmoves c2c4 g1f3", White},
		{"en passant", EvalRequest{FEN: "4k3/8/8/3pP3/8/8/8/4K3 w - d6", SearchMoves: []string{"e5d6"}, Nodes: 5}, "position fen 4k3/8/8/3pP3/8/8/8/4K3 w - d6", "go nodes 5 searchmoves e5d6", White},
		{"promotion", EvalRequest{FEN: "7k/P7/8/8/8/8/8/4K3 w - - 0 1", SearchMoves: []string{"a7a8n"}, Nodes: 5}, "position fen 7k/P7/8/8/8/8/8/4K3 w - - 0 1", "go nodes 5 searchmoves a7a8n", White},
		{"engine validates FEN", EvalRequest{FEN: invalidBoardFEN, Nodes: 5}, "position fen " + invalidBoardFEN, "go nodes 5", Black},
		{"FEN passed through as supplied", EvalRequest{FEN: "8/8/8/8/8/8/8/8  x - - 0 1", Nodes: 5}, "position fen 8/8/8/8/8/8/8/8  x - - 0 1", "go nodes 5", ""},
		{"engine validates search moves", EvalRequest{FEN: initialFEN, SearchMoves: []string{"e1g1"}, Nodes: 5}, "position fen " + initialFEN, "go nodes 5 searchmoves e1g1", White},
	} {
		t.Run(test.name, func(t *testing.T) {
			prepared, err := prepareSearch(test.request, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if prepared.position != test.position || prepared.goCommand != test.goCommand ||
				prepared.side != test.side || prepared.hash != ReuseHash {
				t.Fatalf("unexpected search: %+v", prepared)
			}
		})
	}
}

func TestRejectInvalidSearchInput(t *testing.T) {
	cfg := validatedConfig{jobTimeout: 10 * time.Second, maxMultiPV: 5, hashPolicy: ReuseHash}
	for _, request := range []EvalRequest{
		{FEN: initialFEN + "\nquit"},
		{FEN: invalidBoardFEN, SearchMoves: []string{"depth 20"}},
		{FEN: initialFEN, SearchMoves: []string{"e2e4", "depth 20"}},
		{FEN: initialFEN, SearchMoves: []string{""}},
	} {
		if _, err := prepareSearch(request, cfg); !errors.Is(err, ErrInvalidPosition) {
			t.Errorf("expected invalid position for %+v, got %v", request, err)
		}
	}
	for _, request := range []EvalRequest{
		{FEN: initialFEN, Depth: -1},
		{FEN: initialFEN, Nodes: -1},
		{FEN: initialFEN, MoveTime: -time.Second},
		{FEN: initialFEN, MultiPV: -1},
		{FEN: initialFEN, MultiPV: 6},
		{FEN: initialFEN, HashPolicy: 99},
	} {
		if _, err := prepareSearch(request, cfg); err == nil {
			t.Errorf("accepted invalid request %+v", request)
		}
	}
}
