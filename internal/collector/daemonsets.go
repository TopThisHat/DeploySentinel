package collector

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// collectDaemonSets lists all DaemonSets in namespace.
func (c *Collector) collectDaemonSets(ctx context.Context, namespace string) ([]*appsv1.DaemonSet, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	list, err := c.client.AppsV1().DaemonSets(namespace).List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list daemonsets: %w", err)
	}
	out := make([]*appsv1.DaemonSet, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}
	return out, nil
}

// collectNodes lists all nodes. Used for DaemonSet scheduling correlation
// (matching nodeSelector and tolerations against node labels/taints).
func (c *Collector) collectNodes(ctx context.Context) ([]*corev1.Node, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	list, err := c.client.CoreV1().Nodes().List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	out := make([]*corev1.Node, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}
	return out, nil
}

// daemonSetFindings evaluates desired vs ready vs misscheduled counts and
// correlates nodeSelector/tolerations against known nodes when present.
func daemonSetFindings(state *model.ClusterState) []model.ResourceFinding {
	if len(state.DaemonSets) == 0 {
		return nil
	}
	var out []model.ResourceFinding
	for _, ds := range state.DaemonSets {
		if ds == nil {
			continue
		}
		if finding, ok := diagnoseDaemonSet(ds, state); ok {
			out = append(out, finding)
		}
	}
	return out
}

func diagnoseDaemonSet(ds *appsv1.DaemonSet, state *model.ClusterState) (model.ResourceFinding, bool) {
	desired := ds.Status.DesiredNumberScheduled
	ready := ds.Status.NumberReady
	misscheduled := ds.Status.NumberMisscheduled

	// A selector that matches zero nodes is a config bug, not a healthy state.
	selectorMatchesNoNodes := desired == 0 && hasNodeSelector(ds) && len(state.Nodes) > 0 && !nodeSelectorMatchesAny(ds.Spec.Template.Spec.NodeSelector, state.Nodes)

	if !selectorMatchesNoNodes && ready >= desired && misscheduled == 0 {
		return model.ResourceFinding{}, false
	}

	ref := model.ResourceRef{Kind: "DaemonSet", Namespace: ds.Namespace, Name: ds.Name}
	related := correlatedNodesForDS(ds, state)

	severity := model.SeverityWarningStr
	reason := "daemonset_not_fully_ready"
	summary := fmt.Sprintf("%d/%d ready, %d misscheduled", ready, desired, misscheduled)

	if selectorMatchesNoNodes {
		severity = model.SeverityErrorStr
		reason = "daemonset_node_selector_no_match"
		summary = "nodeSelector matches zero nodes"
	} else if ready == 0 && desired > 0 {
		severity = model.SeverityCriticalStr
	} else if misscheduled > 0 {
		severity = model.SeverityErrorStr
	}

	return model.ResourceFinding{
		Ref:      ref,
		Severity: severity,
		Reason:   reason,
		Summary:  summary,
		Related:  related,
	}, true
}

func hasNodeSelector(ds *appsv1.DaemonSet) bool {
	return len(ds.Spec.Template.Spec.NodeSelector) > 0
}

func nodeSelectorMatchesAny(selector map[string]string, nodes []*corev1.Node) bool {
	if len(selector) == 0 {
		return true
	}
	for _, n := range nodes {
		if n == nil {
			continue
		}
		match := true
		for k, v := range selector {
			if n.Labels[k] != v {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// correlatedNodesForDS returns refs to nodes that match the DS's
// nodeSelector, or all nodes if the selector is empty. Bounded to 10 refs
// to keep finding payloads compact on big clusters.
func correlatedNodesForDS(ds *appsv1.DaemonSet, state *model.ClusterState) []model.ResourceRef {
	if len(state.Nodes) == 0 {
		return nil
	}
	selector := ds.Spec.Template.Spec.NodeSelector
	out := make([]model.ResourceRef, 0, 4)
	for _, n := range state.Nodes {
		if n == nil {
			continue
		}
		if len(selector) > 0 {
			match := true
			for k, v := range selector {
				if n.Labels[k] != v {
					match = false
					break
				}
			}
			if !match {
				continue
			}
		}
		out = append(out, model.ResourceRef{Kind: "Node", Name: n.Name})
		if len(out) >= 10 {
			break
		}
	}
	return out
}
