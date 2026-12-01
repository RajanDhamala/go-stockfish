package stockfish

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const stopTimeout = 500 * time.Millisecond

type Engine struct {
	cfg     validatedConfig
	info    EngineInfo
	multiPV int

	cmd    *exec.Cmd
	stdin  *os.File
	stdout *os.File

	lines    chan string
	readErr  error // Published by closing lines.
	waitDone chan struct{}
	waitErr  error // Published by closing waitDone.
	stopCh   chan struct{}

	mu        sync.Mutex
	closeOnce sync.Once
	alive     atomic.Bool
}

func newEngine(ctx context.Context, cfg validatedConfig) (*Engine, error) {
	cmd := exec.Command(cfg.binaryPath)

	reader, stdin, err := os.Pipe()
	if err != nil {
		return nil, &OpError{Op: "stdin pipe", Err: err}
	}
	// Own the read end so cmd.Wait cannot close it before the final output is read.
	stdout, writer, err := os.Pipe()
	if err != nil {
		_ = reader.Close()
		_ = stdin.Close()
		return nil, &OpError{Op: "stdout pipe", Err: err}
	}
	cmd.Stdin = reader
	cmd.Stdout = writer
	cmd.Stderr = io.Discard

	err = cmd.Start()
	_ = reader.Close()
	_ = writer.Close()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, &OpError{Op: "start process", Err: err}
	}

	engine := &Engine{
		cfg:      cfg,
		cmd:      cmd,
		stdin:    stdin,
		stdout:   stdout,
		lines:    make(chan string, 1024),
		waitDone: make(chan struct{}),
		stopCh:   make(chan struct{}),
	}
	engine.alive.Store(true)

	go engine.readLoop()
	go func() {
		if err := cmd.Wait(); err != nil {
			engine.waitErr = &OpError{Op: "wait process", Err: err}
		}
		engine.alive.Store(false)
		close(engine.waitDone)
	}()

	if err := engine.bootstrap(ctx); err != nil {
		if ctx.Err() != nil {
			engine.invalidate()
		}
		_ = closeEngine(engine, cfg.shutdownTimeout)
		return nil, err
	}
	return engine, nil
}

func (e *Engine) bootstrap(ctx context.Context) error {
	if err := e.send(ctx, "uci"); err != nil {
		return err
	}

	e.info.Options = make(map[string]UCIOption)
	for {
		line, err := e.receive(ctx)
		if err != nil {
			return err
		}
		if line == "uciok" {
			break
		}
		if name, ok := strings.CutPrefix(line, "id name "); ok {
			e.info.Name = name
		} else if author, ok := strings.CutPrefix(line, "id author "); ok {
			e.info.Author = author
		} else if name, option, ok := parseOption(line); ok {
			e.info.Options[name] = option
		}
	}

	if err := e.setSpinOption(ctx, "Threads", e.cfg.perEngineThreads, 1); err != nil {
		return err
	}
	if err := e.setSpinOption(ctx, "Hash", e.cfg.perEngineHashMB, defaultHashMB); err != nil {
		return err
	}
	if err := e.setSpinOption(ctx, "MultiPV", 1, 1); err != nil {
		return err
	}
	if name, option := e.info.option("Ponder"); option.Type == "check" {
		if err := e.send(ctx, "setoption name "+name+" value false"); err != nil {
			return err
		}
	}
	if name, option := e.info.option("UCI_ShowWDL"); option.Type == "check" {
		if err := e.send(ctx, "setoption name "+name+" value "+strconv.FormatBool(e.cfg.showWDL)); err != nil {
			return err
		}
	}

	e.multiPV = 1

	return e.ready(ctx)
}

func (e *Engine) setSpinOption(ctx context.Context, name string, value, fallback int) error {
	advertised, option := e.info.option(name)
	if option.Type != "spin" {
		if value == fallback {
			return nil
		}
		return &OpError{Op: "set option", Err: fmt.Errorf("engine does not advertise %q", name)}
	}
	if value < option.Min || value > option.Max {
		return &OpError{Op: "set option", Err: fmt.Errorf("%s value %d is outside engine range [%d, %d]", name, value, option.Min, option.Max)}
	}
	return e.send(ctx, "setoption name "+advertised+" value "+strconv.Itoa(value))
}

func (e *Engine) ready(ctx context.Context) error {
	if err := e.send(ctx, "isready"); err != nil {
		return err
	}
	for {
		line, err := e.receive(ctx)
		if err != nil {
			return &OpError{Op: "wait readyok", Err: err}
		}
		if line == "readyok" {
			return nil
		}
	}
}

func (e *Engine) Evaluate(ctx context.Context, request EvalRequest) (EvalResult, error) {
	prepared, err := prepareSearch(request, e.cfg)
	if err != nil {
		return EvalResult{WorkerID: -1}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, e.cfg.jobTimeout)
	defer cancel()
	return e.evaluate(ctx, prepared)
}

func (e *Engine) evaluate(ctx context.Context, request searchRequest) (EvalResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	output := searchOutput{result: EvalResult{SideToMove: request.side, WorkerID: -1}}
	err := e.startSearch(ctx, request)
	if err == nil {
		err = e.collectSearch(ctx, &output)
		if err != nil && ctx.Err() != nil {
			// bestmove is the end-of-search marker, including after stop.
			if stopErr := e.stopSearch(&output); stopErr != nil {
				e.invalidate()
			}
			err = ctx.Err()
		}
	}
	output.result.Interrupted = err != nil && (ctx.Err() != nil ||
		(!e.Alive() && !errors.Is(err, ErrInvalidPosition)))
	return output.finish(), err
}

func (e *Engine) startSearch(ctx context.Context, request searchRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !e.Alive() {
		return ErrEngineStopped
	}

	changed := request.multiPV != e.multiPV
	if changed {
		if err := e.setSpinOption(ctx, "MultiPV", request.multiPV, 1); err != nil {
			return err
		}
		e.multiPV = request.multiPV
	}
	if request.hash == ResetGame {
		if err := e.send(ctx, "ucinewgame"); err != nil {
			return err
		}
	}
	if changed || request.hash == ResetGame {
		if err := e.ready(ctx); err != nil {
			// A late readyok could acknowledge a command from a later job.
			e.invalidate()
			return err
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	return e.send(ctx, request.position+"\n"+request.goCommand)
}

func (e *Engine) collectSearch(ctx context.Context, output *searchOutput) error {
	for {
		line, err := e.receive(ctx)
		if err != nil {
			return err
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "info":
			if diagnostic, ok := strings.CutPrefix(line, "info string CRITICAL ERROR: "); ok {
				e.invalidate()
				if strings.HasPrefix(diagnostic, "Command `position ") {
					return &OpError{Op: "set position", Err: fmt.Errorf("%w: %s", ErrInvalidPosition, diagnostic)}
				}
				return &OpError{Op: "search", Err: errors.New(diagnostic)}
			}
			output.update(parseInfoLine(fields))
		case "bestmove":
			bestMove, ponder, ok := parseBestMoveLine(fields)
			if !ok {
				e.invalidate()
				return &OpError{Op: "parse bestmove", Err: fmt.Errorf("invalid line: %s", line)}
			}
			output.result.BestMove, output.result.Ponder = bestMove, ponder
			return nil
		}
	}
}

func (e *Engine) stopSearch(output *searchOutput) error {
	drainCtx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	if err := e.send(drainCtx, "stop"); err != nil {
		return err
	}
	return e.collectSearch(drainCtx, output)
}

func (e *Engine) Alive() bool {
	return e.alive.Load()
}

func (e *Engine) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	var closeErr error
	e.closeOnce.Do(func() {
		_ = e.send(ctx, "quit")
		close(e.stopCh)

		select {
		case <-ctx.Done():
			if err := e.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				closeErr = &OpError{Op: "kill process", Err: err}
			}
			<-e.waitDone
		case <-e.waitDone:
		}

		e.alive.Store(false)
		_ = e.stdin.Close()
		_ = e.stdout.Close()
	})
	return closeErr
}

func (e *Engine) invalidate() {
	e.alive.Store(false)
	_ = e.cmd.Process.Kill()
}

func (e *Engine) send(ctx context.Context, command string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !e.Alive() {
		return ErrEngineStopped
	}
	// A stalled engine can block writes to the pipe.
	deadline, _ := ctx.Deadline()
	_ = e.stdin.SetWriteDeadline(deadline)
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = e.stdin.SetWriteDeadline(time.Now())
		close(done)
	})
	defer func() {
		if !stop() {
			<-done
		}
	}()
	if _, err := io.WriteString(e.stdin, command+"\n"); err != nil {
		e.invalidate()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &OpError{Op: "write command", Err: err}
	}
	return nil
}

func (e *Engine) receive(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case line, ok := <-e.lines:
		if ok {
			return line, nil
		}
		e.alive.Store(false)
		if e.readErr != nil {
			e.invalidate()
			return "", e.readErr
		}
		select {
		case <-e.waitDone:
			if e.waitErr != nil {
				return "", e.waitErr
			}
		default:
		}
		return "", ErrEngineStopped
	}
}

func (e *Engine) readLoop() {
	defer close(e.lines)
	scanner := bufio.NewScanner(e.stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		select {
		case <-e.stopCh:
			return
		case e.lines <- strings.TrimSpace(scanner.Text()):
		}
	}
	if err := scanner.Err(); err != nil {
		e.readErr = &OpError{Op: "read output", Err: err}
	}
}
