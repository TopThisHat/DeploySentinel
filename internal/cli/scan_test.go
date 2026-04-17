package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/deploysentinel/deploysentinel/internal/collector"
	"github.com/deploysentinel/deploysentinel/internal/model"
	"github.com/deploysentinel/deploysentinel/internal/redactor"
)

// fakeScanner implements the Scanner interface for CLI tests.
type fakeScanner struct {
	scan    *model.ScanState
	scanAll *model.ScanState
	err     error
	lastNS  string
}

func (f *fakeScanner) CollectScan(_ context.Context, namespace string, _ collector.ScanOptions) (*model.ScanState, error) {
	f.lastNS = namespace
	return f.scan, f.err
}

func (f *fakeScanner) CollectScanAllNamespaces(_ context.Context, _ collector.ScanOptions) (*model.ScanState, error) {
	return f.scanAll, f.err
}

func scanWithFinding(sev string) *model.ScanState {
	return &model.ScanState{
		Timestamp:  time.Now(),
		Namespaces: []string{"default"},
		Findings: []model.ResourceFinding{
			{
				Ref:      model.ResourceRef{Kind: "StatefulSet", Namespace: "default", Name: "db"},
				Severity: sev,
				Reason:   "statefulset_not_ready",
				Summary:  "0/3 replicas ready",
			},
		},
		State: &model.ClusterState{Namespace: "default"},
	}
}

func TestRunScanCore_HealthyExitsZero(t *testing.T) {
	var stdout, stderr bytes.Buffer
	scanner := &fakeScanner{scan: &model.ScanState{State: &model.ClusterState{}}}

	err := runScanCore(context.Background(), scanOptions{
		namespace: "default",
		format:    "text",
		scanner:   scanner,
		redactor:  redactor.NewDisabled(),
		stdout:    &stdout,
		stderr:    &stderr,
	})
	if err != nil {
		t.Fatalf("expected nil error for healthy scan, got %v", err)
	}
	if scanner.lastNS != "default" {
		t.Errorf("expected collector to be called with 'default', got %q", scanner.lastNS)
	}
}

func TestRunScanCore_CriticalSeverityExitsOne(t *testing.T) {
	var stdout, stderr bytes.Buffer
	scanner := &fakeScanner{scan: scanWithFinding(model.SeverityCriticalStr)}

	err := runScanCore(context.Background(), scanOptions{
		namespace: "default",
		format:    "text",
		scanner:   scanner,
		redactor:  redactor.NewDisabled(),
		stdout:    &stdout,
		stderr:    &stderr,
	})
	if err == nil {
		t.Fatal("expected non-nil error (exit-code wrapper) for critical finding")
	}
	var ee *exitError
	if !errors.As(err, &ee) {
		t.Fatalf("expected *exitError, got %T: %v", err, err)
	}
	if ee.code != ExitProblem {
		t.Errorf("expected exit code %d, got %d", ExitProblem, ee.code)
	}
}

func TestRunScanCore_JSONOutputParses(t *testing.T) {
	var stdout, stderr bytes.Buffer
	scanner := &fakeScanner{scan: scanWithFinding(model.SeverityErrorStr)}

	_ = runScanCore(context.Background(), scanOptions{
		namespace: "default",
		format:    "json",
		scanner:   scanner,
		redactor:  redactor.NewDisabled(),
		stdout:    &stdout,
		stderr:    &stderr,
	})
	var got map[string]interface{}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout.String())
	}
	if _, ok := got["findings"]; !ok {
		t.Error("expected 'findings' key in JSON output")
	}
}

func TestRunScanCore_AllNamespacesUsesScanAll(t *testing.T) {
	var stdout, stderr bytes.Buffer
	scanner := &fakeScanner{scanAll: &model.ScanState{State: &model.ClusterState{}}}

	err := runScanCore(context.Background(), scanOptions{
		allNamespaces: true,
		format:        "text",
		scanner:       scanner,
		redactor:      redactor.NewDisabled(),
		stdout:        &stdout,
		stderr:        &stderr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if scanner.lastNS != "" {
		t.Errorf("expected single-namespace call to NOT fire when --all-namespaces is set; lastNS=%q", scanner.lastNS)
	}
	if !strings.Contains(stderr.String(), "all namespaces") {
		t.Errorf("expected stderr to mention all-namespaces scope, got: %s", stderr.String())
	}
}

func TestRunScanCore_DryRunEmitsJSONAndSkipsExitMapping(t *testing.T) {
	var stdout, stderr bytes.Buffer
	scanner := &fakeScanner{scan: scanWithFinding(model.SeverityCriticalStr)}

	err := runScanCore(context.Background(), scanOptions{
		namespace: "default",
		format:    "text", // dry-run overrides → always JSON
		dryRun:    true,
		scanner:   scanner,
		redactor:  redactor.NewDisabled(),
		stdout:    &stdout,
		stderr:    &stderr,
	})
	if err != nil {
		t.Fatalf("dry-run should exit 0 regardless of severity; got %v", err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("dry-run stdout is not JSON: %v\n%s", err, stdout.String())
	}
}

func TestScanExitCode_MapsSeverity(t *testing.T) {
	cases := []struct {
		sev  string
		want int
	}{
		{model.SeverityCriticalStr, ExitProblem},
		{model.SeverityErrorStr, ExitProblem},
		{model.SeverityWarningStr, ExitOK},
		{model.SeverityInfoStr, ExitOK},
		{"", ExitOK},
	}
	for _, tc := range cases {
		scan := &model.ScanState{
			Findings: []model.ResourceFinding{{Severity: tc.sev}},
		}
		if tc.sev == "" {
			scan.Findings = nil
		}
		if got := scanExitCode(scan); got != tc.want {
			t.Errorf("severity=%q: expected exit=%d, got %d", tc.sev, tc.want, got)
		}
	}
}
