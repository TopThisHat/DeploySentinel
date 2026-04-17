package collector

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// collectStatefulSets lists all StatefulSets in namespace. The returned
// slice preserves API ordering so ordinal-based reasoning (sts-0 before
// sts-1) stays stable.
func (c *Collector) collectStatefulSets(ctx context.Context, namespace string) ([]*appsv1.StatefulSet, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	list, err := c.client.AppsV1().StatefulSets(namespace).List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list statefulsets: %w", err)
	}
	out := make([]*appsv1.StatefulSet, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}
	return out, nil
}

// statefulSetFindings runs unhealthy-detection predicates over the
// StatefulSets on state and correlates each finding with the PVCs that a
// stuck replica would be waiting on. Returns nil when every STS is healthy.
func statefulSetFindings(state *model.ClusterState) []model.ResourceFinding {
	if len(state.StatefulSets) == 0 {
		return nil
	}
	var out []model.ResourceFinding
	for _, sts := range state.StatefulSets {
		if sts == nil {
			continue
		}
		finding, ok := diagnoseStatefulSet(sts, state)
		if !ok {
			continue
		}
		out = append(out, finding)
	}
	return out
}

// diagnoseStatefulSet returns a single finding for sts when unhealthy.
// The predicate is conservative — a StatefulSet with replicas=0 or with
// all replicas ready is considered healthy, everything else produces a
// finding (severity depends on the gap and how long it's been stuck).
func diagnoseStatefulSet(sts *appsv1.StatefulSet, state *model.ClusterState) (model.ResourceFinding, bool) {
	desired := int32(0)
	if sts.Spec.Replicas != nil {
		desired = *sts.Spec.Replicas
	}
	ready := sts.Status.ReadyReplicas

	if desired == 0 || ready >= desired {
		return model.ResourceFinding{}, false
	}

	ref := model.ResourceRef{Kind: "StatefulSet", Namespace: sts.Namespace, Name: sts.Name}
	related := correlatedPVCsForSTS(sts, state)

	severity := model.SeverityWarningStr
	if ready == 0 {
		severity = model.SeverityCriticalStr
	} else if desired-ready >= desired/2+1 {
		severity = model.SeverityErrorStr
	}

	return model.ResourceFinding{
		Ref:      ref,
		Severity: severity,
		Reason:   "statefulset_not_ready",
		Summary:  fmt.Sprintf("%d/%d replicas ready", ready, desired),
		Related:  related,
	}, true
}

// correlatedPVCsForSTS returns refs for PVCs that belong to this
// StatefulSet (one per volumeClaimTemplate × ordinal). We don't require
// the PVC object to actually exist on state.PVCs — the ref itself is
// enough signal for the prompt/renderer to point at the right thing.
func correlatedPVCsForSTS(sts *appsv1.StatefulSet, state *model.ClusterState) []model.ResourceRef {
	if len(sts.Spec.VolumeClaimTemplates) == 0 {
		return nil
	}
	desired := int32(1)
	if sts.Spec.Replicas != nil {
		desired = *sts.Spec.Replicas
	}
	var out []model.ResourceRef
	for _, vct := range sts.Spec.VolumeClaimTemplates {
		for ord := int32(0); ord < desired; ord++ {
			name := fmt.Sprintf("%s-%s-%d", vct.Name, sts.Name, ord)
			if state != nil && !pvcExists(state, sts.Namespace, name) {
				// Surface the expected PVC name anyway so missing-PVC is visible.
			}
			out = append(out, model.ResourceRef{Kind: "PersistentVolumeClaim", Namespace: sts.Namespace, Name: name})
		}
	}
	return out
}

func pvcExists(state *model.ClusterState, namespace, name string) bool {
	for _, pvc := range state.PVCs {
		if pvc != nil && pvc.Namespace == namespace && pvc.Name == name {
			return true
		}
	}
	return false
}
