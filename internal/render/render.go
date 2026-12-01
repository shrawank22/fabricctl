// Package render defines the deployment-manifest renderer interface. The node templates and
// NodeSpec builders know nothing about Compose; adding a Kubernetes/OpenShift renderer means
// implementing Renderer, not touching node configuration.
package render

import "github.com/your-org/fabricctl/internal/nodespec"

// Target is one deployment unit: a host (compose project) or, later, a namespace.
type Target struct {
	Network string
	Host    string
	Project string
	Nodes   []nodespec.NodeSpec
}

// Renderer turns NodeSpecs into a manifest for one target.
type Renderer interface {
	Name() string
	Render(t Target) ([]byte, error)
}
