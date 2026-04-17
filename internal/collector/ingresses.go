package collector

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// collectIngresses lists all Ingresses in namespace.
func (c *Collector) collectIngresses(ctx context.Context, namespace string) ([]*networkingv1.Ingress, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	list, err := c.client.NetworkingV1().Ingresses(namespace).List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list ingresses: %w", err)
	}
	out := make([]*networkingv1.Ingress, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}
	return out, nil
}

// collectEndpoints lists all Endpoints in namespace. Used to correlate
// Ingress → Service → Endpoints so a "backend has zero ready endpoints"
// finding can be produced without a second round trip.
func (c *Collector) collectEndpoints(ctx context.Context, namespace string) ([]*corev1.Endpoints, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	list, err := c.client.CoreV1().Endpoints(namespace).List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list endpoints: %w", err)
	}
	out := make([]*corev1.Endpoints, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}
	return out, nil
}

func ingressFindings(state *model.ClusterState) []model.ResourceFinding {
	if len(state.Ingresses) == 0 {
		return nil
	}
	var out []model.ResourceFinding
	for _, ing := range state.Ingresses {
		if ing == nil {
			continue
		}
		findings := diagnoseIngress(ing, state)
		out = append(out, findings...)
	}
	return out
}

// diagnoseIngress can emit multiple findings for one Ingress — e.g. one
// missing backend + one stale TLS cert. Each finding points at the exact
// backend/service combo so the prompt can surface it.
func diagnoseIngress(ing *networkingv1.Ingress, state *model.ClusterState) []model.ResourceFinding {
	ref := model.ResourceRef{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}
	var out []model.ResourceFinding

	backends := collectBackendServices(ing)
	for _, backend := range backends {
		svcRef := model.ResourceRef{Kind: "Service", Namespace: ing.Namespace, Name: backend}
		ep := findEndpoints(state, ing.Namespace, backend)
		switch {
		case ep == nil:
			out = append(out, model.ResourceFinding{
				Ref:      ref,
				Severity: model.SeverityErrorStr,
				Reason:   "ingress_backend_service_missing",
				Summary:  fmt.Sprintf("backend service %q has no Endpoints resource", backend),
				Related:  []model.ResourceRef{svcRef},
			})
		case endpointSubsetsEmpty(ep):
			out = append(out, model.ResourceFinding{
				Ref:      ref,
				Severity: model.SeverityErrorStr,
				Reason:   "ingress_backend_endpoints_empty",
				Summary:  fmt.Sprintf("backend service %q has zero ready endpoints", backend),
				Related:  []model.ResourceRef{svcRef},
			})
		}
	}
	return out
}

func collectBackendServices(ing *networkingv1.Ingress) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(name string) {
		if name == "" {
			return
		}
		if _, dup := seen[name]; dup {
			return
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	if ing.Spec.DefaultBackend != nil && ing.Spec.DefaultBackend.Service != nil {
		add(ing.Spec.DefaultBackend.Service.Name)
	}
	for _, rule := range ing.Spec.Rules {
		if rule.HTTP == nil {
			continue
		}
		for _, path := range rule.HTTP.Paths {
			if path.Backend.Service != nil {
				add(path.Backend.Service.Name)
			}
		}
	}
	return out
}

func findEndpoints(state *model.ClusterState, namespace, name string) *corev1.Endpoints {
	for _, ep := range state.Endpoints {
		if ep != nil && ep.Namespace == namespace && ep.Name == name {
			return ep
		}
	}
	return nil
}

func endpointSubsetsEmpty(ep *corev1.Endpoints) bool {
	for _, s := range ep.Subsets {
		if len(s.Addresses) > 0 {
			return false
		}
	}
	return true
}
