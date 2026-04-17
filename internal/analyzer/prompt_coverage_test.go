package analyzer

import (
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// TestBuildDiagnosticPrompt_FullyPopulatedState exercises every branch of
// the prompt builder: deployment status, init/main container statuses,
// running/waiting/terminated states, resource limits, events, logs, services,
// and pattern context. Separate from the basic test in analyzer_test.go so
// we can see the diff of what each section adds to the prompt.
func TestBuildDiagnosticPrompt_FullyPopulatedState(t *testing.T) {
	replicas := int32(3)
	deploy := &appsv1.Deployment{
		Spec: appsv1.DeploymentSpec{Replicas: &replicas},
		Status: appsv1.DeploymentStatus{
			ReadyReplicas:       1,
			AvailableReplicas:   1,
			UnavailableReplicas: 2,
			Conditions: []appsv1.DeploymentCondition{{
				Type: "Available", Status: "False", Reason: "MinimumReplicasUnavailable", Message: "not enough replicas",
			}},
		},
	}
	pod := &corev1.Pod{
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			Conditions: []corev1.PodCondition{{
				Type: "Ready", Status: "False", Reason: "ContainersNotReady",
			}},
			InitContainerStatuses: []corev1.ContainerStatus{{
				Name:  "init",
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Completed", ExitCode: 0}},
			}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         "app",
				RestartCount: 3,
				State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "back-off"}},
				LastTerminationState: corev1.ContainerState{
					Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 1},
				},
			}, {
				Name:  "sidecar",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
			}},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name:  "app",
				Image: "registry.example.com/app:v1",
				Resources: corev1.ResourceRequirements{
					Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")},
				},
			}},
		},
	}
	state := &model.ClusterState{
		Namespace:  "prod",
		TargetKind: "Deployment",
		TargetName: "my-app",
		Deployment: deploy,
		Pods: []model.PodInfo{{
			Pod:  pod,
			Logs: map[string]string{"app": "panic: boom\nstack trace\n"},
		}},
		Events: []model.EventInfo{{
			Type: "Warning", Reason: "BackOff", Object: "Pod/p", Message: "back off restarting",
			Count: 5, LastSeen: time.Now(),
		}},
		Services: []model.ServiceInfo{{Name: "my-svc", Type: "ClusterIP", Ports: []string{"TCP/80->8080"}}},
	}

	got := BuildPromptForDryRun(state, "CrashLoopBackOff pattern matched")

	mustInclude := []string{
		"Target Resource",
		"Deployment", "my-app", "prod",
		"Replicas: desired=3", "ready=1", "unavailable=2",
		"Condition: Available",
		"### Pod:",
		"phase: Running",
		"ContainersNotReady",
		"Container: init", "Container: app", "Container: sidecar",
		"State: Waiting", "CrashLoopBackOff",
		"State: Running",
		"State: Terminated", "Completed",
		"Last Termination: reason=Error",
		"Spec: app image=registry.example.com/app:v1",
		"Limits:", "Requests:",
		"Recent Events", "BackOff", "back off restarting",
		"Container Logs", "panic: boom",
		"Related Services", "my-svc",
		"Known Pattern Matches", "CrashLoopBackOff pattern matched",
	}
	for _, w := range mustInclude {
		if !strings.Contains(got, w) {
			t.Errorf("prompt missing %q. Full prompt:\n%s", w, got)
		}
	}
}

func TestTruncateLog_TruncatesOnlyWhenLong(t *testing.T) {
	short := "hello"
	if truncateLog(short, 10) != short {
		t.Errorf("short input should be passed through")
	}
	long := strings.Repeat("x", 100)
	got := truncateLog(long, 20)
	if len(got) > 100 {
		t.Errorf("truncated output longer than input: %d", len(got))
	}
	if !strings.HasPrefix(got, "...[truncated]...") {
		t.Errorf("truncated output missing marker, got: %s", got)
	}
}
