package analyzer

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/knowledge"
	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestFallbackDiagnosis_NoPatterns(t *testing.T) {
	state := &model.ClusterState{
		Namespace:  "default",
		TargetKind: "Deployment",
		TargetName: "web",
	}

	d := FallbackDiagnosis(state, nil)
	if d == nil {
		t.Fatal("expected non-nil diagnosis")
	}
	if d.Severity != model.SeverityLow {
		t.Errorf("severity = %s, want low", d.Severity)
	}
	if !strings.Contains(d.RootCause, "Claude unavailable") {
		t.Errorf("root cause should mention Claude unavailable: %q", d.RootCause)
	}
	if len(d.EvidenceChain) == 0 {
		t.Error("evidence chain should not be empty even without patterns")
	}
}

func TestFallbackDiagnosis_WithPatterns_PicksHighestSeverity(t *testing.T) {
	state := &model.ClusterState{
		Namespace:  "default",
		TargetKind: "Deployment",
		TargetName: "web",
	}
	patterns := []knowledge.Pattern{
		{Name: "low-pattern", Severity: "low", Context: "minor", Remediation: []string{"check config"}},
		{Name: "critical-pattern", Severity: "critical", Context: "very bad", Remediation: []string{"restart pod"}},
		{Name: "medium-pattern", Severity: "medium", Context: "warning", Remediation: []string{"investigate"}},
	}

	d := FallbackDiagnosis(state, patterns)

	if d.Severity != model.SeverityCritical {
		t.Errorf("severity = %s, want critical (highest)", d.Severity)
	}
	if !strings.Contains(d.RootCause, "critical-pattern") {
		t.Errorf("root cause should reference critical-pattern: %q", d.RootCause)
	}
	if len(d.EvidenceChain) != len(patterns) {
		t.Errorf("evidence chain len = %d, want %d", len(d.EvidenceChain), len(patterns))
	}
	if len(d.RemediationSteps) != 3 {
		t.Errorf("remediation steps = %d, want 3 (one per pattern)", len(d.RemediationSteps))
	}
	if len(d.PatternMatches) != 3 {
		t.Errorf("pattern matches = %d, want 3", len(d.PatternMatches))
	}
}

func TestFallbackDiagnosis_AnnotatesPartial(t *testing.T) {
	state := &model.ClusterState{
		Namespace:        "default",
		TargetKind:       "Deployment",
		TargetName:       "web",
		Partial:          true,
		CollectionErrors: []string{"list events: boom"},
	}

	d := FallbackDiagnosis(state, nil)
	joined := strings.Join(d.EvidenceChain, " | ")
	if !strings.Contains(joined, "partially collected") {
		t.Errorf("evidence should note partial collection: %q", joined)
	}
}

func TestFallbackDiagnosis_SummarizeStateWithDeployment(t *testing.T) {
	replicas := int32(3)
	state := &model.ClusterState{
		Namespace:  "default",
		TargetKind: "Deployment",
		TargetName: "web",
		Deployment: &appsv1.Deployment{
			Spec: appsv1.DeploymentSpec{
				Replicas: &replicas,
			},
			Status: appsv1.DeploymentStatus{
				ReadyReplicas:     1,
				AvailableReplicas: 1,
			},
		},
	}

	d := FallbackDiagnosis(state, nil)
	joined := strings.Join(d.EvidenceChain, " | ")
	if !strings.Contains(joined, "desired=3") || !strings.Contains(joined, "ready=1") {
		t.Errorf("expected replica summary in evidence: %q", joined)
	}
}

func TestFallbackDiagnosis_SummarizeStateWithPods(t *testing.T) {
	state := &model.ClusterState{
		Namespace:  "default",
		TargetKind: "Pod",
		TargetName: "web-abc",
		Pods: []model.PodInfo{
			{
				Pod: &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "web-abc"},
					Status: corev1.PodStatus{
						Phase: corev1.PodPending,
						ContainerStatuses: []corev1.ContainerStatus{
							{
								Name: "app",
								State: corev1.ContainerState{
									Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"},
								},
							},
						},
					},
				},
			},
		},
	}

	d := FallbackDiagnosis(state, nil)
	joined := strings.Join(d.EvidenceChain, " | ")
	if !strings.Contains(joined, "web-abc") {
		t.Errorf("expected pod name in evidence: %q", joined)
	}
	if !strings.Contains(joined, "ImagePullBackOff") {
		t.Errorf("expected waiting reason in evidence: %q", joined)
	}
}

func TestSeverityRank(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"critical", 4},
		{"CRITICAL", 4},
		{"high", 3},
		{"medium", 2},
		{"low", 1},
		{"unknown", 0},
		{"", 0},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := severityRank(tt.in); got != tt.want {
				t.Errorf("severityRank(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}
