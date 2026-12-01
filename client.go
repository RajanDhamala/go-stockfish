package stockfish

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
)

type Client struct {
	cfg     validatedConfig
	info    EngineInfo
	workers []*worker
	jobs    chan *evalJob
	ready   chan int

	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.RWMutex
	closed    bool
	wg        sync.WaitGroup
	closeOnce sync.Once
}

type worker struct {
	id     int
	engine *Engine
	jobs   chan workerJob
}

type workerJob struct {
	job        *evalJob
	first, end int // Range of position indices assigned to this worker.
}

type evalJob struct {
	ctx       context.Context
	requests  []searchRequest
	preferred int
	parallel  bool
	results   []BatchResult
	done      chan struct{}
	claimed   atomic.Bool
	remaining atomic.Int64
}

func New(ctx context.Context, cfg Config) (*Client, error) {
	normalized, err := validateConfig(cfg)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	clientCtx, cancel := context.WithCancel(ctx)
	c := &Client{
		cfg:     normalized,
		workers: make([]*worker, 0, normalized.poolSize),
		jobs:    make(chan *evalJob, normalized.queueSize),
		ready:   make(chan int, normalized.poolSize),
		ctx:     clientCtx,
		cancel:  cancel,
	}

	for id := 0; id < normalized.poolSize; id++ {
		engineCtx, engineCancel := context.WithTimeout(clientCtx, normalized.startTimeout)
		engine, startErr := newEngine(engineCtx, normalized)
		engineCancel()
		if startErr != nil {
			cancel()
			for _, w := range c.workers {
				_ = closeEngine(w.engine, normalized.shutdownTimeout)
			}
			return nil, startErr
		}
		c.workers = append(c.workers, &worker{id: id, engine: engine, jobs: make(chan workerJob, 1)})
	}
	c.info = c.workers[0].engine.info

	c.wg.Add(len(c.workers) + 1)
	for _, w := range c.workers {
		go c.runWorker(w)
	}
	go c.dispatch()
	return c, nil
}

// EngineInfo returns a snapshot of the first worker's UCI handshake.
func (c *Client) EngineInfo() EngineInfo {
	return c.info.clone()
}

func (c *Client) Evaluate(ctx context.Context, request EvalRequest) (EvalResult, error) {
	return c.evaluate(ctx, request, -1)
}

// EvaluateOn prefers workerID and falls back to another idle worker if needed.
// Worker IDs range from zero to PoolSize-1.
func (c *Client) EvaluateOn(ctx context.Context, workerID int, request EvalRequest) (EvalResult, error) {
	if err := c.validateWorkerID(workerID); err != nil {
		return EvalResult{WorkerID: -1}, err
	}
	return c.evaluate(ctx, request, workerID)
}

func (c *Client) evaluate(ctx context.Context, request EvalRequest, preferred int) (EvalResult, error) {
	prepared, err := prepareSearch(request, c.cfg)
	if err != nil {
		return EvalResult{WorkerID: -1}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.jobTimeout)
	defer cancel()
	results, err := c.submit(ctx, []searchRequest{prepared}, preferred, false)
	if len(results) == 0 {
		return EvalResult{WorkerID: -1, Interrupted: ctx.Err() != nil}, err
	}
	return results[0].Result, results[0].Err
}

// EvaluateBatch returns per-position results in input order. A batch takes one
// queue slot. Each search has its own JobTimeout, and ctx covers the entire batch.
// The returned error reports submission or cancellation. Individual search
// errors appear in BatchResult.Err and the other positions still run.
func (c *Client) EvaluateBatch(ctx context.Context, requests []EvalRequest, options BatchOptions) ([]BatchResult, error) {
	preferred := -1
	if options.PreferredWorker != nil {
		preferred = *options.PreferredWorker
		if err := c.validateWorkerID(preferred); err != nil {
			return nil, err
		}
	}
	prepared := make([]searchRequest, len(requests))
	for i, request := range requests {
		search, err := prepareSearch(request, c.cfg)
		if err != nil {
			return nil, fmt.Errorf("batch position %d: %w", i, err)
		}
		prepared[i] = search
	}
	if len(prepared) == 0 {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return c.submit(ctx, prepared, preferred, !options.SameWorker)
}

func (c *Client) validateWorkerID(id int) error {
	if id < 0 || id >= len(c.workers) {
		return fmt.Errorf("invalid worker ID %d (want 0 through %d)", id, len(c.workers)-1)
	}
	return nil
}

func (c *Client) submit(ctx context.Context, requests []searchRequest, preferred int, parallel bool) ([]BatchResult, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopClientCancel := context.AfterFunc(c.ctx, cancel)
	defer stopClientCancel()
	job := &evalJob{
		ctx: ctx, requests: requests, preferred: preferred, parallel: parallel,
		results: make([]BatchResult, len(requests)), done: make(chan struct{}),
	}
	job.remaining.Store(int64(len(requests)))

	c.mu.RLock()
	if c.closed || c.ctx.Err() != nil {
		c.mu.RUnlock()
		return nil, ErrClientClosed
	}
	if err := ctx.Err(); err != nil {
		c.mu.RUnlock()
		return nil, err
	}
	select {
	case c.jobs <- job:
		c.mu.RUnlock()
	default:
		c.mu.RUnlock()
		return nil, ErrQueueFull
	}

	select {
	case <-job.done:
	case <-c.ctx.Done():
		return nil, ErrClientClosed
	case <-ctx.Done():
		if c.ctx.Err() != nil {
			return nil, ErrClientClosed
		}
		if !job.claimed.Swap(true) {
			return nil, ctx.Err()
		}
		// Let the assigned workers drain bestmove and publish partial results.
		select {
		case <-job.done:
		case <-c.ctx.Done():
			return nil, ErrClientClosed
		}
	}
	if c.ctx.Err() != nil && ctx.Err() != nil {
		return nil, ErrClientClosed
	}
	return job.results, ctx.Err()
}

func (c *Client) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	var closeErr error
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.cancel()
		close(c.jobs)
		c.mu.Unlock()
		for range c.jobs {
			// Release queued batch data after shutdown.
		}

		done := make(chan struct{})
		go func() {
			c.wg.Wait()
			close(done)
		}()

		select {
		case <-done:
		case <-ctx.Done():
			closeErr = ctx.Err()
		}
	})
	return closeErr
}

// dispatch is the sole owner of worker availability. A distributed batch can
// have one position in flight per worker while its remaining positions wait here.
func (c *Client) dispatch() {
	defer c.wg.Done()
	idle := make([]int, len(c.workers))
	for id := range idle {
		idle[id] = id
	}
	var pending *evalJob
	next := 0
	for c.ctx.Err() == nil {
		if pending != nil {
			if err := pending.ctx.Err(); err != nil {
				pending.skip(next, len(pending.requests), err)
				pending.finish(len(pending.requests) - next)
				pending = nil
				continue
			}
			// Include workers that became idle while accepting this job.
			for len(c.ready) > 0 {
				idle = append(idle, <-c.ready)
			}
			if len(idle) > 0 {
				i := max(0, slices.Index(idle, pending.preferred))
				id := idle[i]
				idle = slices.Delete(idle, i, i+1)
				end := len(pending.requests)
				if pending.parallel {
					end = next + 1
				}
				c.workers[id].jobs <- workerJob{job: pending, first: next, end: end}
				next = end
				if next == len(pending.requests) {
					pending = nil
				}
				continue
			}
		}

		var jobs <-chan *evalJob
		var canceled <-chan struct{}
		if pending != nil {
			canceled = pending.ctx.Done()
		} else if len(idle) > 0 {
			jobs = c.jobs
		}
		select {
		case <-c.ctx.Done():
			return
		case <-canceled:
		case id := <-c.ready:
			idle = append(idle, id)
		case job, ok := <-jobs:
			if !ok {
				return
			}
			if !job.claimed.Swap(true) {
				pending, next = job, 0
			}
		}
	}
}

func (c *Client) runWorker(w *worker) {
	defer c.wg.Done()
	defer func() { _ = closeEngine(w.engine, c.cfg.shutdownTimeout) }()
	for {
		select {
		case <-c.ctx.Done():
			return
		case work := <-w.jobs:
			job := work.job
			for i := work.first; i < work.end; i++ {
				if err := job.ctx.Err(); err != nil {
					job.skip(i, work.end, err)
					break
				}
				ctx, cancel := context.WithTimeout(job.ctx, c.cfg.jobTimeout)
				result, err := c.evaluateWorker(ctx, w, job.requests[i])
				cancel()
				job.results[i] = BatchResult{Result: result, Err: err}
			}
			c.ready <- w.id
			job.finish(work.end - work.first)
		}
	}
}

func (job *evalJob) skip(first, end int, err error) {
	for i := first; i < end; i++ {
		job.results[i] = BatchResult{Result: EvalResult{WorkerID: -1, Interrupted: true}, Err: err}
	}
}

func (job *evalJob) finish(count int) {
	if job.remaining.Add(-int64(count)) == 0 {
		close(job.done)
	}
}

func (c *Client) evaluateWorker(ctx context.Context, w *worker, request searchRequest) (EvalResult, error) {
	result, err := w.engine.evaluate(ctx, request)
	if err != nil && ctx.Err() == nil && !w.engine.Alive() && !errors.Is(err, ErrInvalidPosition) {
		_ = closeEngine(w.engine, c.cfg.shutdownTimeout)
		restarted, restartErr := c.startEngineWithRetries(ctx)
		if restartErr != nil {
			err = fmt.Errorf("%w: %v", err, restartErr)
		} else {
			w.engine = restarted
			result, err = restarted.evaluate(ctx, request)
		}
	}
	if err != nil && ctx.Err() != nil {
		result.Interrupted = true
		err = ctx.Err()
	}
	result.WorkerID = w.id
	return result, err
}

func (c *Client) startEngineWithRetries(ctx context.Context) (*Engine, error) {
	var lastErr error
	for attempt := 0; attempt <= c.cfg.maxRestarts; attempt++ {
		if c.ctx.Err() != nil {
			return nil, ErrClientClosed
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		startCtx, startCancel := context.WithTimeout(ctx, c.cfg.startTimeout)
		engine, err := newEngine(startCtx, c.cfg)
		startCancel()
		if err == nil {
			return engine, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("engine restart failed after %d attempts: %w", c.cfg.maxRestarts+1, lastErr)
}
