package stockfish

import (
	"fmt"
	"math"
	"strings"
	"time"
)

type searchRequest struct {
	position  string
	goCommand string
	side      Color
	multiPV   int
	hash      HashPolicy
}

func prepareSearch(request EvalRequest, cfg validatedConfig) (searchRequest, error) {
	if request.Depth < 0 || request.Depth > math.MaxInt32 {
		return searchRequest{}, fmt.Errorf("invalid depth")
	}
	if request.Nodes < 0 {
		return searchRequest{}, fmt.Errorf("invalid nodes")
	}
	if request.MoveTime < 0 {
		return searchRequest{}, fmt.Errorf("invalid movetime")
	}
	if request.MultiPV < 0 || request.MultiPV > cfg.maxMultiPV {
		return searchRequest{}, fmt.Errorf("invalid multipv")
	}
	if request.HashPolicy > ResetGame {
		return searchRequest{}, fmt.Errorf("invalid hash policy")
	}

	prepared := searchRequest{
		multiPV: max(1, request.MultiPV),
		hash:    request.HashPolicy,
	}

	if prepared.hash == DefaultHashPolicy {
		prepared.hash = cfg.hashPolicy
	}

	if strings.ContainsAny(request.FEN, "\r\n\x00") {
		return searchRequest{}, ErrInvalidPosition
	}
	prepared.position = "position fen " + request.FEN
	// Read the side for score metadata without changing the FEN sent to Stockfish.
	if fields := strings.Fields(request.FEN); len(fields) > 1 {
		switch fields[1] {
		case "w":
			prepared.side = White
		case "b":
			prepared.side = Black
		}
	}

	var command strings.Builder
	command.WriteString("go")

	if request.Depth > 0 {
		fmt.Fprintf(&command, " depth %d", request.Depth)
	}

	if request.Nodes > 0 {
		fmt.Fprintf(&command, " nodes %d", request.Nodes)
	}

	moveTime := request.MoveTime

	if moveTime == 0 && request.Nodes == 0 {
		moveTime = cfg.jobTimeout -
			min(cfg.jobTimeout/10, 100*time.Millisecond)
	}

	if moveTime > 0 {
		fmt.Fprintf(
			&command,
			" movetime %d",
			max(1, moveTime.Milliseconds()),
		)
	}

	if len(request.SearchMoves) > 0 {
		for _, move := range request.SearchMoves {
			if !safeUCIToken(move) {
				return searchRequest{}, ErrInvalidPosition
			}
		}

		command.WriteString(" searchmoves ")
		command.WriteString(
			strings.Join(request.SearchMoves, " "),
		)
	}

	prepared.goCommand = command.String()

	return prepared, nil
}

// safeUCIToken keeps each SearchMoves entry within one UCI token.
func safeUCIToken(value string) bool {
	return value != "" &&
		!strings.ContainsAny(value, " \t\r\n\x00\v\f")
}
