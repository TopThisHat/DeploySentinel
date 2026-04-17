package knowledge

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func ptrInt32(v int32) *int32 { return &v }
func ptrBool(v bool) *bool    { return &v }

func TestEvaluateStatefulSetSignal_ReadyReplicasLessThanDesired(t *testing.T) {
	state := &model.ClusterState{
		StatefulSets: []*appsv1.StatefulSet{{
			ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "default"},
			Spec:       appsv1.StatefulSetSpec{Replicas: ptrInt32(3)},
			Status:     appsv1.StatefulSetStatus{ReadyReplicas: 1},
		}},
	}
	if !evaluateStatefulSetSignal(state, "statefulset.status.readyReplicas < desired") {
		t.Error("expected statefulset.status.readyReplicas signal to match")
	}
	// Counter: desired == ready → no match.
	state.StatefulSets[0].Status.ReadyReplicas = 3
	if evaluateStatefulSetSignal(state, "statefulset.status.readyReplicas < desired") {
		t.Error("signal should not match when readyReplicas == desired")
	}
}

func TestEvaluateDaemonSetSignal_Misscheduled(t *testing.T) {
	state := &model.ClusterState{
		DaemonSets: []*appsv1.DaemonSet{{
			ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "default"},
			Status:     appsv1.DaemonSetStatus{NumberMisscheduled: 2},
		}},
	}
	if !evaluateDaemonSetSignal(state, "daemonset.status.numberMisscheduled > 0") {
		t.Error("expected daemonset.status.numberMisscheduled > 0 to match")
	}
}

func TestEvaluateDaemonSetSignal_NodeSelectorNoMatch(t *testing.T) {
	state := &model.ClusterState{
		DaemonSets: []*appsv1.DaemonSet{{
			ObjectMeta: metav1.ObjectMeta{Name: "agent"},
			Spec: appsv1.DaemonSetSpec{Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{NodeSelector: map[string]string{"gpu": "true"}},
			}},
			Status: appsv1.DaemonSetStatus{DesiredNumberScheduled: 0},
		}},
	}
	if !evaluateDaemonSetSignal(state, "daemonset.nodeSelector.noMatch") {
		t.Error("expected daemonset.nodeSelector.noMatch to match for empty desired + selector")
	}
}

func TestEvaluateJobSignal_FailedReason(t *testing.T) {
	state := &model.ClusterState{
		Jobs: []*batchv1.Job{{
			ObjectMeta: metav1.ObjectMeta{Name: "migrate"},
			Status: batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{
					Type:   batchv1.JobFailed,
					Status: "True",
					Reason: "BackoffLimitExceeded",
				}},
			},
		}},
	}
	if !evaluateJobSignal(state, "job.condition.type == Failed") {
		t.Error("expected job.condition.type == Failed to match")
	}
	if !evaluateJobSignal(state, "job.condition.reason == BackoffLimitExceeded") {
		t.Error("expected job.condition.reason == BackoffLimitExceeded to match")
	}
	if evaluateJobSignal(state, "job.condition.reason == DeadlineExceeded") {
		t.Error("non-matching reason must not match")
	}
}

func TestEvaluateCronJobSignal_Suspended(t *testing.T) {
	state := &model.ClusterState{
		CronJobs: []*batchv1.CronJob{{
			ObjectMeta: metav1.ObjectMeta{Name: "nightly"},
			Spec:       batchv1.CronJobSpec{Suspend: ptrBool(true)},
		}},
	}
	if !evaluateCronJobSignal(state, "cronjob.spec.suspend == true") {
		t.Error("expected suspended cronjob signal to match")
	}
}

func TestEvaluatePVCSignal_Phases(t *testing.T) {
	state := &model.ClusterState{
		PVCs: []*corev1.PersistentVolumeClaim{{
			ObjectMeta: metav1.ObjectMeta{Name: "data"},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
		}},
	}
	if !evaluatePVCSignal(state, "pvc.status.phase == Pending") {
		t.Error("expected pvc.status.phase == Pending to match")
	}
	if evaluatePVCSignal(state, "pvc.status.phase == Lost") {
		t.Error("lost phase should not match pending pvc")
	}
}

func TestEvaluateIngressSignal_MissingAndEmpty(t *testing.T) {
	pathType := networkingv1.PathTypePrefix
	ing := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "default"},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{{
				IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{
					Paths: []networkingv1.HTTPIngressPath{{
						Path: "/", PathType: &pathType,
						Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
							Name: "backend",
							Port: networkingv1.ServiceBackendPort{Number: 80},
						}},
					}},
				}},
			}},
		},
	}

	// Missing: no Endpoints object at all.
	stateMissing := &model.ClusterState{Ingresses: []*networkingv1.Ingress{ing}}
	if !evaluateIngressSignal(stateMissing, "ingress.backend.missing") {
		t.Error("expected ingress.backend.missing to match when no Endpoints object exists")
	}

	// Empty: Endpoints exists but has no addresses.
	stateEmpty := &model.ClusterState{
		Ingresses: []*networkingv1.Ingress{ing},
		Endpoints: []*corev1.Endpoints{{ObjectMeta: metav1.ObjectMeta{Name: "backend", Namespace: "default"}}},
	}
	if !evaluateIngressSignal(stateEmpty, "ingress.backend.endpointsEmpty") {
		t.Error("expected ingress.backend.endpointsEmpty to match for empty Endpoints")
	}
}

func TestCatalog_IncludesNewKindPatterns(t *testing.T) {
	// Regression guard: DEP-11 promised 10+ new patterns for the new kinds.
	// If any of these IDs disappear, the acceptance criterion regresses.
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher: %v", err)
	}
	want := []string{
		"statefulset-not-ready",
		"statefulset-pvc-binding-stuck",
		"daemonset-node-selector-no-match",
		"daemonset-misscheduled",
		"daemonset-not-fully-ready",
		"job-backoff-limit-exceeded",
		"job-deadline-exceeded",
		"cronjob-suspended",
		"cronjob-never-succeeded",
		"ingress-backend-service-missing",
		"ingress-backend-endpoints-empty",
		"ingress-tls-missing",
		"pvc-pending",
		"pvc-lost",
	}
	have := make(map[string]struct{}, len(m.Patterns()))
	for _, p := range m.Patterns() {
		have[p.ID] = struct{}{}
	}
	for _, id := range want {
		if _, ok := have[id]; !ok {
			t.Errorf("expected pattern catalog to include %q", id)
		}
	}
}
