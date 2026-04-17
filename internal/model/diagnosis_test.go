package model

import "testing"

func TestSeverityConstants(t *testing.T) {
	tests := []struct {
		severity Severity
		want     string
	}{
		{SeverityCritical, "critical"},
		{SeverityHigh, "high"},
		{SeverityMedium, "medium"},
		{SeverityLow, "low"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if string(tt.severity) != tt.want {
				t.Errorf("Severity = %q, want %q", tt.severity, tt.want)
			}
		})
	}
}

func TestDiagnosisFields(t *testing.T) {
	d := Diagnosis{
		RootCause: "OOMKilled",
		Severity:  SeverityCritical,
		EvidenceChain: []string{
			"Container exceeded memory limit",
			"Pod was OOMKilled 3 times",
		},
		RemediationSteps: []RemediationStep{
			{Description: "Increase memory limit", Command: "kubectl set resources deployment/app -c=app --limits=memory=512Mi"},
		},
		Prevention:     []string{"Set appropriate resource limits"},
		PatternMatches: []string{"oom-killed"},
	}

	if d.RootCause != "OOMKilled" {
		t.Errorf("RootCause = %q, want OOMKilled", d.RootCause)
	}
	if d.Severity != SeverityCritical {
		t.Errorf("Severity = %q, want critical", d.Severity)
	}
	if len(d.EvidenceChain) != 2 {
		t.Errorf("EvidenceChain len = %d, want 2", len(d.EvidenceChain))
	}
	if len(d.RemediationSteps) != 1 {
		t.Errorf("RemediationSteps len = %d, want 1", len(d.RemediationSteps))
	}
	if d.RemediationSteps[0].Command == "" {
		t.Error("RemediationStep command should not be empty")
	}
	if len(d.Prevention) != 1 {
		t.Errorf("Prevention len = %d, want 1", len(d.Prevention))
	}
	if len(d.PatternMatches) != 1 || d.PatternMatches[0] != "oom-killed" {
		t.Errorf("PatternMatches = %v, want [oom-killed]", d.PatternMatches)
	}
}
