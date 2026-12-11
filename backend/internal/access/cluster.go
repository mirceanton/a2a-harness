package access

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

var (
	policyGVR  = schema.GroupVersionResource{Group: "agentgateway.dev", Version: "v1alpha1", Resource: "agentgatewaypolicies"}
	backendGVR = schema.GroupVersionResource{Group: "agentgateway.dev", Version: "v1alpha1", Resource: "agentgatewaybackends"}
	modelGVR   = schema.GroupVersionResource{Group: "agentgateway.dev", Version: "v1alpha1", Resource: "agentgatewaymodels"}
	routeGVR   = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
)

// ClusterReader reads the gateway configuration with a dynamic client (no
// generated AgentGateway types needed). Objects are listed cluster-wide: the
// reference config lives in ai-system, but nothing here assumes a namespace.
type ClusterReader struct {
	client dynamic.Interface
}

// NewClusterReader builds the reader from a kubeconfig path, or the in-cluster
// service account when path is empty (HARNESS_KUBECONFIG selects it in dev).
func NewClusterReader(kubeconfig string) (*ClusterReader, error) {
	var cfg *rest.Config
	var err error
	if kubeconfig == "" {
		cfg, err = rest.InClusterConfig()
	} else {
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
	}
	if err != nil {
		return nil, fmt.Errorf("cluster config (set HARNESS_KUBECONFIG for local development): %w", err)
	}
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("dynamic client: %w", err)
	}
	return &ClusterReader{client: client}, nil
}

// NewClusterReaderFromClient wraps an existing dynamic client (the fake
// client in tests).
func NewClusterReaderFromClient(client dynamic.Interface) *ClusterReader {
	return &ClusterReader{client: client}
}

func (r *ClusterReader) Read(ctx context.Context) (*Objects, error) {
	out := &Objects{}
	lists := []struct {
		gvr schema.GroupVersionResource
		put func(*unstructured.UnstructuredList)
	}{
		{policyGVR, func(l *unstructured.UnstructuredList) { out.Policies = l.Items }},
		{backendGVR, func(l *unstructured.UnstructuredList) { out.Backends = l.Items }},
		{modelGVR, func(l *unstructured.UnstructuredList) { out.Models = l.Items }},
		{routeGVR, func(l *unstructured.UnstructuredList) { out.Routes = l.Items }},
	}
	for _, l := range lists {
		list, err := r.client.Resource(l.gvr).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", l.gvr.Resource, err)
		}
		l.put(list)
	}
	return out, nil
}
