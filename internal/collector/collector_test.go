package collector

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

// testDeployment returns a Deployment with a valid selector so that
// LabelSelectorAsSelector does not fail in the collector.
func testDeployment() *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "default"},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app": "x"},
			},
		},
	}
}

// testPod returns a Pod whose labels match the Deployment selector.
func testPod() *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-abc",
			Namespace: "default",
			Labels:    map[string]string{"app": "x"},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "main"}},
		},
	}
}

// testEvent returns a typed Event object for the default namespace.
func testEvent() *corev1.Event {
	return &corev1.Event{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "evt-1",
			Namespace: "default",
		},
		Type:    corev1.EventTypeNormal,
		Reason:  "Scheduled",
		Message: "pod scheduled",
		InvolvedObject: corev1.ObjectReference{
			Kind:      "Pod",
			Name:      "app-abc",
			Namespace: "default",
		},
		Count: 1,
	}
}

func TestCollectDeployment_HappyPath(t *testing.T) {
	client := fake.NewSimpleClientset(testDeployment(), testPod(), testEvent())
	c := NewWithClient(client)

	state, err := c.CollectDeployment(context.Background(), "default", "app")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state == nil {
		t.Fatal("expected non-nil state")
	}
	if state.Partial {
		t.Errorf("expected Partial=false, got true (errors: %v)", state.CollectionErrors)
	}
	if state.Deployment == nil {
		t.Errorf("expected Deployment populated, got nil")
	}
	if got := len(state.Pods); got != 1 {
		t.Errorf("expected 1 pod, got %d", got)
	}
	if got := len(state.Events); got != 1 {
		t.Errorf("expected 1 event, got %d", got)
	}
	if len(state.CollectionErrors) != 0 {
		t.Errorf("expected no collection errors, got %v", state.CollectionErrors)
	}
}

func TestCollectDeployment_MissingDeploymentFails(t *testing.T) {
	client := fake.NewSimpleClientset()
	c := NewWithClient(client)

	state, err := c.CollectDeployment(context.Background(), "default", "app")
	if err == nil {
		t.Fatal("expected non-nil error for missing deployment")
	}
	if state != nil {
		t.Errorf("expected nil state when primary Get fails, got %+v", state)
	}
}

func TestCollectDeployment_PartialOnEventsFailure(t *testing.T) {
	client := fake.NewSimpleClientset(testDeployment(), testPod())
	client.PrependReactor("list", "events", func(action clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("injected events failure")
	})
	c := NewWithClient(client)

	state, err := c.CollectDeployment(context.Background(), "default", "app")
	if err != nil {
		t.Fatalf("unexpected fatal error: %v", err)
	}
	if !state.Partial {
		t.Errorf("expected Partial=true on events list failure")
	}
	if !containsSubstr(state.CollectionErrors, "list events") {
		t.Errorf("expected CollectionErrors to contain 'list events', got %v", state.CollectionErrors)
	}
	if state.Deployment == nil {
		t.Error("expected Deployment still populated despite events failure")
	}
	if len(state.Pods) != 1 {
		t.Errorf("expected pods still collected, got %d", len(state.Pods))
	}
}

func TestCollectDeployment_PartialOnServicesFailure(t *testing.T) {
	client := fake.NewSimpleClientset(testDeployment(), testPod(), testEvent())
	client.PrependReactor("list", "services", func(action clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("injected services failure")
	})
	c := NewWithClient(client)

	state, err := c.CollectDeployment(context.Background(), "default", "app")
	if err != nil {
		t.Fatalf("unexpected fatal error: %v", err)
	}
	if !state.Partial {
		t.Errorf("expected Partial=true on services list failure")
	}
	if !containsSubstr(state.CollectionErrors, "list services") {
		t.Errorf("expected CollectionErrors to contain 'list services', got %v", state.CollectionErrors)
	}
	if state.Deployment == nil {
		t.Error("expected Deployment still populated despite services failure")
	}
	if len(state.Pods) != 1 {
		t.Errorf("expected pods still collected, got %d", len(state.Pods))
	}
	if len(state.Events) != 1 {
		t.Errorf("expected events still collected, got %d", len(state.Events))
	}
}

func TestCollectDeployment_PartialOnPodsFailure(t *testing.T) {
	client := fake.NewSimpleClientset(testDeployment(), testEvent())
	client.PrependReactor("list", "pods", func(action clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("injected pods failure")
	})
	c := NewWithClient(client)

	state, err := c.CollectDeployment(context.Background(), "default", "app")
	if err != nil {
		t.Fatalf("unexpected fatal error: %v", err)
	}
	if !state.Partial {
		t.Errorf("expected Partial=true on pods list failure")
	}
	if !containsSubstr(state.CollectionErrors, "list pods") {
		t.Errorf("expected CollectionErrors to contain 'list pods', got %v", state.CollectionErrors)
	}
	if state.Deployment == nil {
		t.Error("expected Deployment still populated despite pods failure")
	}
	if len(state.Pods) != 0 {
		t.Errorf("expected no pods when list fails, got %d", len(state.Pods))
	}
}

func TestCollectPod_HappyPath(t *testing.T) {
	client := fake.NewSimpleClientset(testPod(), testEvent())
	c := NewWithClient(client)

	state, err := c.CollectPod(context.Background(), "default", "app-abc")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state == nil {
		t.Fatal("expected non-nil state")
	}
	if len(state.Pods) != 1 {
		t.Errorf("expected 1 pod, got %d", len(state.Pods))
	}
	if state.Partial {
		t.Errorf("expected Partial=false, got true (errors: %v)", state.CollectionErrors)
	}
	if len(state.Events) != 1 {
		t.Errorf("expected 1 event, got %d", len(state.Events))
	}
}

func TestCollectPod_MissingPodFails(t *testing.T) {
	client := fake.NewSimpleClientset()
	c := NewWithClient(client)

	state, err := c.CollectPod(context.Background(), "default", "missing")
	if err == nil {
		t.Fatal("expected non-nil error for missing pod")
	}
	if state != nil {
		t.Errorf("expected nil state when primary Get fails, got %+v", state)
	}
}

// TestWithCallTimeout_SetsField verifies two things:
//  1. WithCallTimeout returns the collector for fluent chaining and updates
//     the configured per-call timeout.
//  2. The configured timeout is actually applied to the context used for
//     per-call work: callCtx derives a child context whose deadline is
//     bounded by the configured timeout, independent of the (much longer)
//     parent deadline.
//
// Because this test lives in the same package as the collector, it can
// inspect the unexported callTimeout field and invoke the unexported
// callCtx helper directly rather than relying on the fake client to
// propagate contexts (which it does not).
func TestWithCallTimeout_SetsField(t *testing.T) {
	client := fake.NewSimpleClientset(testDeployment(), testPod(), testEvent())
	c := NewWithClient(client)

	// Chainability and field update.
	if got := c.WithCallTimeout(5 * time.Second); got != c {
		t.Fatalf("WithCallTimeout must return the collector for chaining")
	}
	if c.callTimeout != 5*time.Second {
		t.Errorf("expected callTimeout=5s, got %v", c.callTimeout)
	}

	// The derived per-call context's deadline must reflect the configured
	// timeout, not the parent's much-longer deadline.
	parentCtx, parentCancel := context.WithTimeout(context.Background(), time.Hour)
	defer parentCancel()
	callCtx, callCancel := c.callCtx(parentCtx)
	defer callCancel()

	deadline, ok := callCtx.Deadline()
	if !ok {
		t.Fatal("expected derived context to have a deadline")
	}
	if until := time.Until(deadline); until > 6*time.Second || until < time.Second {
		t.Errorf("expected per-call deadline ~5s from now, got %v", until)
	}

	// End-to-end: a short per-call timeout plus a reactor that sleeps past
	// that timeout should not keep the overall call from completing
	// promptly. The fake client's reactor does not observe ctx cancellation
	// directly, but CollectDeployment should still complete in roughly the
	// reactor sleep time (tens of ms) rather than approaching any large
	// parent budget. We also verify the primary Get reactor was exercised.
	var getInvocations atomic.Int32
	client.PrependReactor("get", "deployments", func(_ clienttesting.Action) (bool, runtime.Object, error) {
		getInvocations.Add(1)
		return false, nil, nil // fall through to tracker
	})
	var listInvocations atomic.Int32
	client.PrependReactor("list", "pods", func(_ clienttesting.Action) (bool, runtime.Object, error) {
		listInvocations.Add(1)
		time.Sleep(20 * time.Millisecond)
		return true, nil, errors.New("synthetic list failure")
	})

	c.WithCallTimeout(50 * time.Millisecond)

	start := time.Now()
	state, err := c.CollectDeployment(context.Background(), "default", "app")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("unexpected fatal error: %v", err)
	}
	if state == nil {
		t.Fatal("expected state")
	}
	if elapsed > 2*time.Second {
		t.Errorf("expected call to return promptly under short per-call timeout, took %v", elapsed)
	}
	if getInvocations.Load() == 0 {
		t.Error("expected primary Get reactor to be invoked")
	}
	if listInvocations.Load() == 0 {
		t.Error("expected list-pods reactor to be invoked")
	}
	// The synthetic list failure must surface as a partial-collection error.
	if !state.Partial {
		t.Error("expected Partial=true when list pods fails")
	}
	if !containsSubstr(state.CollectionErrors, "list pods") {
		t.Errorf("expected 'list pods' in CollectionErrors, got %v", state.CollectionErrors)
	}
}

// containsSubstr returns true if any entry in errs contains sub.
func containsSubstr(errs []string, sub string) bool {
	for _, e := range errs {
		if strings.Contains(e, sub) {
			return true
		}
	}
	return false
}
