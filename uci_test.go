package stockfish

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseUCI(t *testing.T) {
	line := parseInfoLine(strings.Fields("info depth 12 seldepth 19 multipv 3 score mate -4 upperbound wdl 0 20 980 nodes 4294967300 nps 4294967301 hashfull 0 time 230 tbhits 1 pv e2e4 e7e5"))
	if line.MultiPV != 3 || line.Depth != 12 || line.SelDepth != 19 ||
		line.ScoreCP != nil || line.Mate == nil || *line.Mate != -4 || line.ScoreBound != UpperBound ||
		!reflect.DeepEqual(line.PV, []string{"e2e4", "e7e5"}) || line.WDL == nil || *line.WDL != (WDL{0, 20, 980}) {
		t.Fatalf("incorrect analysis line: %+v", line)
	}
	stats := line.Stats
	if stats.Nodes == nil || *stats.Nodes != 4294967300 || stats.NPS == nil || *stats.NPS != 4294967301 ||
		stats.HashFull == nil || *stats.HashFull != 0 || stats.Time == nil || *stats.Time != 230*time.Millisecond {
		t.Fatalf("incorrect search stats: %+v", stats)
	}
	for _, message := range []string{
		"info string score cp 200 depth 8 pv e2e4",
		"info depth 9 currmove d2d4 currmovenumber 2",
		"info nodes -5 time 9223372036854775807 wdl 200 500 -1",
	} {
		ignored := parseInfoLine(strings.Fields(message))
		if ignored.ScoreCP != nil || ignored.Mate != nil || ignored.WDL != nil || len(ignored.PV) != 0 || ignored.Stats != (SearchStats{}) {
			t.Errorf("parsed invalid analysis from %q: %+v", message, ignored)
		}
	}

	for _, example := range []struct {
		input, best, ponder string
		ok                  bool
	}{
		{"bestmove e7e8q ponder d7d5", "e7e8q", "d7d5", true},
		{"bestmove (none)", "(none)", "", true},
		{"bestmove 0000", "0000", "", true},
		{"bestmove e2e4 ponder", "", "", false},
		{"bestmove e2e4 ponder nonsense", "e2e4", "nonsense", true},
		{"bestmove e2e4 unknown e7e5", "", "", false},
	} {
		best, ponder, ok := parseBestMoveLine(strings.Fields(example.input))
		if best != example.best || ponder != example.ponder || ok != example.ok {
			t.Errorf("unexpected bestmove parse for %q: %q %q %t", example.input, best, ponder, ok)
		}
	}
}

func TestParseOptions(t *testing.T) {
	for _, example := range []struct {
		input, name string
		option      UCIOption
	}{
		{"option name Debug Log File type string default some min max var path", "Debug Log File", UCIOption{Type: "string", Default: "some min max var path"}},
		{"option name Path type string default", "Path", UCIOption{Type: "string"}},
		{"option name MultiPV type spin default 1 min 1 max 256", "MultiPV", UCIOption{Type: "spin", Default: "1", Min: 1, Max: 256}},
		{"option name Clear Hash type button", "Clear Hash", UCIOption{Type: "button"}},
		{"option name Mode type combo default normal play var fast play var normal play", "Mode", UCIOption{Type: "combo", Default: "normal play", Variants: []string{"fast play", "normal play"}}},
	} {
		name, option, ok := parseOption(example.input)
		if !ok || name != example.name || !reflect.DeepEqual(option, example.option) {
			t.Errorf("unexpected option for %q: %q %+v", example.input, name, option)
		}
	}
}

func TestSearchOutputKeepsLatestReportIntact(t *testing.T) {
	var output searchOutput
	for _, message := range []string{
		"info depth 10 multipv 1 score cp 50 wdl 100 880 20 pv e2e4",
		"info depth 10 multipv 2 score cp 10 pv g1f3",
		"info depth 10 multipv 1 score mate 2 lowerbound pv d2d4",
		"info depth 17 nodes 500 currmove d2d4 currmovenumber 1",
		"info depth 17 multipv 2 score cp 20",
	} {
		output.update(parseInfoLine(strings.Fields(message)))
	}
	output.result.BestMove = "d2d4"
	result := output.finish()
	if len(result.Lines) != 1 || result.Depth != 10 || result.WDL != nil ||
		result.ScoreCP != nil || result.Mate == nil || *result.Mate != 2 || result.ScoreBound != LowerBound ||
		result.Stats.Nodes == nil || *result.Stats.Nodes != 500 {
		t.Fatalf("analysis mixed old and new reports: %+v", result)
	}
	output.result.BestMove = "e2e4"
	result = output.finish()
	if result.Mate != nil || result.ScoreCP != nil || len(result.PV) != 0 {
		t.Fatalf("attached a score to a different bestmove: %+v", result)
	}
}
