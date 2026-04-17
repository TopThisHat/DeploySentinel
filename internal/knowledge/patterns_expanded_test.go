package knowledge

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// These cases cover the pattern expansion added in DEP-10 workstream 4.
// Each case fires the minimum signal set for a pattern and asserts the
// pattern ID appears in the matcher's output.
func TestMatchDetailed_ExpandedPatternCatalog(t *testing.T) {
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher: %v", err)
	}

	cases := []struct {
		name    string
		wantID  string
		builder func() *model.ClusterState
	}{
		{
			name:   "image pull — ErrImagePull",
			wantID: "errimagepull",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodPending)
				withWaitingContainer(pod, "app", "ErrImagePull", "pull failed")
				return withPod(newTestState(), pod)
			},
		},
		{
			name:   "image pull — manifest unknown",
			wantID: "image-manifest-unknown",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodPending)
				withWaitingContainer(pod, "app", "ErrImagePull", "x")
				s := withPod(newTestState(), pod)
				return withEvent(s, "Failed", "rpc error: manifest unknown for tag")
			},
		},
		{
			name:   "image pull — unauthorized",
			wantID: "image-auth-required",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodPending)
				withWaitingContainer(pod, "app", "ImagePullBackOff", "x")
				s := withPod(newTestState(), pod)
				return withEvent(s, "Failed", "unauthorized: authentication required")
			},
		},
		{
			name:   "evicted due to memory pressure",
			wantID: "evicted-memory-pressure",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "Evicted", "The node had condition: [MemoryPressure]. The pod was evicted due to memory pressure.")
			},
		},
		{
			name:   "evicted due to ephemeral storage",
			wantID: "evicted-ephemeral-storage",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "Evicted", "ephemeral-storage limit exceeded")
			},
		},
		{
			name:   "startup probe failed",
			wantID: "startup-probe-timeout",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodRunning)
				pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
				s := withPod(newTestState(), pod)
				return withEvent(s, "Unhealthy", "Startup probe failed: HTTP probe failed with statuscode: 500")
			},
		},
		{
			name:   "probe port misconfigured → connection refused",
			wantID: "probe-port-misconfigured",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodRunning)
				pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
				s := withPod(newTestState(), pod)
				return withEvent(s, "Unhealthy", "Readiness probe errored: dial tcp 10.0.0.1:8080: connection refused")
			},
		},
		{
			name:   "topology spread blocked scheduling",
			wantID: "pending-topology-spread",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodPending)
				s := withPod(newTestState(), pod)
				return withEvent(s, "FailedScheduling", "0/5 nodes are available: 5 node(s) didn't match pod topology spread constraints")
			},
		},
		{
			name:   "volume node affinity conflict",
			wantID: "pending-volume-node-affinity",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodPending)
				s := withPod(newTestState(), pod)
				return withEvent(s, "FailedScheduling", "1/3 nodes are available: 3 node(s) had volume node affinity conflict")
			},
		},
		{
			name:   "service has no endpoints",
			wantID: "service-no-endpoints",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "FailedToUpdateEndpoint", "Failed to update endpoint default/my-svc: no endpoints available for service")
			},
		},
		{
			name:   "dns no such host",
			wantID: "dns-resolution-failure",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "DNSConfigForming", "lookup upstream.example.com: no such host")
			},
		},
		{
			name:   "networkpolicy connection timed out",
			wantID: "networkpolicy-deny",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "ProbeError", "dial tcp 10.1.2.3:443: connection timed out")
			},
		},
		{
			name:   "pvc no storage class",
			wantID: "pvc-pending-no-storageclass",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "ProvisioningFailed", "storageclass.storage.k8s.io 'gp3' not found: no storage class found")
			},
		},
		{
			name:   "volume mount failed",
			wantID: "volume-mount-failed",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "FailedMount", "MountVolume.SetUp failed for volume 'config': configmap 'app-config' not found")
			},
		},
		{
			name:   "rwo multi-attach",
			wantID: "multi-attach-rwo",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "FailedAttachVolume", "Multi-Attach error for volume 'pvc-abc' Volume is already exclusively attached")
			},
		},
		{
			name:   "rbac forbidden",
			wantID: "rbac-forbidden",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "FailedList", "pods is forbidden: User \"system:serviceaccount:foo:bar\" cannot list resource")
			},
		},
		{
			name:   "serviceaccount missing",
			wantID: "serviceaccount-missing",
			builder: func() *model.ClusterState {
				s := newTestState()
				return withEvent(s, "FailedCreate", "Error creating: pods \"x\" is forbidden: error looking up service account foo/bar: serviceaccount \"bar\" not found")
			},
		},
		{
			name:   "createcontainerconfigerror",
			wantID: "createcontainerconfigerror",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodPending)
				withWaitingContainer(pod, "app", "CreateContainerConfigError", "couldn't find key X in secret/Y")
				return withPod(newTestState(), pod)
			},
		},
		{
			name:   "invalid image name",
			wantID: "invalid-image-ref",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodPending)
				withWaitingContainer(pod, "app", "InvalidImageName", "couldn't parse image reference")
				return withPod(newTestState(), pod)
			},
		},
		{
			name:   "init container crashloop",
			wantID: "init-container-crashloop",
			builder: func() *model.ClusterState {
				pod := newPod("p", corev1.PodPending)
				// PodInitializing on main + non-zero exit on init via LastTerminationState.
				pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
					Name:  "main",
					State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}},
				}}
				pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{
					Name: "init",
					LastTerminationState: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 2},
					},
				}}
				return withPod(newTestState(), pod)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			matches := m.MatchDetailed(tc.builder())
			ids := matchIDs(matches)
			if !containsID(ids, tc.wantID) {
				t.Errorf("expected %q in matches, got %v", tc.wantID, ids)
			}
		})
	}
}

func containsID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
