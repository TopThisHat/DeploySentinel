package collector

import (
	"context"
	"fmt"
	"sort"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

func (c *Collector) collectEvents(ctx context.Context, namespace string) ([]model.EventInfo, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	events, err := c.client.CoreV1().Events(namespace).List(callCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to list events: %w", err)
	}

	sort.Slice(events.Items, func(i, j int) bool {
		return events.Items[i].LastTimestamp.After(events.Items[j].LastTimestamp.Time)
	})

	limit := c.maxEvents
	if len(events.Items) < limit {
		limit = len(events.Items)
	}

	eventInfos := make([]model.EventInfo, 0, limit)
	for i := range events.Items[:limit] {
		e := &events.Items[i]
		eventInfos = append(eventInfos, model.EventInfo{
			Type:      e.Type,
			Reason:    e.Reason,
			Message:   e.Message,
			Object:    fmt.Sprintf("%s/%s", e.InvolvedObject.Kind, e.InvolvedObject.Name),
			Count:     e.Count,
			FirstSeen: e.FirstTimestamp.Time,
			LastSeen:  e.LastTimestamp.Time,
		})
	}

	return eventInfos, nil
}
