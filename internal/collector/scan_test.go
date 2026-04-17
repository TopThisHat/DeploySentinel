package collector

import (
	"context"
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func namespace(name string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
}

func ptrInt32(v int32) *int32 { return &v }
func ptrBool(v bool) *bool    { return &v }

func statefulSet(name string, desired, ready int32, withPVC bool) *appsv1.StatefulSet {
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec: appsv1.StatefulSetSpec{
			Replicas:    ptrInt32(desired),
			ServiceName: name + "-headless",
		},
		Status: appsv1.StatefulSetStatus{ReadyReplicas: ready},
	}
	if withPVC {
		sts.Spec.VolumeClaimTemplates = []corev1.PersistentVolumeClaim{
			{ObjectMeta: metav1.ObjectMeta{Name: "data"}},
		}
	}
	return sts
}

func daemonSet(name string, desired, ready, misscheduled int32, nodeSelector map[string]string) *appsv1.DaemonSet {
	return &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec: appsv1.DaemonSetSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{NodeSelector: nodeSelector},
			},
		},
		Status: appsv1.DaemonSetStatus{
			DesiredNumberScheduled: desired,
			NumberReady:            ready,
			NumberMisscheduled:     misscheduled,
		},
	}
}

func node(name string, labels map[string]string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
	}
}

func failedJob(name, reason string) *batchv1.Job {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec:       batchv1.JobSpec{BackoffLimit: ptrInt32(6)},
		Status: batchv1.JobStatus{
			Conditions: []batchv1.JobCondition{{
				Type:    batchv1.JobFailed,
				Status:  "True",
				Reason:  reason,
				Message: "job failed: " + reason,
			}},
		},
	}
}

func suspendedCronJob(name string) *batchv1.CronJob {
	return &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec:       batchv1.CronJobSpec{Suspend: ptrBool(true), Schedule: "*/5 * * * *"},
	}
}

func pendingPVC(name string) *corev1.PersistentVolumeClaim {
	return &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
}

func ingress(name, backend string) *networkingv1.Ingress {
	pathType := networkingv1.PathTypePrefix
	return &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{{
				Host: "example.com",
				IngressRuleValue: networkingv1.IngressRuleValue{
					HTTP: &networkingv1.HTTPIngressRuleValue{
						Paths: []networkingv1.HTTPIngressPath{{
							Path:     "/",
							PathType: &pathType,
							Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
								Name: backend,
								Port: networkingv1.ServiceBackendPort{Number: 80},
							}},
						}},
					},
				},
			}},
		},
	}
}

func emptyEndpoints(name string) *corev1.Endpoints {
	return &corev1.Endpoints{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
	}
}

func TestDiagnoseStatefulSet_UnhealthyEmitsFinding(t *testing.T) {
	state := &model.ClusterState{
		StatefulSets: []*appsv1.StatefulSet{statefulSet("db", 3, 1, true)},
	}
	findings := statefulSetFindings(state)
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
	if findings[0].Reason != "statefulset_not_ready" {
		t.Errorf("expected reason=statefulset_not_ready, got %q", findings[0].Reason)
	}
	// desired=3 ready=1 → error severity (>half missing)
	if findings[0].Severity != model.SeverityErrorStr {
		t.Errorf("expected severity=error, got %q", findings[0].Severity)
	}
	if len(findings[0].Related) != 3 {
		t.Errorf("expected 3 correlated PVC refs for 3 replicas, got %d", len(findings[0].Related))
	}
}

func TestDiagnoseStatefulSet_AllReadySkipsFinding(t *testing.T) {
	state := &model.ClusterState{
		StatefulSets: []*appsv1.StatefulSet{statefulSet("db", 2, 2, false)},
	}
	if findings := statefulSetFindings(state); len(findings) != 0 {
		t.Errorf("expected no findings for fully-ready STS, got %+v", findings)
	}
}

func TestDiagnoseStatefulSet_ZeroReadyIsCritical(t *testing.T) {
	state := &model.ClusterState{
		StatefulSets: []*appsv1.StatefulSet{statefulSet("db", 3, 0, false)},
	}
	f := statefulSetFindings(state)
	if len(f) != 1 || f[0].Severity != model.SeverityCriticalStr {
		t.Fatalf("expected one critical finding, got %+v", f)
	}
}

func TestDiagnoseDaemonSet_NodeSelectorNoMatch(t *testing.T) {
	state := &model.ClusterState{
		DaemonSets: []*appsv1.DaemonSet{daemonSet("agent", 0, 0, 0, map[string]string{"gpu": "true"})},
		Nodes:      []*corev1.Node{node("worker-1", map[string]string{"role": "worker"})},
	}
	findings := daemonSetFindings(state)
	if len(findings) != 1 {
		t.Fatalf("expected 1 DS finding, got %d", len(findings))
	}
	if findings[0].Reason != "daemonset_node_selector_no_match" {
		t.Errorf("expected reason=daemonset_node_selector_no_match, got %q", findings[0].Reason)
	}
}

func TestDiagnoseDaemonSet_MisscheduledIsError(t *testing.T) {
	state := &model.ClusterState{
		DaemonSets: []*appsv1.DaemonSet{daemonSet("agent", 3, 2, 1, nil)},
	}
	findings := daemonSetFindings(state)
	if len(findings) != 1 {
		t.Fatalf("expected 1 DS finding, got %d", len(findings))
	}
	if findings[0].Severity != model.SeverityErrorStr {
		t.Errorf("expected severity=error for misscheduled>0, got %q", findings[0].Severity)
	}
}

func TestDiagnoseJob_BackoffLimitExceeded(t *testing.T) {
	state := &model.ClusterState{
		Jobs: []*batchv1.Job{failedJob("migrate", "BackoffLimitExceeded")},
	}
	findings := jobFindings(state)
	if len(findings) != 1 {
		t.Fatalf("expected 1 job finding, got %d", len(findings))
	}
	if findings[0].Reason != "job_backoff_limit_exceeded" {
		t.Errorf("expected reason=job_backoff_limit_exceeded, got %q", findings[0].Reason)
	}
}

func TestDiagnoseCronJob_SuspendedIsWarning(t *testing.T) {
	state := &model.ClusterState{
		CronJobs: []*batchv1.CronJob{suspendedCronJob("nightly")},
	}
	findings := cronJobFindings(state)
	if len(findings) != 1 {
		t.Fatalf("expected 1 cronjob finding, got %d", len(findings))
	}
	if findings[0].Severity != model.SeverityWarningStr {
		t.Errorf("expected severity=warning for suspended cron, got %q", findings[0].Severity)
	}
}

func TestDiagnosePVC_PendingIsError(t *testing.T) {
	state := &model.ClusterState{
		PVCs: []*corev1.PersistentVolumeClaim{pendingPVC("data-db-0")},
	}
	findings := pvcFindings(state)
	if len(findings) != 1 || findings[0].Reason != "pvc_pending" {
		t.Fatalf("expected 1 pvc_pending finding, got %+v", findings)
	}
}

func TestDiagnoseIngress_MissingBackendService(t *testing.T) {
	state := &model.ClusterState{
		Ingresses: []*networkingv1.Ingress{ingress("app", "app-svc")},
		Endpoints: nil, // no Endpoints for app-svc → missing
	}
	findings := ingressFindings(state)
	if len(findings) != 1 {
		t.Fatalf("expected 1 ingress finding, got %d", len(findings))
	}
	if findings[0].Reason != "ingress_backend_service_missing" {
		t.Errorf("expected reason=ingress_backend_service_missing, got %q", findings[0].Reason)
	}
}

func TestDiagnoseIngress_EmptyEndpoints(t *testing.T) {
	state := &model.ClusterState{
		Ingresses: []*networkingv1.Ingress{ingress("app", "app-svc")},
		Endpoints: []*corev1.Endpoints{emptyEndpoints("app-svc")},
	}
	findings := ingressFindings(state)
	if len(findings) != 1 {
		t.Fatalf("expected 1 ingress finding, got %d", len(findings))
	}
	if findings[0].Reason != "ingress_backend_endpoints_empty" {
		t.Errorf("expected reason=ingress_backend_endpoints_empty, got %q", findings[0].Reason)
	}
}

func TestDiagnoseScanPod_RestartCountFlagsCrashloop(t *testing.T) {
	// Crashlooping pod that's currently in Running phase between restarts.
	// The Waiting check would miss it; the restart-count check must catch it.
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "crashloop-x", Namespace: "default"},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         "app",
				RestartCount: 5,
				State:        corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				LastTerminationState: corev1.ContainerState{
					Terminated: &corev1.ContainerStateTerminated{
						ExitCode: 1,
						Reason:   "Error",
					},
				},
			}},
		},
	}
	finding, ok := diagnoseScanPod(pod)
	if !ok {
		t.Fatal("expected restart-count crashloop pod to be flagged")
	}
	if finding.Reason != "container_restarting" {
		t.Errorf("reason=%q, want container_restarting", finding.Reason)
	}
	if !podLooksUnhealthy(pod) {
		t.Error("podLooksUnhealthy should keep this pod for downstream checks")
	}
}

func TestDiagnoseScanPod_LowRestartHealthyExit_NotFlagged(t *testing.T) {
	// Two restarts with last-exit=0 (e.g. an init container that completed
	// then the main container restarted once cleanly) is below threshold and
	// has no error signal — should not be flagged.
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "fine-x", Namespace: "default"},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         "app",
				RestartCount: 2,
				State:        corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				LastTerminationState: corev1.ContainerState{
					Terminated: &corev1.ContainerStateTerminated{ExitCode: 0},
				},
			}},
		},
	}
	if _, ok := diagnoseScanPod(pod); ok {
		t.Error("clean-exit low-restart pod should not be flagged")
	}
	if podLooksUnhealthy(pod) {
		t.Error("clean-exit low-restart pod should not be considered unhealthy")
	}
}

func TestSortFindings_DeterministicOrder(t *testing.T) {
	findings := []model.ResourceFinding{
		{Ref: model.ResourceRef{Kind: "Pod", Name: "a"}, Severity: model.SeverityWarningStr},
		{Ref: model.ResourceRef{Kind: "StatefulSet", Name: "b"}, Severity: model.SeverityCriticalStr},
		{Ref: model.ResourceRef{Kind: "Pod", Name: "z"}, Severity: model.SeverityCriticalStr},
		{Ref: model.ResourceRef{Kind: "DaemonSet", Name: "c"}, Severity: model.SeverityErrorStr},
	}
	sortFindings(findings)

	if findings[0].Ref.Name != "b" {
		t.Errorf("expected critical STS first, got %s/%s", findings[0].Ref.Kind, findings[0].Ref.Name)
	}
	if findings[1].Ref.Kind != "Pod" || findings[1].Severity != model.SeverityCriticalStr {
		t.Errorf("expected critical Pod second, got %+v", findings[1])
	}
	if findings[2].Ref.Kind != "DaemonSet" {
		t.Errorf("expected error DaemonSet third, got %+v", findings[2])
	}
	if findings[3].Ref.Kind != "Pod" || findings[3].Severity != model.SeverityWarningStr {
		t.Errorf("expected warning Pod last, got %+v", findings[3])
	}
}

func TestCollectScan_EndToEnd(t *testing.T) {
	client := fake.NewSimpleClientset(
		statefulSet("db", 2, 0, true),
		daemonSet("agent", 3, 1, 1, nil),
		failedJob("migrate", "BackoffLimitExceeded"),
		pendingPVC("data-db-0"),
		ingress("app", "app-svc"),
	)
	c := NewWithClient(client)

	scan, err := c.CollectScan(context.Background(), "default", ScanOptions{QPS: 100, Concurrency: 4})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if scan == nil {
		t.Fatal("expected non-nil scan state")
	}
	if len(scan.Findings) < 4 {
		t.Fatalf("expected at least 4 findings, got %d: %+v", len(scan.Findings), scan.Findings)
	}
	// First finding must be critical (STS with 0 ready / desired=2) — our
	// sort order puts critical before error, and kindPriority puts STS
	// above Pod at equal severity.
	if scan.Findings[0].Severity != model.SeverityCriticalStr {
		t.Errorf("expected first finding critical, got %q", scan.Findings[0].Severity)
	}
	// Scan should not be partial when all lists succeed against the fake.
	if scan.Partial {
		t.Errorf("unexpected Partial=true: %v", scan.CollectionErrors)
	}
}

func TestCollectScan_PartialOnListFailure(t *testing.T) {
	client := fake.NewSimpleClientset(
		daemonSet("agent", 2, 0, 0, nil),
	)
	client.PrependReactor("list", "jobs", func(_ clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("injected jobs list failure")
	})
	c := NewWithClient(client)

	scan, err := c.CollectScan(context.Background(), "default", ScanOptions{QPS: 100, Concurrency: 4})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !scan.Partial {
		t.Error("expected Partial=true when jobs list fails")
	}
	if !scanErrorsContain(scan.CollectionErrors, "jobs") {
		t.Errorf("expected CollectionErrors to mention 'jobs', got %v", scan.CollectionErrors)
	}
	// DaemonSet finding should still be present despite jobs failure.
	foundDS := false
	for _, f := range scan.Findings {
		if f.Ref.Kind == "DaemonSet" {
			foundDS = true
			break
		}
	}
	if !foundDS {
		t.Error("expected DaemonSet finding despite jobs failure")
	}
}

func TestCollectScanAllNamespaces_ListsMultiple(t *testing.T) {
	client := fake.NewSimpleClientset(
		namespace("default"),
		namespace("kube-system"),
		pendingPVC("data"),
	)
	c := NewWithClient(client)
	scan, err := c.CollectScanAllNamespaces(context.Background(), ScanOptions{QPS: 100, Concurrency: 4})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(scan.Namespaces) != 2 {
		t.Errorf("expected 2 namespaces scanned, got %d", len(scan.Namespaces))
	}
}

func scanErrorsContain(errs []string, sub string) bool {
	for _, e := range errs {
		if len(e) > 0 && (containsSubstrFold(e, sub)) {
			return true
		}
	}
	return false
}

func containsSubstrFold(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
