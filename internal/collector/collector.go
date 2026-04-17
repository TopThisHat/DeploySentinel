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

// DefaultCallTimeout bounds any single Kubernetes API call. The overall
// diagnose context still applies; this ensures one slow call can't consume
// the entire budget (e.g., a stalled log stream).
const DefaultCallTimeout = 10 * time.Second

type Collector struct {
	client      kubernetes.Interface
	logLines    int64
	maxEvents   int
	callTimeout time.Duration
}

func New(kubeconfig string) (*Collector, error) {
	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("failed to build kubeconfig: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create kubernetes client: %w", err)
	}

	return NewWithClient(clientset), nil
}

// NewWithClient constructs a Collector with an injected client. Primarily
// useful for tests that use a fake clientset.
func NewWithClient(client kubernetes.Interface) *Collector {
	return &Collector{
		client:      client,
		logLines:    100,
		maxEvents:   50,
		callTimeout: DefaultCallTimeout,
	}
}

// WithCallTimeout overrides the per-call timeout. Useful in tests.
func (c *Collector) WithCallTimeout(d time.Duration) *Collector {
	c.callTimeout = d
	return c
}

// callCtx returns a context bounded by the collector's per-call timeout,
// inheriting cancellation from the parent so the overall deadline still applies.
func (c *Collector) callCtx(parent context.Context) (context.Context, context.CancelFunc) {
	if c.callTimeout <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, c.callTimeout)
}

// CollectDeployment gathers a best-effort snapshot for a Deployment. The
// Deployment fetch itself is required; all other collection calls are
// best-effort and recorded as CollectionErrors when they fail.
func (c *Collector) CollectDeployment(ctx context.Context, namespace, name string) (*model.ClusterState, error) {
	state := &model.ClusterState{
		Namespace:  namespace,
		TargetKind: "Deployment",
		TargetName: name,
		Timestamp:  time.Now(),
	}

	deployCtx, deployCancel := c.callCtx(ctx)
	deploy, err := c.client.AppsV1().Deployments(namespace).Get(deployCtx, name, metav1.GetOptions{})
	deployCancel()
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment %s/%s: %w", namespace, name, err)
	}
	state.Deployment = deploy

	selector, err := metav1.LabelSelectorAsSelector(deploy.Spec.Selector)
	if err != nil {
		return nil, fmt.Errorf("failed to parse selector: %w", err)
	}

	podsCtx, podsCancel := c.callCtx(ctx)
	pods, err := c.client.CoreV1().Pods(namespace).List(podsCtx, metav1.ListOptions{
		LabelSelector: selector.String(),
	})
	podsCancel()
	if err != nil {
		state.RecordErr("list pods", err)
	} else {
		state.Pods = c.collectPodDetails(ctx, namespace, pods, state)
	}

	if events, eerr := c.collectEvents(ctx, namespace); eerr != nil {
		state.RecordErr("list events", eerr)
	} else {
		state.Events = events
	}

	if services, serr := c.collectServices(ctx, namespace, deploy.Spec.Selector.MatchLabels); serr != nil {
		state.RecordErr("list services", serr)
	} else {
		state.Services = services
	}

	return state, nil
}

// CollectPod gathers a best-effort snapshot centered on a single Pod.
func (c *Collector) CollectPod(ctx context.Context, namespace, name string) (*model.ClusterState, error) {
	state := &model.ClusterState{
		Namespace:  namespace,
		TargetKind: "Pod",
		TargetName: name,
		Timestamp:  time.Now(),
	}

	podCtx, podCancel := c.callCtx(ctx)
	pod, err := c.client.CoreV1().Pods(namespace).Get(podCtx, name, metav1.GetOptions{})
	podCancel()
	if err != nil {
		return nil, fmt.Errorf("failed to get pod %s/%s: %w", namespace, name, err)
	}

	logs, lerr := c.collectPodLogs(ctx, namespace, name, pod)
	if lerr != nil {
		logs = map[string]string{"error": fmt.Sprintf("failed to collect logs: %v", lerr)}
		state.RecordErr(fmt.Sprintf("collect logs for pod %s", name), lerr)
	}
	state.Pods = []model.PodInfo{{Pod: pod, Logs: logs}}

	if events, eerr := c.collectEvents(ctx, namespace); eerr != nil {
		state.RecordErr("list events", eerr)
	} else {
		state.Events = events
	}

	return state, nil
}
