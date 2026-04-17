package renderer

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestJSONRenderer_SchemaAndFields(t *testing.T) {
	d := &model.Diagnosis{
		RootCause: "OOMKilled",
		Severity:  model.SeverityCritical,
		EvidenceChain: []string{
			"Container hit memory limit",
			"Pod restarted 5 times",
		},
		RemediationSteps: []model.RemediationStep{
			{Description: "Increase memory", Command: "kubectl set resources deploy/app -c=app --limits=memory=512Mi"},
			{Description: "Profile app", Command: ""},
		},
		Prevention:     []string{"Add memory headroom"},
		PatternMatches: []string{"CrashLoopBackOff due to OOM Kill"},
	}
	target := Target{Kind: "Deployment", Name: "my-app", Namespace: "prod"}

	var buf bytes.Buffer
	if err := NewJSON(&buf).Render(target, d, RenderOptions{}); err != nil {
		t.Fatalf("Render: %v", err)
	}

	// Must be parseable back.
	var out map[string]any
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("output is not valid JSON: %v\noutput: %s", err, buf.String())
	}

	if out["schema_version"] != SchemaVersion {
		t.Errorf("schema_version = %v, want %q", out["schema_version"], SchemaVersion)
	}
	if tgt, ok := out["target"].(map[string]any); !ok || tgt["kind"] != "Deployment" || tgt["name"] != "my-app" || tgt["namespace"] != "prod" {
		t.Errorf("target = %v, want {Deployment, my-app, prod}", out["target"])
	}

	diag, ok := out["diagnosis"].(map[string]any)
	if !ok {
		t.Fatalf("diagnosis missing/not an object: %v", out["diagnosis"])
	}
	if diag["severity"] != "critical" {
		t.Errorf("severity = %v, want critical", diag["severity"])
	}
	if diag["root_cause"] != "OOMKilled" {
		t.Errorf("root_cause = %v, want OOMKilled", diag["root_cause"])
	}

	steps, ok := diag["remediation_steps"].([]any)
	if !ok || len(steps) != 2 {
		t.Fatalf("remediation_steps = %v, want 2 entries", diag["remediation_steps"])
	}
	// First step has a command, second doesn't (omitempty).
	step1, _ := steps[0].(map[string]any)
	if _, has := step1["command"]; !has {
		t.Error("step with command should include the command field")
	}
	step2, _ := steps[1].(map[string]any)
	if _, has := step2["command"]; has {
		t.Error("step without command should omit the command field (omitempty)")
	}

	// Partial defaults to false and is omitempty → must not appear.
	if _, has := out["partial"]; has {
		t.Error("partial=false should be omitted via omitempty")
	}
}

func TestJSONRenderer_EmptySlicesAreArraysNotNull(t *testing.T) {
	d := &model.Diagnosis{
		RootCause: "Mystery",
		Severity:  model.SeverityLow,
		// deliberately nil slices
	}
	var buf bytes.Buffer
	if err := NewJSON(&buf).Render(Target{Kind: "Pod", Name: "p", Namespace: "ns"}, d, RenderOptions{}); err != nil {
		t.Fatalf("Render: %v", err)
	}

	s := buf.String()
	// JSON consumers should see [] not null — easier to parse.
	for _, field := range []string{`"evidence_chain": []`, `"prevention": []`, `"pattern_matches": []`, `"remediation_steps": []`} {
		if !strings.Contains(s, field) {
			t.Errorf("expected %s in output, got:\n%s", field, s)
		}
	}
}

func TestJSONRenderer_PartialFlag(t *testing.T) {
	d := &model.Diagnosis{RootCause: "x", Severity: model.SeverityMedium}
	var buf bytes.Buffer
	if err := NewJSON(&buf).Render(Target{Kind: "Pod", Name: "p", Namespace: "n"}, d, RenderOptions{Partial: true}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(buf.String(), `"partial": true`) {
		t.Errorf("expected partial=true in output:\n%s", buf.String())
	}
}

func TestJSONRenderer_NilDiagnosis(t *testing.T) {
	var buf bytes.Buffer
	if err := NewJSON(&buf).Render(Target{}, nil, RenderOptions{}); err == nil {
		t.Error("expected error for nil diagnosis")
	}
}

func TestJSONRenderer_PatternMatchesFromOptions(t *testing.T) {
	d := &model.Diagnosis{
		RootCause: "OOMKilled",
		Severity:  model.SeverityHigh,
		// NOTE: legacy name-only list left intentionally populated to confirm
		// it is ignored when detailed matches are supplied via options.
		PatternMatches: []string{"legacy-should-be-overridden"},
	}
	opts := RenderOptions{
		PatternMatches: []PatternMatch{
			{ID: "crashloopbackoff-oom", Name: "CrashLoopBackOff due to OOM Kill", Severity: "high", Confidence: "high", Score: 1.0, Category: "resource-limits"},
			{ID: "liveness-probe-restart", Name: "Container restarting due to liveness probe failure", Severity: "high", Confidence: "medium", Score: 0.66},
		},
	}
	var buf bytes.Buffer
	if err := NewJSON(&buf).Render(Target{Kind: "Pod", Name: "p", Namespace: "n"}, d, opts); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(buf.String(), `"confidence": "high"`) {
		t.Errorf("expected confidence surfaced in JSON:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "legacy-should-be-overridden") {
		t.Errorf("detailed matches should override legacy list:\n%s", buf.String())
	}
}

func TestJSONRenderer_LegacyFallback(t *testing.T) {
	d := &model.Diagnosis{
		RootCause:      "whatever",
		Severity:       model.SeverityLow,
		PatternMatches: []string{"pattern-a", "pattern-b"},
	}
	var buf bytes.Buffer
	if err := NewJSON(&buf).Render(Target{}, d, RenderOptions{}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, want := range []string{"pattern-a", "pattern-b"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("legacy fallback should surface pattern name %q", want)
		}
	}
}
