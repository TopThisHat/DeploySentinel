package analyzer

import (
	"testing"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestParseSeverity(t *testing.T) {
	tests := []struct {
		input string
		want  model.Severity
	}{
		{"critical", model.SeverityCritical},
		{"high", model.SeverityHigh},
		{"medium", model.SeverityMedium},
		{"low", model.SeverityLow},
		{"unknown", model.SeverityMedium},
		{"", model.SeverityMedium},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := parseSeverity(tt.input)
			if got != tt.want {
				t.Errorf("parseSeverity(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestNewClaudeAnalyzer(t *testing.T) {
	a := NewClaudeAnalyzer("test-key", "")
	if a.model != "claude-sonnet-4-20250514" {
		t.Errorf("default model = %q, want claude-sonnet-4-20250514", a.model)
	}

	a = NewClaudeAnalyzer("test-key", "claude-haiku-4-5-20251001")
	if a.model != "claude-haiku-4-5-20251001" {
		t.Errorf("custom model = %q, want claude-haiku-4-5-20251001", a.model)
	}
}
