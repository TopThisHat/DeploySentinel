package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/deploysentinel/deploysentinel/internal/knowledge"
	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestRenderDiagnosis_JSON(t *testing.T) {
	state := &model.ClusterState{
		TargetKind: "Deployment", TargetName: "my-app", Namespace: "prod", Partial: true,
	}
	d := &model.Diagnosis{
		RootCause: "OOMKilled",
		Severity:  model.SeverityCritical,
	}
	matches := []knowledge.Match{
		{
			Pattern: knowledge.Pattern{
				ID: "crashloopbackoff-oom", Name: "CLB OOM",
				Category: "resource-limits", Severity: "high",
			},
			Score:      1.0,
			Confidence: knowledge.ConfidenceHigh,
		},
	}

	var buf bytes.Buffer
	if err := renderDiagnosis(&buf, "json", state, d, matches); err != nil {
		t.Fatalf("renderDiagnosis: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, buf.String())
	}
	if out["schema_version"] != "1" {
		t.Errorf("schema_version = %v, want \"1\"", out["schema_version"])
	}
	if out["partial"] != true {
		t.Errorf("partial = %v, want true", out["partial"])
	}
	// Detailed matches should be surfaced with confidence.
	diag, _ := out["diagnosis"].(map[string]any)
	pms, _ := diag["pattern_matches"].([]any)
	if len(pms) != 1 {
		t.Fatalf("pattern_matches = %v, want 1 entry", pms)
	}
	pm, _ := pms[0].(map[string]any)
	if pm["confidence"] != "high" {
		t.Errorf("confidence = %v, want high", pm["confidence"])
	}
	if pm["category"] != "resource-limits" {
		t.Errorf("category = %v, want resource-limits", pm["category"])
	}
}

func TestRenderDiagnosis_Terminal(t *testing.T) {
	state := &model.ClusterState{TargetKind: "Pod", TargetName: "p", Namespace: "n"}
	d := &model.Diagnosis{
		RootCause: "Crashing",
		Severity:  model.SeverityHigh,
	}
	var buf bytes.Buffer
	if err := renderDiagnosis(&buf, "terminal", state, d, nil); err != nil {
		t.Fatalf("renderDiagnosis: %v", err)
	}
	if !strings.Contains(buf.String(), "Crashing") {
		t.Errorf("terminal output missing root cause:\n%s", buf.String())
	}
}

func TestRenderDiagnosis_DefaultsToTerminal(t *testing.T) {
	// Unknown format should fall back to terminal rendering, not error.
	state := &model.ClusterState{TargetKind: "Pod", TargetName: "p", Namespace: "n"}
	d := &model.Diagnosis{RootCause: "x", Severity: model.SeverityLow}
	var buf bytes.Buffer
	if err := renderDiagnosis(&buf, "yaml" /*not supported*/, state, d, nil); err != nil {
		t.Fatalf("renderDiagnosis: %v", err)
	}
	if !strings.Contains(buf.String(), "DeploySentinel Diagnosis") {
		t.Errorf("unknown format should fall back to terminal renderer:\n%s", buf.String())
	}
}

func TestToRendererMatches(t *testing.T) {
	t.Run("empty returns nil", func(t *testing.T) {
		if got := toRendererMatches(nil); got != nil {
			t.Errorf("nil input should yield nil, got %v", got)
		}
	})

	t.Run("preserves ordering + confidence", func(t *testing.T) {
		in := []knowledge.Match{
			{
				Pattern:    knowledge.Pattern{ID: "a", Name: "A", Severity: "high", Category: "cat-a"},
				Score:      0.8,
				Confidence: knowledge.ConfidenceHigh,
			},
			{
				Pattern:    knowledge.Pattern{ID: "b", Name: "B", Severity: "medium"},
				Score:      0.5,
				Confidence: knowledge.ConfidenceMedium,
			},
		}
		out := toRendererMatches(in)
		if len(out) != 2 {
			t.Fatalf("len = %d, want 2", len(out))
		}
		if out[0].ID != "a" || out[0].Confidence != "high" || out[0].Category != "cat-a" {
			t.Errorf("first entry incorrect: %+v", out[0])
		}
		if out[1].ID != "b" || out[1].Confidence != "medium" {
			t.Errorf("second entry incorrect: %+v", out[1])
		}
	})
}

func TestCLIError_WrapsWithExecExit(t *testing.T) {
	base := assertError("boom")
	wrapped := cliError(base)
	ee, ok := wrapped.(*exitError)
	if !ok {
		t.Fatalf("cliError did not return *exitError: %T", wrapped)
	}
	if ee.code != ExitExecErr {
		t.Errorf("code = %d, want %d", ee.code, ExitExecErr)
	}
	if !strings.Contains(ee.Error(), "boom") {
		t.Errorf("wrapped error lost inner message: %q", ee.Error())
	}
}

// assertError is a tiny helper that returns an error with the given string.
// Kept local so the test file doesn't depend on errors.New (readability only).
func assertError(s string) error {
	return &testErr{msg: s}
}

type testErr struct{ msg string }

func (e *testErr) Error() string { return e.msg }
