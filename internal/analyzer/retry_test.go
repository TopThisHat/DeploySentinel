package analyzer

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestIsRetryable(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"context canceled", context.Canceled, false},
		{"context deadline exceeded", context.DeadlineExceeded, false},
		{"429 rate limit", errors.New("received status 429: rate limit exceeded"), true},
		{"500 internal error", errors.New("status code 500: internal server error"), true},
		{"502 bad gateway", errors.New("502 Bad Gateway"), true},
		{"503 unavailable", errors.New("503 service unavailable"), true},
		{"504 gateway timeout", errors.New("504 gateway timeout"), true},
		{"408 request timeout", errors.New("408 request timeout"), true},
		{"overloaded signal", errors.New("overloaded_error: service overloaded"), true},
		{"connection reset", errors.New("read tcp: connection reset by peer"), true},
		{"connection refused", errors.New("dial tcp: connection refused"), true},
		{"eof", errors.New("unexpected EOF"), true},
		{"generic timeout", errors.New("request timeout after 30s"), true},
		{"400 bad request", errors.New("400 bad request: invalid params"), false},
		{"401 unauthorized", errors.New("401 unauthorized: bad api key"), false},
		{"403 forbidden", errors.New("403 forbidden"), false},
		{"404 not found", errors.New("404 not found"), false},
		{"unrelated error", errors.New("parsing error: not json"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsRetryable(tt.err)
			if got != tt.want {
				t.Errorf("IsRetryable(%q) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestRetry_SucceedsFirstAttempt(t *testing.T) {
	calls := 0
	err := retry(context.Background(), RetryConfig{MaxAttempts: 3, InitialDelay: time.Millisecond}, func() error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestRetry_RetriesTransientThenSucceeds(t *testing.T) {
	calls := 0
	err := retry(context.Background(), RetryConfig{MaxAttempts: 3, InitialDelay: time.Millisecond, MaxDelay: time.Millisecond}, func() error {
		calls++
		if calls < 3 {
			return errors.New("503 service unavailable")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected success after retries, got %v", err)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
}

func TestRetry_DoesNotRetryNonRetryable(t *testing.T) {
	calls := 0
	target := errors.New("401 unauthorized")
	err := retry(context.Background(), RetryConfig{MaxAttempts: 3, InitialDelay: time.Millisecond}, func() error {
		calls++
		return target
	})
	if !errors.Is(err, target) {
		t.Errorf("err = %v, want %v", err, target)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1 (no retry on non-retryable)", calls)
	}
}

func TestRetry_ExhaustsAttempts(t *testing.T) {
	calls := 0
	target := errors.New("503 service unavailable")
	err := retry(context.Background(), RetryConfig{MaxAttempts: 3, InitialDelay: time.Millisecond, MaxDelay: time.Millisecond}, func() error {
		calls++
		return target
	})
	if !errors.Is(err, target) {
		t.Errorf("err = %v, want %v", err, target)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3 (exhausted)", calls)
	}
}

func TestRetry_RespectsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0

	// Cancel during the first sleep.
	go func() {
		time.Sleep(5 * time.Millisecond)
		cancel()
	}()

	err := retry(ctx, RetryConfig{MaxAttempts: 5, InitialDelay: 50 * time.Millisecond, MaxDelay: time.Second}, func() error {
		calls++
		return errors.New("503 service unavailable")
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	// Should have tried once, then aborted during backoff.
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestIsClaudeUnavailable(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"direct", &ClaudeUnavailableError{Err: errors.New("boom")}, true},
		{"wrapped", fmt.Errorf("analysis failed: %w", &ClaudeUnavailableError{Err: errors.New("x")}), true},
		{"unrelated", errors.New("random"), false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsClaudeUnavailable(tt.err); got != tt.want {
				t.Errorf("IsClaudeUnavailable = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClaudeUnavailableError_Unwrap(t *testing.T) {
	inner := errors.New("503 service unavailable")
	wrapped := &ClaudeUnavailableError{Err: inner}
	if !errors.Is(wrapped, inner) {
		t.Errorf("errors.Is wrapped, inner = false, want true")
	}
	if wrapped.Error() == "" {
		t.Error("Error() should be non-empty")
	}
}
