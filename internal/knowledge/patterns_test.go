package knowledge

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// ---------------------------------------------------------------------------
// Test helpers for building ClusterState objects
// ---------------------------------------------------------------------------

func newTestState() *model.ClusterState {
	return &model.ClusterState{
		Namespace:  "default",
		TargetKind: "Deployment",
		TargetName: "test-app",
	}
}

func withPod(state *model.ClusterState, pod *corev1.Pod) *model.ClusterState {
	state.Pods = append(state.Pods, model.PodInfo{Pod: pod})
	return state
}

func withEvent(state *model.ClusterState, reason, message string) *model.ClusterState {
	state.Events = append(state.Events, model.EventInfo{
		Type:    "Warning",
		Reason:  reason,
		Message: message,
		Object:  "Pod/test-app-abc123",
		Count:   1,
	})
	return state
}

func newPod(name string, phase corev1.PodPhase) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "default",
		},
		Status: corev1.PodStatus{
			Phase: phase,
		},
	}
}

func withWaitingContainer(pod *corev1.Pod, containerName, reason, message string) *corev1.Pod {
	pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{
		Name: containerName,
		State: corev1.ContainerState{
			Waiting: &corev1.ContainerStateWaiting{
				Reason:  reason,
				Message: message,
			},
		},
	})
	return pod
}

func withTerminatedContainer(pod *corev1.Pod, containerName, reason string, exitCode int32) *corev1.Pod {
	pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{
		Name: containerName,
		LastTerminationState: corev1.ContainerState{
			Terminated: &corev1.ContainerStateTerminated{
				Reason:   reason,
				ExitCode: exitCode,
			},
		},
	})
	return pod
}

func withRestartCount(pod *corev1.Pod, containerName string, restarts int32) *corev1.Pod {
	pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{
		Name:         containerName,
		RestartCount: restarts,
		State: corev1.ContainerState{
			Running: &corev1.ContainerStateRunning{},
		},
	})
	return pod
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestNewMatcher(t *testing.T) {
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher() returned error: %v", err)
	}
	if m == nil {
		t.Fatal("NewMatcher() returned nil matcher")
	}
	if len(m.catalog.Patterns) == 0 {
		t.Fatal("NewMatcher() loaded catalog with zero patterns")
	}

	// Verify a few well-known pattern IDs exist in the catalog.
	wantIDs := []string{"imagepullbackoff", "crashloopbackoff-oom", "pending-insufficient-resources"}
	for _, wantID := range wantIDs {
		found := false
		for _, p := range m.catalog.Patterns {
			if p.ID == wantID {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("catalog missing expected pattern ID %q", wantID)
		}
	}
}

func TestMatch_ImagePullBackOff(t *testing.T) {
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher() error: %v", err)
	}

	pod := newPod("test-pod", corev1.PodPending)
	withWaitingContainer(pod, "app", "ImagePullBackOff", "Back-off pulling image \"bad-image:latest\"")

	state := newTestState()
	withPod(state, pod)

	matched := m.Match(state)
	if len(matched) == 0 {
		t.Fatal("expected at least one pattern match for ImagePullBackOff, got none")
	}

	foundIPB := false
	for _, p := range matched {
		if p.ID == "imagepullbackoff" {
			foundIPB = true
			break
		}
	}
	if !foundIPB {
		t.Errorf("expected imagepullbackoff pattern in matches, got %v", patternIDs(matched))
	}
}

func TestMatch_CrashLoopBackOff(t *testing.T) {
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher() error: %v", err)
	}

	tests := []struct {
		name      string
		setup     func() *model.ClusterState
		wantAnyOf []string // at least one of these pattern IDs should match
	}{
		{
			name: "waiting reason CrashLoopBackOff",
			setup: func() *model.ClusterState {
				pod := newPod("crash-pod", corev1.PodRunning)
				withWaitingContainer(pod, "app", "CrashLoopBackOff", "back-off 5m0s restarting failed container")
				state := newTestState()
				return withPod(state, pod)
			},
			wantAnyOf: []string{"crashloopbackoff-oom", "crashloopbackoff-exit1"},
		},
		{
			name: "CrashLoopBackOff with OOMKilled termination",
			setup: func() *model.ClusterState {
				pod := newPod("oom-pod", corev1.PodRunning)
				withWaitingContainer(pod, "app", "CrashLoopBackOff", "back-off restarting")
				withTerminatedContainer(pod, "app-prev", "OOMKilled", 137)
				state := newTestState()
				return withPod(state, pod)
			},
			wantAnyOf: []string{"crashloopbackoff-oom"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := tt.setup()
			matched := m.Match(state)
			if len(matched) == 0 {
				t.Fatal("expected at least one pattern match, got none")
			}

			ids := patternIDs(matched)
			for _, wantID := range tt.wantAnyOf {
				found := false
				for _, id := range ids {
					if id == wantID {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("expected pattern %q among matches %v", wantID, ids)
				}
			}
		})
	}
}

func TestMatch_NoMatch(t *testing.T) {
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher() error: %v", err)
	}

	tests := []struct {
		name  string
		setup func() *model.ClusterState
	}{
		{
			name: "healthy running pod",
			setup: func() *model.ClusterState {
				pod := newPod("healthy-pod", corev1.PodRunning)
				pod.Status.ContainerStatuses = []corev1.ContainerStatus{
					{
						Name:         "app",
						Ready:        true,
						RestartCount: 0,
						State: corev1.ContainerState{
							Running: &corev1.ContainerStateRunning{},
						},
					},
				}
				state := newTestState()
				return withPod(state, pod)
			},
		},
		{
			name: "empty state with no pods or events",
			setup: func() *model.ClusterState {
				return newTestState()
			},
		},
		{
			name: "pod with nil Pod field",
			setup: func() *model.ClusterState {
				state := newTestState()
				state.Pods = append(state.Pods, model.PodInfo{Pod: nil})
				return state
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := tt.setup()
			matched := m.Match(state)
			if len(matched) != 0 {
				t.Errorf("expected no matches for healthy state, got %v", patternIDs(matched))
			}
		})
	}
}

func TestMatch_HighRestartCount(t *testing.T) {
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher() error: %v", err)
	}

	tests := []struct {
		name      string
		restarts  int32
		wantMatch bool
	}{
		{"restartCount 0 should not match", 0, false},
		{"restartCount 3 should not match", 3, false},
		{"restartCount 4 should match", 4, true},
		{"restartCount 10 should match", 10, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pod := newPod("restart-pod", corev1.PodRunning)
			withRestartCount(pod, "app", tt.restarts)

			state := newTestState()
			withPod(state, pod)

			matched := m.Match(state)

			if tt.wantMatch && len(matched) == 0 {
				t.Errorf("restartCount=%d: expected a match, got none", tt.restarts)
			}
			if !tt.wantMatch && len(matched) != 0 {
				t.Errorf("restartCount=%d: expected no matches, got %v", tt.restarts, patternIDs(matched))
			}

			// When it does match, it should be the liveness-probe-restart pattern
			// because that is the one with the restartCount signal.
			if tt.wantMatch {
				foundLiveness := false
				for _, p := range matched {
					if p.ID == "liveness-probe-restart" {
						foundLiveness = true
						break
					}
				}
				if !foundLiveness {
					t.Errorf("restartCount=%d: expected liveness-probe-restart pattern, got %v", tt.restarts, patternIDs(matched))
				}
			}
		})
	}
}

func TestMatch_EventBased(t *testing.T) {
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher() error: %v", err)
	}

	tests := []struct {
		name         string
		eventReason  string
		eventMessage string
		podPhase     corev1.PodPhase
		wantIDs      []string
	}{
		{
			name:         "FailedScheduling with insufficient resources",
			eventReason:  "FailedScheduling",
			eventMessage: "0/3 nodes are available: 3 Insufficient memory.",
			podPhase:     corev1.PodPending,
			wantIDs:      []string{"pending-insufficient-resources"},
		},
		{
			name:         "FailedScheduling with taint",
			eventReason:  "FailedScheduling",
			eventMessage: "0/3 nodes are available: 3 node(s) had taint {dedicated: gpu}, that the pod didn't tolerate.",
			podPhase:     corev1.PodPending,
			wantIDs:      []string{"pending-unschedulable"},
		},
		{
			name:         "Unhealthy event with Readiness probe",
			eventReason:  "Unhealthy",
			eventMessage: "Readiness probe failed: HTTP probe failed with statuscode: 503",
			podPhase:     corev1.PodRunning,
			wantIDs:      []string{"readiness-probe-failing"},
		},
		{
			name:         "Unhealthy event with Liveness probe",
			eventReason:  "Unhealthy",
			eventMessage: "Liveness probe failed: HTTP probe failed with statuscode: 503",
			podPhase:     corev1.PodRunning,
			wantIDs:      []string{"liveness-probe-restart"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pod := newPod("event-pod", tt.podPhase)
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{
				{
					Name: "app",
					State: corev1.ContainerState{
						Running: &corev1.ContainerStateRunning{},
					},
				},
			}

			state := newTestState()
			withPod(state, pod)
			withEvent(state, tt.eventReason, tt.eventMessage)

			matched := m.Match(state)
			if len(matched) == 0 {
				t.Fatalf("expected at least one pattern match, got none")
			}

			ids := patternIDs(matched)
			for _, wantID := range tt.wantIDs {
				found := false
				for _, id := range ids {
					if id == wantID {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("expected pattern %q among matches %v", wantID, ids)
				}
			}
		})
	}
}

func TestFormatMatchedPatterns(t *testing.T) {
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher() error: %v", err)
	}

	t.Run("no patterns returns sentinel message", func(t *testing.T) {
		result := m.FormatMatchedPatterns(nil)
		if result != "No known patterns matched." {
			t.Errorf("expected no-match message, got %q", result)
		}

		result = m.FormatMatchedPatterns([]Pattern{})
		if result != "No known patterns matched." {
			t.Errorf("expected no-match message for empty slice, got %q", result)
		}
	})

	t.Run("single pattern includes name severity context and remediation", func(t *testing.T) {
		patterns := []Pattern{
			{
				ID:       "test-pattern",
				Name:     "Test Pattern",
				Severity: "high",
				Context:  "This is test context.",
				Remediation: []string{
					"Step one",
					"Step two",
				},
			},
		}

		result := m.FormatMatchedPatterns(patterns)

		wantContains := []string{
			"Pattern: Test Pattern",
			"severity: high",
			"Context: This is test context.",
			"Suggested remediation:",
			"- Step one",
			"- Step two",
		}
		for _, want := range wantContains {
			if !strings.Contains(result, want) {
				t.Errorf("output missing %q\nfull output:\n%s", want, result)
			}
		}
	})

	t.Run("multiple patterns separated by divider", func(t *testing.T) {
		patterns := []Pattern{
			{
				ID:          "first",
				Name:        "First Pattern",
				Severity:    "high",
				Context:     "First context.",
				Remediation: []string{"Fix first"},
			},
			{
				ID:          "second",
				Name:        "Second Pattern",
				Severity:    "medium",
				Context:     "Second context.",
				Remediation: []string{"Fix second"},
			},
		}

		result := m.FormatMatchedPatterns(patterns)

		if !strings.Contains(result, "---") {
			t.Error("expected divider between patterns, none found")
		}
		if !strings.Contains(result, "First Pattern") {
			t.Error("output missing First Pattern")
		}
		if !strings.Contains(result, "Second Pattern") {
			t.Error("output missing Second Pattern")
		}
	})

	t.Run("format with real catalog patterns", func(t *testing.T) {
		// Use a real matched pattern from the catalog to verify end-to-end.
		pod := newPod("fmt-pod", corev1.PodPending)
		withWaitingContainer(pod, "app", "ImagePullBackOff", "pull failed")

		state := newTestState()
		withPod(state, pod)

		matched := m.Match(state)
		if len(matched) == 0 {
			t.Fatal("expected match for formatting test")
		}

		result := m.FormatMatchedPatterns(matched)
		if !strings.Contains(result, "ImagePullBackOff") {
			t.Errorf("formatted output missing pattern name, got:\n%s", result)
		}
		if !strings.Contains(result, "Suggested remediation:") {
			t.Errorf("formatted output missing remediation section, got:\n%s", result)
		}
	})
}

// patternIDs extracts the IDs from a slice of matched patterns for use in
// error messages and assertions.
func patternIDs(patterns []Pattern) []string {
	ids := make([]string, len(patterns))
	for i, p := range patterns {
		ids[i] = p.ID
	}
	return ids
}
