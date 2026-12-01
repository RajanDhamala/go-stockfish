package stockfish

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const (
	defaultQueueMultiplier = 4
	defaultHashMB          = 16
	defaultMaxMultiPV      = 5
	maxAllowedMultiPV      = 256
	defaultJobTimeout      = 10 * time.Second
	defaultStartTimeout    = 5 * time.Second
	defaultShutdownTimeout = 5 * time.Second
	defaultMaxRestarts     = 1
)

type validatedConfig struct {
	binaryPath       string
	poolSize         int
	queueSize        int
	perEngineThreads int
	perEngineHashMB  int
	maxMultiPV       int
	jobTimeout       time.Duration
	startTimeout     time.Duration
	shutdownTimeout  time.Duration
	maxRestarts      int
	showWDL          bool
	hashPolicy       HashPolicy
}

func validateConfig(cfg Config) (validatedConfig, error) {
	cpuCount := runtime.NumCPU()
	if cpuCount < 1 {
		cpuCount = 1
	}

	poolSize := cfg.PoolSize
	if poolSize <= 0 {
		poolSize = 1
	}
	if poolSize < 1 {
		return validatedConfig{}, fmt.Errorf("pool size must be >= 1")
	}
	if !cfg.AllowUnsafeCPUOvercommit && poolSize > cpuCount {
		return validatedConfig{}, fmt.Errorf("pool size %d exceeds CPU count %d", poolSize, cpuCount)
	}

	perEngineThreads := cfg.PerEngineThreads
	if perEngineThreads <= 0 {
		perEngineThreads = 1
	}
	if perEngineThreads < 1 {
		return validatedConfig{}, fmt.Errorf("per-engine threads must be >= 1")
	}
	if !cfg.AllowUnsafeCPUOvercommit && perEngineThreads > cpuCount/poolSize {
		return validatedConfig{}, fmt.Errorf("%d engines with %d threads each exceed CPU count %d", poolSize, perEngineThreads, cpuCount)
	}

	queueSize := cfg.QueueSize
	if queueSize <= 0 {
		queueSize = poolSize * defaultQueueMultiplier
	}
	if queueSize < 1 {
		return validatedConfig{}, fmt.Errorf("queue size must be >= 1")
	}

	perEngineHashMB := cfg.PerEngineHashMB
	if cfg.TotalHashMB > 0 {
		perEngineHashMB = cfg.TotalHashMB / poolSize
	}
	if perEngineHashMB <= 0 {
		perEngineHashMB = defaultHashMB
	}
	if perEngineHashMB < 1 {
		return validatedConfig{}, fmt.Errorf("per-engine hash must be >= 1 MB")
	}

	maxRestarts := cfg.MaxRestarts
	if maxRestarts < 0 {
		return validatedConfig{}, fmt.Errorf("max restarts must be >= 0")
	}
	if maxRestarts == 0 {
		maxRestarts = defaultMaxRestarts
	}

	maxMultiPV := cfg.MaxMultiPV
	if maxMultiPV < 0 {
		return validatedConfig{}, fmt.Errorf("max multipv must be >= 0")
	}
	if maxMultiPV == 0 {
		maxMultiPV = defaultMaxMultiPV
	}
	if maxMultiPV > maxAllowedMultiPV {
		return validatedConfig{}, fmt.Errorf("max multipv must be <= %d", maxAllowedMultiPV)
	}

	jobTimeout := cfg.JobTimeout
	if jobTimeout <= 0 {
		jobTimeout = defaultJobTimeout
	}

	startTimeout := cfg.StartTimeout
	if startTimeout <= 0 {
		startTimeout = defaultStartTimeout
	}

	shutdownTimeout := cfg.ShutdownTimeout
	if shutdownTimeout <= 0 {
		shutdownTimeout = defaultShutdownTimeout
	}

	binaryPath, err := resolveBinaryPath(cfg.BinaryPath)
	if err != nil {
		return validatedConfig{}, err
	}
	hashPolicy := cfg.HashPolicy
	if hashPolicy == DefaultHashPolicy {
		hashPolicy = ReuseHash
	}
	if hashPolicy > ResetGame {
		return validatedConfig{}, fmt.Errorf("invalid hash policy %d", hashPolicy)
	}

	return validatedConfig{
		binaryPath:       binaryPath,
		poolSize:         poolSize,
		queueSize:        queueSize,
		perEngineThreads: perEngineThreads,
		perEngineHashMB:  perEngineHashMB,
		maxMultiPV:       maxMultiPV,
		jobTimeout:       jobTimeout,
		startTimeout:     startTimeout,
		shutdownTimeout:  shutdownTimeout,
		maxRestarts:      maxRestarts,
		showWDL:          cfg.ShowWDL,
		hashPolicy:       hashPolicy,
	}, nil
}

func resolveBinaryPath(configuredPath string) (string, error) {
	trimmed := strings.TrimSpace(configuredPath)
	if trimmed == "" {
		trimmed = "stockfish"
	}
	path, err := exec.LookPath(trimmed)
	if err != nil {
		return "", &OpError{Op: "find executable", Err: err}
	}
	return path, nil
}

func closeEngine(engine *Engine, timeout time.Duration) error {
	if engine == nil {
		return nil
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), timeout)
	defer closeCancel()
	return engine.Close(closeCtx)
}
