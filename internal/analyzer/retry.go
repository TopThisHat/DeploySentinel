package analyzer

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"strings"
	"time"
)

// RetryConfig controls the exponential-backoff-with-jitter retry loop around
// transient Claude API failures. Zero values mean "use defaults".
type RetryConfig struct {
	MaxAttempts   int           // total attempts including the first (default 3)
	InitialDelay  time.Duration // delay before the first retry   (default 500ms)
	MaxDelay      time.Duration // cap on a single delay          (default 8s)
	JitterPercent int           // percent jitter applied to each delay (default 20)
}

func (r *RetryConfig) normalize() {
	if r.MaxAttempts <= 0 {
		r.MaxAttempts = 3
	}
	if r.InitialDelay <= 0 {
		r.InitialDelay = 500 * time.Millisecond
	}
	if r.MaxDelay <= 0 {
		r.MaxDelay = 8 * time.Second
	}
	if r.JitterPercent <= 0 {
		r.JitterPercent = 20
	}
}

// retry runs fn with exponential-backoff-with-jitter retries on transient
// errors. Non-retryable errors (auth failures, 4xx except 408/429) return
// immediately. ctx cancellation aborts the loop.
func retry(ctx context.Context, cfg RetryConfig, fn func() error) error {
	cfg.normalize()

	delay := cfg.InitialDelay
	var lastErr error
	for attempt := 1; attempt <= cfg.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		err := fn()
		if err == nil {
			return nil
		}

		lastErr = err
		if !IsRetryable(err) || attempt == cfg.MaxAttempts {
			return err
		}

		slog.Debug("retrying claude call", "attempt", attempt, "error", err, "delay", delay)

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(jittered(delay, cfg.JitterPercent)):
		}

		delay *= 2
		if delay > cfg.MaxDelay {
			delay = cfg.MaxDelay
		}
	}
	return lastErr
}

// jittered returns d ± jitterPercent% to avoid thundering herd.
func jittered(d time.Duration, jitterPercent int) time.Duration {
	if jitterPercent <= 0 {
		return d
	}
	delta := float64(d) * float64(jitterPercent) / 100.0
	// rand.Float64() in [0,1); map to [-delta, +delta).
	// math/rand is appropriate here: jitter is not security-sensitive.
	offset := (rand.Float64()*2 - 1) * delta //nolint:gosec // jitter, not crypto
	out := time.Duration(float64(d) + offset)
	if out < 0 {
		out = 0
	}
	return out
}

// IsRetryable reports whether an error represents a transient Claude API
// condition worth retrying: network errors, timeouts, 408, 429, and 5xx.
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}

	// Context cancellation / deadline is terminal — caller set the budget.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}

	// net.Error timeouts and temporary failures.
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return true
		}
	}

	// The Anthropic SDK surfaces HTTP errors as structured errors whose
	// string form includes the status code. We match on substrings to stay
	// loosely coupled to the SDK's error type hierarchy.
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "408"), // request timeout
		strings.Contains(msg, "429"),        // rate limit
		strings.Contains(msg, "500"),        // internal
		strings.Contains(msg, "502"),        // bad gateway
		strings.Contains(msg, "503"),        // unavailable
		strings.Contains(msg, "504"),        // gateway timeout
		strings.Contains(msg, "overloaded"), // explicit overload signal
		strings.Contains(msg, "connection reset"),
		strings.Contains(msg, "connection refused"),
		strings.Contains(msg, "eof"),
		strings.Contains(msg, "timeout"):
		return true
	}
	return false
}
