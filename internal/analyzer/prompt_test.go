package analyzer

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func TestBuildDiagnosticPrompt_BasicFields(t *testing.T) {
	state := &model.ClusterState{
		Namespace:  "production",
		TargetKind: "Deployment",
		TargetName: "web-app",
		Timestamp:  time.Now(),
	}

	prompt := buildDiagnosticPrompt(state, "")

	required := []string{
		"Kind: Deployment",
		"Name: web-app",
		"Namespace: production",
	}
	for _, r := range required {
		if !strings.Contains(prompt, r) {
			t.Errorf("prompt missing %q", r)
		}
	}
}

func TestBuildDiagnosticPrompt_WithPods(t *testing.T) {
	state := &model.ClusterState{
		Namespace:  "default",
		TargetKind: "Pod",
		TargetName: "test-pod",
		Timestamp:  time.Now(),
		Pods: []model.PodInfo{
			{
				Pod: &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "test-pod-abc123"},
					Status: corev1.PodStatus{
						Phase: corev1.PodRunning,
						ContainerStatuses: []corev1.ContainerStatus{
							{
								Name:         "app",
								RestartCount: 5,
								State: corev1.ContainerState{
									Waiting: &corev1.ContainerStateWaiting{
										Reason:  "CrashLoopBackOff",
										Message: "back-off 5m0s restarting failed container",
									},
								},
							},
						},
					},
				},
				Logs: map[string]string{
					"app": "Error: connection refused\npanic: runtime error",
				},
			},
		},
	}

	prompt := buildDiagnosticPrompt(state, "")

	checks := []string{
		"test-pod-abc123",
		"CrashLoopBackOff",
		"restarts: 5",
		"connection refused",
	}
	for _, c := range checks {
		if !strings.Contains(prompt, c) {
			t.Errorf("prompt missing %q", c)
		}
	}
}

func TestBuildDiagnosticPrompt_WithPatternContext(t *testing.T) {
	state := &model.ClusterState{
		Namespace:  "default",
		TargetKind: "Deployment",
		TargetName: "test",
		Timestamp:  time.Now(),
	}

	patternCtx := "Pattern: CrashLoopBackOff (severity: high)\nContext: Container is crash-looping"
	prompt := buildDiagnosticPrompt(state, patternCtx)

	if !strings.Contains(prompt, "Known Pattern Matches") {
		t.Error("prompt missing pattern matches section")
	}
	if !strings.Contains(prompt, patternCtx) {
		t.Error("prompt missing pattern context")
	}
}

func TestBuildDiagnosticPrompt_WithEvents(t *testing.T) {
	state := &model.ClusterState{
		Namespace:  "default",
		TargetKind: "Deployment",
		TargetName: "test",
		Timestamp:  time.Now(),
		Events: []model.EventInfo{
			{
				Type:     "Warning",
				Reason:   "FailedScheduling",
				Message:  "0/3 nodes available: insufficient memory",
				Object:   "pod/test-abc",
				Count:    3,
				LastSeen: time.Now(),
			},
		},
	}

	prompt := buildDiagnosticPrompt(state, "")

	if !strings.Contains(prompt, "FailedScheduling") {
		t.Error("prompt missing event reason")
	}
	if !strings.Contains(prompt, "insufficient memory") {
		t.Error("prompt missing event message")
	}
}

func TestTruncateLog(t *testing.T) {
	tests := []struct {
		name   string
		log    string
		maxLen int
		want   string
	}{
		{
			name:   "short log unchanged",
			log:    "short",
			maxLen: 100,
			want:   "short",
		},
		{
			name:   "long log truncated",
			log:    strings.Repeat("x", 200),
			maxLen: 50,
			want:   "...[truncated]...\n" + strings.Repeat("x", 50),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateLog(tt.log, tt.maxLen)
			if got != tt.want {
				t.Errorf("truncateLog() len=%d, want len=%d", len(got), len(tt.want))
			}
		})
	}
}
