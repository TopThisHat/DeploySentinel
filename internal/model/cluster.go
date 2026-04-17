package model

import (
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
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

	// Additional resource kinds populated by scan mode and targeted
	// collectors (StatefulSet, DaemonSet, Job, CronJob, Ingress, PVC).
	// Each slice is nil when the scan did not request that kind, and empty
	// when the kind was scanned but the namespace returned zero items —
	// callers should not use len() to distinguish the two cases, but the
	// renderer only emits populated sections so the distinction rarely matters.
	StatefulSets []*appsv1.StatefulSet
	DaemonSets   []*appsv1.DaemonSet
	Jobs         []*batchv1.Job
	CronJobs     []*batchv1.CronJob
	Ingresses    []*networkingv1.Ingress
	PVCs         []*corev1.PersistentVolumeClaim
	Endpoints    []*corev1.Endpoints
	Nodes        []*corev1.Node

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

// ResourceRef is a structural pointer to a Kubernetes object used for
// cross-resource correlation (PVC → Pod, Ingress → Service → Endpoints,
// DaemonSet → Node, …). Using a typed ref instead of stringly-typed joins
// lets the matcher and renderer reason about relationships without
// re-parsing free-text object identifiers.
type ResourceRef struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

// String renders the ref in the canonical `kind/namespace/name` form.
// Cluster-scoped resources (Node, PersistentVolume) omit the namespace
// segment so `kind/name` is used.
func (r ResourceRef) String() string {
	if r.Namespace == "" {
		return fmt.Sprintf("%s/%s", r.Kind, r.Name)
	}
	return fmt.Sprintf("%s/%s/%s", r.Kind, r.Namespace, r.Name)
}

// Severity enumerates the scan-finding severities. Ordered high-to-low so
// numeric comparison (stronger = larger) matches intuition.
const (
	SeverityCriticalStr = "critical"
	SeverityErrorStr    = "error"
	SeverityWarningStr  = "warning"
	SeverityInfoStr     = "info"
)

// SeverityRank maps a string severity to a numeric weight used for
// deterministic sort order in scan output. Unknown severities sort last.
func SeverityRank(s string) int {
	switch s {
	case SeverityCriticalStr:
		return 4
	case SeverityErrorStr:
		return 3
	case SeverityWarningStr:
		return 2
	case SeverityInfoStr:
		return 1
	default:
		return 0
	}
}

// ResourceFinding describes a single unhealthy resource detected during a
// scan. Findings are produced by the collectors at gather time (cheap
// heuristics: non-ready replicas, failed jobs, pending PVCs, missing
// endpoints). Patterns can still run afterwards against the aggregated
// ClusterState for deeper, prompt-driven diagnostics.
type ResourceFinding struct {
	Ref      ResourceRef   `json:"ref"`
	Severity string        `json:"severity"`
	Reason   string        `json:"reason"`
	Summary  string        `json:"summary"`
	Related  []ResourceRef `json:"related,omitempty"`
}

// ScanState is the output of CollectScan. It carries the aggregated
// ClusterState (so patterns and prompts still work) plus the per-resource
// findings produced by the unhealthy-detection predicates.
type ScanState struct {
	Timestamp        time.Time         `json:"timestamp"`
	Namespaces       []string          `json:"namespaces"`
	Findings         []ResourceFinding `json:"findings"`
	State            *ClusterState     `json:"-"` // full state, not part of JSON schema
	Partial          bool              `json:"partial,omitempty"`
	CollectionErrors []string          `json:"collection_errors,omitempty"`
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

// RecordErr on ScanState mirrors ClusterState behaviour so scan-time
// failures (e.g. listing a single kind failed) are surfaced without
// aborting the whole scan.
func (s *ScanState) RecordErr(op string, err error) {
	if err == nil {
		return
	}
	s.Partial = true
	s.CollectionErrors = append(s.CollectionErrors, fmt.Sprintf("%s: %v", op, err))
}
