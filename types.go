package stockfish

import (
	"errors"
	"fmt"
	"time"
)

var (
	ErrQueueFull       = errors.New("stockfish queue is full")
	ErrClientClosed    = errors.New("stockfish client is closed")
	ErrEngineStopped   = errors.New("stockfish engine is not running")
	ErrInvalidPosition = errors.New("invalid stockfish position")
)

type Config struct {
	// BinaryPath selects an executable. An empty path looks up stockfish in PATH.
	BinaryPath               string
	PoolSize                 int
	QueueSize                int
	PerEngineThreads         int
	TotalHashMB              int
	PerEngineHashMB          int
	MaxMultiPV               int
	JobTimeout               time.Duration
	StartTimeout             time.Duration
	ShutdownTimeout          time.Duration
	MaxRestarts              int
	AllowUnsafeCPUOvercommit bool
	ShowWDL                  bool       // Enables UCI_ShowWDL when advertised.
	HashPolicy               HashPolicy // Defaults to ReuseHash.
}

// HashPolicy controls how each worker handles state from its previous search.
type HashPolicy uint8

const (
	// DefaultHashPolicy inherits Config.HashPolicy, which defaults to ReuseHash.
	DefaultHashPolicy HashPolicy = iota
	// ReuseHash keeps the assigned engine's transposition table and search history.
	ReuseHash
	// ResetGame sends ucinewgame, which clears Stockfish's hash and search history.
	ResetGame
)

type EvalRequest struct {
	FEN         string        // FEN of the position to search.
	MoveTime    time.Duration // Zero uses a fallback just below JobTimeout unless Nodes is set.
	Depth       int           // Zero omits the depth limit.
	MultiPV     int           // Zero requests one line.
	Nodes       int64         // Zero omits the node limit.
	SearchMoves []string      // Legal root moves to search. Empty means all legal moves.
	HashPolicy  HashPolicy    // DefaultHashPolicy inherits the client setting.
}

// BatchOptions controls how the client assigns positions to workers.
type BatchOptions struct {
	SameWorker      bool // Keep the batch on one worker and evaluate in input order.
	PreferredWorker *int // Prefer this ID when idle. Nil lets any worker take the work.
}

// BatchResult contains the evaluation and error for one input position.
type BatchResult struct {
	Result EvalResult
	Err    error
}

// Color identifies the side to move at the search root.
type Color string

const (
	White Color = "white"
	Black Color = "black"
)

type ScoreBound string

const (
	ExactScore ScoreBound = ""
	LowerBound ScoreBound = "lowerbound"
	UpperBound ScoreBound = "upperbound"
)

// WDL gives Stockfish's estimated win, draw and loss chances in per mille.
type WDL struct {
	Win, Draw, Loss int
}

// SearchStats contains cumulative engine measurements. Nil fields were omitted.
type SearchStats struct {
	Nodes    *uint64
	NPS      *uint64
	Time     *time.Duration
	HashFull *int // Transposition table occupancy in per mille.
}

// EvalLine reports one principal variation. ScoreCP and Mate are mutually
// exclusive and, like WDL, use the root side-to-move perspective.
type EvalLine struct {
	MultiPV    int
	PV         []string
	Depth      int
	ScoreCP    *int
	Mate       *int // Signed distance in moves. Zero denotes an already mated side.
	SelDepth   int
	ScoreBound ScoreBound
	WDL        *WDL
	Stats      SearchStats
}

// EvalResult reports the engine's best move and latest MultiPV report. The
// top-level score, PV and WDL describe rank 1 when it agrees with BestMove.
type EvalResult struct {
	BestMove    string
	Ponder      string
	PV          []string
	Depth       int
	ScoreCP     *int
	Mate        *int
	Lines       []EvalLine
	SideToMove  Color
	SelDepth    int
	ScoreBound  ScoreBound
	WDL         *WDL
	Stats       SearchStats // Latest reported search-wide measurements.
	Interrupted bool        // The context ended or engine output was interrupted.
	WorkerID    int         // Zero-based client worker ID, or -1 when unassigned.
}

// EngineInfo describes the engine's response to the UCI handshake.
type EngineInfo struct {
	Name    string
	Author  string
	Options map[string]UCIOption // Keys preserve the engine's advertised spelling.
}

type UCIOption struct {
	Type     string
	Default  string
	Min, Max int      // Limits for spin options.
	Variants []string // Choices for combo options.
}

type OpError struct {
	Op  string
	Err error
}

func (e *OpError) Error() string {
	return fmt.Sprintf("stockfish %s: %v", e.Op, e.Err)
}

func (e *OpError) Unwrap() error {
	return e.Err
}
