package analyzer

import (
	"strings"
	"testing"
	"time"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestBuildScanSummaryPrompt_IncludesFindingsAndTask(t *testing.T) {
	scan := &model.ScanState{
		Timestamp:  time.Now(),
		Namespaces: []string{"default", "payments"},
		Findings: []model.ResourceFinding{
			{
				Ref:      model.ResourceRef{Kind: "StatefulSet", Namespace: "default", Name: "db"},
				Severity: model.SeverityCriticalStr,
				Reason:   "statefulset_not_ready",
				Summary:  "0/3 replicas ready",
				Related:  []model.ResourceRef{{Kind: "PersistentVolumeClaim", Namespace: "default", Name: "data-db-0"}},
			},
			{
				Ref:      model.ResourceRef{Kind: "Ingress", Namespace: "payments", Name: "checkout"},
				Severity: model.SeverityErrorStr,
				Reason:   "ingress_backend_endpoints_empty",
				Summary:  "backend has zero ready endpoints",
			},
		},
	}
	prompt := BuildScanSummaryPrompt(scan)

	mustContain := []string{
		"## Scan Scope",
		"default, payments",
		"StatefulSet",
		"Ingress",
		"data-db-0",
		"JSON object",
	}
	for _, s := range mustContain {
		if !strings.Contains(prompt, s) {
			t.Errorf("expected prompt to contain %q, got:\n%s", s, prompt)
		}
	}
}

func TestBuildScanSummaryPrompt_NilSafe(t *testing.T) {
	if got := BuildScanSummaryPrompt(nil); got != "" {
		t.Errorf("expected empty string for nil scan, got %q", got)
	}
}

func TestGroupFindingsByKind_OrdersBySeverity(t *testing.T) {
	findings := []model.ResourceFinding{
		{Ref: model.ResourceRef{Kind: "Pod", Name: "a"}, Severity: model.SeverityWarningStr},
		{Ref: model.ResourceRef{Kind: "StatefulSet", Name: "b"}, Severity: model.SeverityCriticalStr},
		{Ref: model.ResourceRef{Kind: "Ingress", Name: "c"}, Severity: model.SeverityErrorStr},
	}
	grouped := groupFindingsByKind(findings)
	ordered := sortedKinds(grouped)
	// StatefulSet (critical) must come before Ingress (error) before Pod (warning).
	want := []string{"StatefulSet", "Ingress", "Pod"}
	for i, k := range want {
		if ordered[i] != k {
			t.Errorf("position %d: expected %q, got %q (full order: %v)", i, k, ordered[i], ordered)
		}
	}
}
