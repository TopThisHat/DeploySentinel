package renderer

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestScanRenderer_JSONShape(t *testing.T) {
	scan := &model.ScanState{
		Timestamp:  time.Date(2025, 4, 17, 10, 0, 0, 0, time.UTC),
		Namespaces: []string{"default"},
		Findings: []model.ResourceFinding{
			{
				Ref:      model.ResourceRef{Kind: "StatefulSet", Namespace: "default", Name: "db"},
				Severity: model.SeverityCriticalStr,
				Reason:   "statefulset_not_ready",
				Summary:  "0/3 replicas ready",
			},
		},
	}
	var buf bytes.Buffer
	if err := NewScan(&buf).RenderJSON(scan); err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}

	var got map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v", err)
	}
	if got["schema_version"] != SchemaVersion {
		t.Errorf("expected schema_version=%q, got %v", SchemaVersion, got["schema_version"])
	}
	findings, ok := got["findings"].([]interface{})
	if !ok || len(findings) != 1 {
		t.Fatalf("expected exactly 1 finding in JSON, got %v", got["findings"])
	}
}

func TestScanRenderer_TextIncludesSeverityAndRef(t *testing.T) {
	scan := &model.ScanState{
		Timestamp:  time.Now(),
		Namespaces: []string{"default"},
		Findings: []model.ResourceFinding{
			{
				Ref:      model.ResourceRef{Kind: "Ingress", Namespace: "default", Name: "app"},
				Severity: model.SeverityErrorStr,
				Reason:   "ingress_backend_service_missing",
				Summary:  "backend service \"app-svc\" has no Endpoints resource",
				Related:  []model.ResourceRef{{Kind: "Service", Namespace: "default", Name: "app-svc"}},
			},
		},
	}
	var buf bytes.Buffer
	NewScan(&buf).RenderText(scan)
	out := buf.String()
	for _, expect := range []string{"ERROR", "Ingress/default/app", "app-svc"} {
		if !strings.Contains(out, expect) {
			t.Errorf("expected text output to contain %q, got: %s", expect, out)
		}
	}
}

func TestHighestSeverity_PicksStrongest(t *testing.T) {
	scan := &model.ScanState{
		Findings: []model.ResourceFinding{
			{Severity: model.SeverityWarningStr},
			{Severity: model.SeverityCriticalStr},
			{Severity: model.SeverityErrorStr},
		},
	}
	if got := HighestSeverity(scan); got != model.SeverityCriticalStr {
		t.Errorf("expected critical, got %q", got)
	}

	empty := &model.ScanState{}
	if got := HighestSeverity(empty); got != "" {
		t.Errorf("expected empty for empty scan, got %q", got)
	}
}

func TestScanRenderer_HealthyScanReportsNoFindings(t *testing.T) {
	scan := &model.ScanState{Timestamp: time.Now(), Namespaces: []string{"default"}}
	var buf bytes.Buffer
	NewScan(&buf).RenderText(scan)
	if !strings.Contains(buf.String(), "No unhealthy resources") {
		t.Errorf("expected healthy-scan message, got: %s", buf.String())
	}
}
