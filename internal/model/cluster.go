package model

import (
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

type ClusterState struct {
	Namespace  string
	TargetKind string
	TargetName string

	Deployment *appsv1.Deployment
	Pods       []PodInfo
	Events     []EventInfo
	Services   []ServiceInfo
	Timestamp  time.Time

	// Partial indicates that one or more collection calls failed and the
	// state below represents a best-effort view rather than a complete snapshot.
	Partial bool
	// CollectionErrors lists non-fatal errors encountered during collection.
	// Populated alongside Partial. Safe to surface in diagnostics and logs.
	CollectionErrors []string
}

type PodInfo struct {
	Pod  *corev1.Pod
	Logs map[string]string // container name -> log output
}

type EventInfo struct {
	Type      string
	Reason    string
	Message   string
	Object    string
	Count     int32
	FirstSeen time.Time
	LastSeen  time.Time
}

type ServiceInfo struct {
	Name     string
	Type     string
	Selector map[string]string
	Ports    []string
}

// RecordErr marks the state as partial and appends a structured error
// description of the failed collection call.
func (s *ClusterState) RecordErr(op string, err error) {
	if err == nil {
		return
	}
	s.Partial = true
	s.CollectionErrors = append(s.CollectionErrors, fmt.Sprintf("%s: %v", op, err))
}
