package collector

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// collectPVCs lists all PersistentVolumeClaims in namespace.
func (c *Collector) collectPVCs(ctx context.Context, namespace string) ([]*corev1.PersistentVolumeClaim, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	list, err := c.client.CoreV1().PersistentVolumeClaims(namespace).List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pvcs: %w", err)
	}
	out := make([]*corev1.PersistentVolumeClaim, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}
	return out, nil
}

func pvcFindings(state *model.ClusterState) []model.ResourceFinding {
	if len(state.PVCs) == 0 {
		return nil
	}
	var out []model.ResourceFinding
	for _, pvc := range state.PVCs {
		if pvc == nil {
			continue
		}
		if finding, ok := diagnosePVC(pvc); ok {
			out = append(out, finding)
		}
	}
	return out
}

func diagnosePVC(pvc *corev1.PersistentVolumeClaim) (model.ResourceFinding, bool) {
	ref := model.ResourceRef{Kind: "PersistentVolumeClaim", Namespace: pvc.Namespace, Name: pvc.Name}

	switch pvc.Status.Phase {
	case corev1.ClaimBound:
		return model.ResourceFinding{}, false
	case corev1.ClaimLost:
		return model.ResourceFinding{
			Ref:      ref,
			Severity: model.SeverityCriticalStr,
			Reason:   "pvc_lost",
			Summary:  "bound PV was lost",
		}, true
	case corev1.ClaimPending:
		reason := "pvc_pending"
		summary := "pending binding"
		if sc := pvc.Spec.StorageClassName; sc != nil && *sc != "" {
			summary = fmt.Sprintf("pending binding (storageClass=%s)", *sc)
		}
		// The provisioner records events on the PVC; their reasons are
		// matched by patterns (ProvisioningFailed, WaitForFirstConsumer).
		// Keep the finding severity at error — pending is normal only
		// briefly, any scan that sees it is worth flagging.
		return model.ResourceFinding{
			Ref:      ref,
			Severity: model.SeverityErrorStr,
			Reason:   reason,
			Summary:  summary,
		}, true
	default:
		return model.ResourceFinding{}, false
	}
}
