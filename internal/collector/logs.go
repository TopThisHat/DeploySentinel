package collector

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func (c *Collector) collectServices(ctx context.Context, namespace string, matchLabels map[string]string) ([]model.ServiceInfo, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	services, err := c.client.CoreV1().Services(namespace).List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}

	serviceInfos := make([]model.ServiceInfo, 0)
	for i := range services.Items {
		svc := &services.Items[i]
		if !labelsMatch(svc.Spec.Selector, matchLabels) {
			continue
		}

		var ports []string
		for _, p := range svc.Spec.Ports {
			ports = append(ports, fmt.Sprintf("%s/%d->%d", p.Protocol, p.Port, p.TargetPort.IntValue()))
		}

		serviceInfos = append(serviceInfos, model.ServiceInfo{
			Name:     svc.Name,
			Type:     string(svc.Spec.Type),
			Selector: svc.Spec.Selector,
			Ports:    ports,
		})
	}

	return serviceInfos, nil
}

func labelsMatch(selector, labels map[string]string) bool {
	if len(selector) == 0 {
		return false
	}
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}
