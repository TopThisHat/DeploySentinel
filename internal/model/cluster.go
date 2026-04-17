package model

import (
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
