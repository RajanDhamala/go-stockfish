package stockfish

import (
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func parseBestMoveLine(fields []string) (bestMove string, ponder string, ok bool) {
	if len(fields) < 2 || fields[0] != "bestmove" {
		return "", "", false
	}
	bestMove = fields[1]

	if len(fields) == 2 {
		return bestMove, "", true
	}
	if len(fields) == 4 && fields[2] == "ponder" {
		return bestMove, fields[3], true
	}
	return "", "", false
}

func isNoMove(move string) bool {
	return move == "(none)" || move == "0000"
}

func parseInfoLine(fields []string) EvalLine {
	line := EvalLine{MultiPV: 1}
	for i := 1; i < len(fields); i++ {
		field := fields[i]
		switch field {
		case "string":
			return line
		case "multipv", "depth", "seldepth", "hashfull", "nodes", "nps", "time":
			if i+1 >= len(fields) {
				return line
			}
			i++
			value, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				continue
			}
			switch field {
			case "multipv", "depth", "seldepth":
				if value > math.MaxInt32 {
					continue
				}
				switch field {
				case "multipv":
					line.MultiPV = int(value)
				case "depth":
					line.Depth = int(value)
				case "seldepth":
					line.SelDepth = int(value)
				}
			case "hashfull":
				if value <= 1000 {
					hash := int(value)
					line.Stats.HashFull = &hash
				}
			case "nodes":
				line.Stats.Nodes = &value
			case "nps":
				line.Stats.NPS = &value
			case "time":
				if value <= uint64(math.MaxInt64/int64(time.Millisecond)) {
					elapsed := time.Duration(value) * time.Millisecond
					line.Stats.Time = &elapsed
				}
			}
		case "score":
			if i+2 >= len(fields) {
				return line
			}
			kind := fields[i+1]
			value, err := strconv.Atoi(fields[i+2])
			i += 2
			if err != nil {
				continue
			}
			switch kind {
			case "cp":
				line.ScoreCP, line.Mate = &value, nil
			case "mate":
				line.ScoreCP, line.Mate = nil, &value
			default:
				continue
			}
			line.ScoreBound = ExactScore
			if i+1 < len(fields) && (fields[i+1] == string(LowerBound) || fields[i+1] == string(UpperBound)) {
				i++
				line.ScoreBound = ScoreBound(fields[i])
			}
		case "wdl":
			if i+3 >= len(fields) {
				return line
			}
			win, winErr := strconv.ParseUint(fields[i+1], 10, 16)
			draw, drawErr := strconv.ParseUint(fields[i+2], 10, 16)
			loss, lossErr := strconv.ParseUint(fields[i+3], 10, 16)
			i += 3
			if winErr == nil && drawErr == nil && lossErr == nil && win+draw+loss == 1000 {
				line.WDL = &WDL{Win: int(win), Draw: int(draw), Loss: int(loss)}
			}
		case "pv":
			line.PV = fields[i+1:]
			return line
		case "currmove", "currmovenumber", "tbhits", "sbhits", "cpuload":
			i++
		case "refutation", "currline":
			return line
		}
	}
	return line
}

// Match delimiters on complete words. Values and option names may contain spaces.
var (
	optionHeader = regexp.MustCompile(`^option\s+name\s+(.+?)\s+type\s+(check|spin|combo|button|string)(\s+|$)`)
	comboField   = regexp.MustCompile(`(?:^|\s+)(default|var)(?:\s+|$)`)
)

func parseOption(line string) (string, UCIOption, bool) {
	header := optionHeader.FindStringSubmatchIndex(line)
	if header == nil {
		return "", UCIOption{}, false
	}
	name := line[header[2]:header[3]]
	option := UCIOption{Type: line[header[4]:header[5]]}
	values := strings.TrimSpace(line[header[1]:])
	switch option.Type {
	case "string", "check":
		// A string default can itself contain any of the delimiters.
		if i := strings.IndexAny(values, " \t"); i >= 0 && values[:i] == "default" {
			option.Default = strings.TrimSpace(values[i:])
		}
	case "spin":
		minOK, maxOK := false, false
		fields := strings.Fields(values)
		for i := 0; i+1 < len(fields); i += 2 {
			switch fields[i] {
			case "default":
				option.Default = fields[i+1]
			case "min":
				value, err := strconv.Atoi(fields[i+1])
				option.Min, minOK = value, err == nil
			case "max":
				value, err := strconv.Atoi(fields[i+1])
				option.Max, maxOK = value, err == nil
			}
		}
		if !minOK || !maxOK || option.Min > option.Max {
			return "", UCIOption{}, false
		}
	case "combo":
		// Retain spaces in defaults and choices.
		tokens := comboField.FindAllStringSubmatchIndex(values, -1)
		for i, token := range tokens {
			end := len(values)
			if i+1 < len(tokens) {
				end = tokens[i+1][0]
			}
			value := strings.TrimSpace(values[token[1]:end])
			switch values[token[2]:token[3]] {
			case "default":
				option.Default = value
			case "var":
				option.Variants = append(option.Variants, value)
			}
		}
	}
	return name, option, true
}

func (info EngineInfo) option(name string) (string, UCIOption) {
	for advertised, option := range info.Options {
		if strings.EqualFold(name, advertised) {
			return advertised, option
		}
	}
	return "", UCIOption{}
}

func (info EngineInfo) clone() EngineInfo {
	info.Options = maps.Clone(info.Options)
	for name, option := range info.Options {
		option.Variants = slices.Clone(option.Variants)
		info.Options[name] = option
	}
	return info
}
