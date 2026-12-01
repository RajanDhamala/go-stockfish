package stockfish

type searchOutput struct {
	result    EvalResult
	linesByPV []EvalLine
	terminal  EvalLine
}

func (output *searchOutput) update(line EvalLine) {
	stats := &output.result.Stats
	if line.Stats.Nodes != nil {
		stats.Nodes = line.Stats.Nodes
	}
	if line.Stats.NPS != nil {
		stats.NPS = line.Stats.NPS
	}
	if line.Stats.Time != nil {
		stats.Time = line.Stats.Time
	}
	if line.Stats.HashFull != nil {
		stats.HashFull = line.Stats.HashFull
	}
	if line.ScoreCP == nil && line.Mate == nil {
		return
	}
	if len(line.PV) == 0 {
		if line.Depth == 0 {
			output.terminal = line
		}
		return
	}
	if line.MultiPV == 1 {
		// Each Stockfish report starts at rank 1, including repeated reports
		// at the same depth. Never fill a new report with older ranks.
		clear(output.linesByPV)
		output.linesByPV = output.linesByPV[:0]
	}
	if line.MultiPV != len(output.linesByPV)+1 {
		return
	}
	for _, existing := range output.linesByPV {
		if line.PV[0] == existing.PV[0] {
			return
		}
	}
	output.linesByPV = append(output.linesByPV, line)
}

func (o *searchOutput) finish() EvalResult {
	result := o.result
	result.Lines = o.linesByPV

	var primary EvalLine

	switch {
	case isNoMove(result.BestMove):
		primary = o.terminal

	case len(result.Lines) > 0 &&
		(result.BestMove == "" ||
			result.BestMove == result.Lines[0].PV[0]):

		primary = result.Lines[0]
	}

	result.Depth = primary.Depth
	result.SelDepth = primary.SelDepth
	result.ScoreCP = primary.ScoreCP
	result.Mate = primary.Mate
	result.ScoreBound = primary.ScoreBound
	result.WDL = primary.WDL
	result.PV = append([]string(nil), primary.PV...)

	return result
}
