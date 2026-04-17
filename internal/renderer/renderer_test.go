package renderer

import (
	"bytes"
	"strings"
	"testing"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestTerminalRenderer_RendersAllSections(t *testing.T) {
	d := &model.Diagnosis{
		RootCause:     "Container OOMKilled repeatedly",
		Severity:      model.SeverityCritical,
		EvidenceChain: []string{"Container exceeded memory limit", "Pod restarted 5 times"},
		RemediationSteps: []model.RemediationStep{
			{Description: "Increase memory limit", Command: "kubectl set resources ..."},
			{Description: "Profile memory usage"},
		},
		Prevention:     []string{"Set proactive memory alerts"},
		PatternMatches: []string{"CrashLoopBackOff due to OOM Kill"},
	}

	var buf bytes.Buffer
	NewTo(&buf).Render(d)
	out := buf.String()

	for _, want := range []string{
		"DeploySentinel Diagnosis",
		"Root Cause",
		"Container OOMKilled repeatedly",
		"Severity:",
		"critical",
		"Evidence Chain",
		"1.",
		"Container exceeded memory limit",
		"Remediation Steps",
		"Increase memory limit",
		"$ kubectl set resources ...",
		"Profile memory usage",
		"Prevention",
		"Set proactive memory alerts",
		"Matched patterns:",
		"CrashLoopBackOff due to OOM Kill",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("terminal output missing %q.\nFull output:\n%s", want, out)
		}
	}
}

func TestTerminalRenderer_MinimalDiagnosis(t *testing.T) {
	d := &model.Diagnosis{
		RootCause: "Mystery issue",
		Severity:  model.SeverityLow,
	}
	var buf bytes.Buffer
	NewTo(&buf).Render(d)

	out := buf.String()
	if !strings.Contains(out, "Mystery issue") {
		t.Errorf("missing root cause: %s", out)
	}
	// Optional sections should be absent.
	for _, bad := range []string{"Evidence Chain", "Remediation Steps", "Prevention", "Matched patterns:"} {
		if strings.Contains(out, bad) {
			t.Errorf("unexpected section %q for minimal diagnosis", bad)
		}
	}
}

func TestTerminalRenderer_NilDiagnosis(t *testing.T) {
	var buf bytes.Buffer
	NewTo(&buf).Render(nil) // must not panic
	if buf.Len() != 0 {
		t.Errorf("expected empty output for nil diagnosis, got %q", buf.String())
	}
}

func TestTerminalRenderer_SeverityFallback(t *testing.T) {
	d := &model.Diagnosis{
		RootCause: "x",
		Severity:  model.Severity("weird"),
	}
	var buf bytes.Buffer
	NewTo(&buf).Render(d) // must not panic / must render
	if !strings.Contains(buf.String(), "weird") {
		t.Errorf("expected unknown severity still rendered: %s", buf.String())
	}
}

func TestNewReturnsStdoutRenderer(t *testing.T) {
	// Smoke test: New() must return a usable renderer. We don't assert on
	// content here since it would write to the process stdout during tests.
	r := New()
	if r == nil || r.out == nil {
		t.Error("New() returned renderer with nil writer")
	}
}
