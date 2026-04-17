package collector

import (
	"context"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

type Collector struct {
	client    kubernetes.Interface
	logLines  int64
	maxEvents int
}

func New(kubeconfig string) (*Collector, error) {
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("failed to build kubeconfig: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create kubernetes client: %w", err)
	}

	return &Collector{
		client:    clientset,
		logLines:  100,
		maxEvents: 50,
	}, nil
}

func (c *Collector) CollectDeployment(ctx context.Context, namespace, name string) (*model.ClusterState, error) {
	state := &model.ClusterState{
		Namespace:  namespace,
		TargetKind: "Deployment",
		TargetName: name,
		Timestamp:  time.Now(),
	}

	deploy, err := c.client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment %s/%s: %w", namespace, name, err)
	}
	state.Deployment = deploy

	selector, err := metav1.LabelSelectorAsSelector(deploy.Spec.Selector)
	if err != nil {
		return nil, fmt.Errorf("failed to parse selector: %w", err)
	}

	pods, err := c.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: selector.String(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list pods: %w", err)
	}

	state.Pods, err = c.collectPodDetails(ctx, namespace, pods)
	if err != nil {
		return nil, err
	}

	state.Events, err = c.collectEvents(ctx, namespace)
	if err != nil {
		return nil, err
	}

	state.Services, err = c.collectServices(ctx, namespace, deploy.Spec.Selector.MatchLabels)
	if err != nil {
		return nil, err
	}

	return state, nil
}

func (c *Collector) CollectPod(ctx context.Context, namespace, name string) (*model.ClusterState, error) {
	state := &model.ClusterState{
		Namespace:  namespace,
		TargetKind: "Pod",
		TargetName: name,
		Timestamp:  time.Now(),
	}

	pod, err := c.client.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get pod %s/%s: %w", namespace, name, err)
	}

	logs, err := c.collectPodLogs(ctx, namespace, name, pod)
	if err != nil {
		logs = map[string]string{"error": fmt.Sprintf("failed to collect logs: %v", err)}
	}

	state.Pods = []model.PodInfo{{Pod: pod, Logs: logs}}

	state.Events, err = c.collectEvents(ctx, namespace)
	if err != nil {
		return nil, err
	}

	return state, nil
}
