package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/deploysentinel/deploysentinel/internal/analyzer"
	"github.com/deploysentinel/deploysentinel/internal/knowledge"
	"github.com/deploysentinel/deploysentinel/internal/model"
	"github.com/deploysentinel/deploysentinel/internal/redactor"
)

// ---------------------------------------------------------------------------
// Fakes
// ---------------------------------------------------------------------------

type fakeCollector struct {
	state *model.ClusterState
	err   error
	// track which dispatch path was used
	lastKind string
}

func (f *fakeCollector) CollectDeployment(_ context.Context, _, _ string) (*model.ClusterState, error) {
	f.lastKind = "deployment"
	return f.state, f.err
}

func (f *fakeCollector) CollectPod(_ context.Context, _, _ string) (*model.ClusterState, error) {
	f.lastKind = "pod"
	return f.state, f.err
}

type fakeAnalyzer struct {
	result     *model.Diagnosis
	err        error
	calls      int
	lastPrompt string
}

func (f *fakeAnalyzer) Diagnose(_ context.Context, _ *model.ClusterState, ctxStr string) (*model.Diagnosis, error) {
	f.calls++
	f.lastPrompt = ctxStr
	return f.result, f.err
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestRunDiagnoseCore_HappyPath_TerminalFormat(t *testing.T) {
	state := &model.ClusterState{TargetKind: "Deployment", TargetName: "my-app", Namespace: "prod"}
	fc := &fakeCollector{state: state}
	fa := &fakeAnalyzer{result: &model.Diagnosis{RootCause: "Container OOMKilled", Severity: model.SeverityMedium}}

	var stdout, stderr bytes.Buffer
	err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "deployment", name: "my-app", namespace: "prod",
		format:    "terminal",
		collector: fc, analyzer: fa,
		stdout: &stdout, stderr: &stderr,
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if fc.lastKind != "deployment" {
		t.Errorf("wrong collector dispatch: %q", fc.lastKind)
	}
	if fa.calls != 1 {
		t.Errorf("analyzer not called exactly once: %d", fa.calls)
	}
	if !strings.Contains(stdout.String(), "Container OOMKilled") {
		t.Errorf("terminal output missing root cause:\n%s", stdout.String())
	}
}

func TestRunDiagnoseCore_HappyPath_JSONFormatWithMatches(t *testing.T) {
	state := &model.ClusterState{TargetKind: "Pod", TargetName: "p", Namespace: "default"}
	m, err := knowledge.NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher: %v", err)
	}
	fc := &fakeCollector{state: state}
	fa := &fakeAnalyzer{result: &model.Diagnosis{RootCause: "x", Severity: model.SeverityLow}}

	var stdout, stderr bytes.Buffer
	if err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "pod", name: "p", namespace: "default",
		format:    "json",
		collector: fc, analyzer: fa, matcher: m,
		stdout: &stdout, stderr: &stderr,
	}); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if fc.lastKind != "pod" {
		t.Errorf("wrong collector dispatch: %q", fc.lastKind)
	}
	var out map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout not valid JSON: %v\n%s", err, stdout.String())
	}
	if out["schema_version"] != "1" {
		t.Errorf("missing schema_version")
	}
}

func TestRunDiagnoseCore_DryRunSkipsAnalyzer(t *testing.T) {
	state := &model.ClusterState{TargetKind: "Deployment", TargetName: "a", Namespace: "n"}
	fc := &fakeCollector{state: state}
	fa := &fakeAnalyzer{result: &model.Diagnosis{RootCause: "SHOULD NOT APPEAR"}}

	var stdout, stderr bytes.Buffer
	err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "deployment", name: "a", namespace: "n",
		dryRun:    true,
		collector: fc, analyzer: fa,
		stdout: &stdout, stderr: &stderr,
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if fa.calls != 0 {
		t.Errorf("analyzer should not be called in dry-run mode; calls=%d", fa.calls)
	}
	if !strings.Contains(stderr.String(), "DRY RUN") {
		t.Errorf("expected DRY RUN banner in stderr, got %q", stderr.String())
	}
	if strings.Contains(stdout.String(), "SHOULD NOT APPEAR") {
		t.Errorf("analyzer diagnosis leaked into dry-run output:\n%s", stdout.String())
	}
}

func TestRunDiagnoseCore_FallbackOnClaudeUnavailable(t *testing.T) {
	state := &model.ClusterState{TargetKind: "Pod", TargetName: "p", Namespace: "default"}
	m, _ := knowledge.NewMatcher()
	fc := &fakeCollector{state: state}
	fa := &fakeAnalyzer{err: &analyzer.ClaudeUnavailableError{Err: errors.New("503 unavailable")}}

	var stdout, stderr bytes.Buffer
	err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "pod", name: "p", namespace: "default",
		format:    "terminal",
		collector: fc, analyzer: fa, matcher: m,
		stdout: &stdout, stderr: &stderr,
	})
	// No critical/high severity expected from an empty state → exit OK.
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !strings.Contains(stderr.String(), "Claude API unavailable") {
		t.Errorf("expected fallback banner in stderr, got %q", stderr.String())
	}
	// Some kind of diagnosis still should have reached stdout.
	if stdout.Len() == 0 {
		t.Error("expected fallback diagnosis to be rendered")
	}
}

func TestRunDiagnoseCore_AnalyzerHardErrorFailsExec(t *testing.T) {
	fc := &fakeCollector{state: &model.ClusterState{TargetKind: "Pod", TargetName: "p", Namespace: "n"}}
	fa := &fakeAnalyzer{err: errors.New("401 unauthorized")}

	err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "pod", name: "p", namespace: "n",
		format:    "terminal",
		collector: fc, analyzer: fa,
		stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{},
	})
	if err == nil {
		t.Fatal("expected exec error for non-retryable analyzer failure")
	}
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != ExitExecErr {
		t.Errorf("expected exitError with code %d, got %v", ExitExecErr, err)
	}
}

func TestRunDiagnoseCore_CollectorErrorSurfacesAsExec(t *testing.T) {
	fc := &fakeCollector{err: errors.New("kube api down")}
	err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "deployment", name: "a", namespace: "n",
		collector: fc,
		stdout:    &bytes.Buffer{}, stderr: &bytes.Buffer{},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != ExitExecErr {
		t.Errorf("expected exitError code %d, got %v", ExitExecErr, err)
	}
}

func TestRunDiagnoseCore_UnsupportedKind(t *testing.T) {
	err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "statefulset", name: "x", namespace: "n",
		collector: &fakeCollector{},
		stdout:    &bytes.Buffer{}, stderr: &bytes.Buffer{},
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported resource kind") {
		t.Errorf("expected unsupported-kind error, got %v", err)
	}
}

func TestRunDiagnoseCore_SeverityDrivesExitCode(t *testing.T) {
	state := &model.ClusterState{TargetKind: "Pod", TargetName: "p", Namespace: "n"}
	cases := []struct {
		severity model.Severity
		wantCode int
	}{
		{model.SeverityCritical, ExitProblem},
		{model.SeverityHigh, ExitProblem},
		{model.SeverityMedium, ExitOK},
		{model.SeverityLow, ExitOK},
	}
	for _, tc := range cases {
		t.Run(string(tc.severity), func(t *testing.T) {
			fa := &fakeAnalyzer{result: &model.Diagnosis{RootCause: "x", Severity: tc.severity}}
			fc := &fakeCollector{state: state}

			err := runDiagnoseCore(context.Background(), diagnoseOptions{
				kind: "pod", name: "p", namespace: "n",
				format:    "terminal",
				collector: fc, analyzer: fa,
				stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{},
			})

			if tc.wantCode == ExitOK {
				if err != nil {
					t.Errorf("expected nil for severity %q, got %v", tc.severity, err)
				}
				return
			}
			var ee *exitError
			if !errors.As(err, &ee) {
				t.Fatalf("expected exitError for %q, got %T", tc.severity, err)
			}
			if ee.code != tc.wantCode {
				t.Errorf("severity %q → code %d, want %d", tc.severity, ee.code, tc.wantCode)
			}
		})
	}
}

func TestRunDiagnoseCore_RedactionAppliedBeforeAnalyzer(t *testing.T) {
	// State contains a secret that must be redacted before the analyzer sees it.
	pod := &model.ClusterState{
		TargetKind: "Pod", TargetName: "p", Namespace: "n",
		Pods: []model.PodInfo{
			{Logs: map[string]string{"app": "connecting with password=hunter2"}},
		},
	}
	fc := &fakeCollector{state: pod}
	fa := &fakeAnalyzer{result: &model.Diagnosis{RootCause: "x", Severity: model.SeverityLow}}
	red, _ := redactor.New(true, nil)

	err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "pod", name: "p", namespace: "n",
		format:    "terminal",
		redactor:  red,
		collector: fc, analyzer: fa,
		stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{},
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	// After redaction, the mutated state the collector returned should no
	// longer contain the raw secret. We prove redaction ran by checking the
	// shared state object directly — the redactor mutates in place.
	if strings.Contains(pod.Pods[0].Logs["app"], "hunter2") {
		t.Errorf("redactor did not run before analyzer. logs: %q", pod.Pods[0].Logs["app"])
	}
}

func TestRunDiagnoseCore_PartialStateWarnsButProceeds(t *testing.T) {
	state := &model.ClusterState{
		TargetKind: "Deployment", TargetName: "a", Namespace: "n",
		Partial:          true,
		CollectionErrors: []string{"list events: injected failure"},
	}
	fc := &fakeCollector{state: state}
	fa := &fakeAnalyzer{result: &model.Diagnosis{RootCause: "x", Severity: model.SeverityLow}}

	var stderr bytes.Buffer
	err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "deployment", name: "a", namespace: "n",
		format:    "terminal",
		collector: fc, analyzer: fa,
		stdout: &bytes.Buffer{}, stderr: &stderr,
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if fa.calls != 1 {
		t.Errorf("analyzer should still run on partial state")
	}
	if !strings.Contains(stderr.String(), "partial state") {
		t.Errorf("expected partial-state warning in stderr:\n%s", stderr.String())
	}
}

func TestRunDiagnoseCore_NoAnalyzer(t *testing.T) {
	fc := &fakeCollector{state: &model.ClusterState{TargetKind: "Pod", TargetName: "p", Namespace: "n"}}
	err := runDiagnoseCore(context.Background(), diagnoseOptions{
		kind: "pod", name: "p", namespace: "n",
		format:    "terminal",
		collector: fc,
		stdout:    &bytes.Buffer{}, stderr: &bytes.Buffer{},
	})
	if err == nil {
		t.Fatal("expected error when analyzer is nil and not dry-run")
	}
}

func TestNormalizeKind(t *testing.T) {
	cases := map[string]string{
		"deployment":  "deployment",
		"Deployment":  "deployment",
		"DEPLOY":      "deployment",
		"deploy":      "deployment",
		"pod":         "pod",
		"Po":          "pod",
		"statefulset": "statefulset",
	}
	for in, want := range cases {
		if got := normalizeKind(in); got != want {
			t.Errorf("normalizeKind(%q) = %q, want %q", in, got, want)
		}
	}
}
