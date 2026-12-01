// Package compose renders NodeSpecs into a Docker Compose v2 project, one per host.
package compose

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/your-org/fabricctl/internal/nodespec"
	"github.com/your-org/fabricctl/internal/render"
)

type Renderer struct{}

var _ render.Renderer = Renderer{}

func (Renderer) Name() string { return "compose" }

func (Renderer) Render(t render.Target) ([]byte, error) {
	nodes := append([]nodespec.NodeSpec(nil), t.Nodes...)
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Service < nodes[j].Service })
	seen := map[string]bool{}
	volumes := map[string]bool{}
	for _, n := range nodes {
		if seen[n.Service] {
			return nil, fmt.Errorf("duplicate service %q on host %s", n.Service, t.Host)
		}
		seen[n.Service] = true
		for _, m := range n.Mounts {
			if !strings.HasPrefix(m.Source, "/") {
				volumes[m.Source] = true
			}
		}
	}
	vols := make([]string, 0, len(volumes))
	for v := range volumes {
		vols = append(vols, v)
	}
	sort.Strings(vols)
	out, err := nodespec.Execute("compose/compose.yaml.tmpl", map[string]any{
		"Network": t.Network, "Host": t.Host, "Project": t.Project, "Services": nodes, "Volumes": vols,
	})
	if err != nil {
		return nil, err
	}
	// Guard against template mistakes: the output must be valid YAML.
	var probe map[string]any
	if err := yaml.Unmarshal(out, &probe); err != nil {
		return nil, fmt.Errorf("rendered compose file for %s is invalid YAML: %w", t.Host, err)
	}
	return out, nil
}
