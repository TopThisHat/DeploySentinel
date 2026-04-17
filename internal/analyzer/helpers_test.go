package analyzer

import (
	"strings"
	"testing"
	"time"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestBuildPromptForDryRun_MatchesInternalBuilder(t *testing.T) {
	state := &model.ClusterState{
		TargetKind: "Deployment",
		TargetName: "my-app",
		Namespace:  "default",
	}
	got := BuildPromptForDryRun(state, "")
	if !strings.Contains(got, "Deployment") {
		t.Errorf("dry-run prompt should include target info, got:\n%s", got)
	}
	if got != buildDiagnosticPrompt(state, "") {
		t.Error("BuildPromptForDryRun must be a thin wrapper around buildDiagnosticPrompt")
	}
}

func TestClaudeAnalyzer_NewAndWithRetry(t *testing.T) {
	a := NewClaudeAnalyzer("key", "")
	if a == nil || a.client == nil {
		t.Fatal("NewClaudeAnalyzer returned nil or missing client")
	}
	if a.model == "" {
		t.Error("NewClaudeAnalyzer should set a default model when passed empty string")
	}

	custom := RetryConfig{MaxAttempts: 5, InitialDelay: 10 * time.Millisecond}
	a2 := a.WithRetry(custom)
	if a2.retry.MaxAttempts != 5 || a2.retry.InitialDelay != 10*time.Millisecond {
		t.Errorf("WithRetry did not apply config: %+v", a2.retry)
	}

	// Explicit model flows through as-is.
	if NewClaudeAnalyzer("k", "claude-opus-4-20250514").model != "claude-opus-4-20250514" {
		t.Error("explicit model should not be overridden by default")
	}
}
