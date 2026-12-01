package engine

import (
	"context"
	"fmt"
	"path"
	"sort"

	root "github.com/your-org/fabricctl"
	"github.com/your-org/fabricctl/internal/host"
	"github.com/your-org/fabricctl/internal/nodespec"
	"github.com/your-org/fabricctl/internal/state"
)

const monitoringOrg = "monitoring"

func (e *Engine) monitoringDir() string {
	h := e.Hosts[e.Net.Monitoring.Host]
	return path.Join(h.DataDir(), "monitoring")
}

// resolveMonitoring places Prometheus and Grafana when monitoring is enabled.
func (e *Engine) resolveMonitoring(ensure func(kind state.NodeKind, org, name, hostName string, ports map[string]int) (*state.Node, error)) error {
	if !e.Net.Monitoring.Enabled {
		return nil
	}
	if _, err := ensure(state.KindMonitor, monitoringOrg, "prometheus", e.Net.Monitoring.Host, map[string]int{"listen": 0}); err != nil {
		return err
	}
	_, err := ensure(state.KindMonitor, monitoringOrg, "grafana", e.Net.Monitoring.Host, map[string]int{"listen": 0})
	return err
}

func (e *Engine) monitorSpec(n *state.Node) (nodespec.NodeSpec, error) {
	svc := e.Service(n.Org, n.Name)
	dir := e.monitoringDir()
	if n.Name == "prometheus" {
		return nodespec.NodeSpec{
			Service: svc, NodeID: n.ID, Kind: string(n.Kind), Host: n.Host, Image: e.Pins.ImagePrometheus,
			Command: []string{"--config.file=/etc/prometheus/fabricctl/prometheus.yml", "--storage.tsdb.path=/prometheus", "--storage.tsdb.retention.time=15d"},
			Ports:   []nodespec.PortMap{{Host: n.Ports["listen"], Container: 9090}},
			Mounts: []nodespec.Mount{
				// A directory mount, not a file mount: config files are replaced atomically (new
				// inode), which a single-file bind mount would never see.
				{Source: path.Join(dir, "prometheus"), Target: "/etc/prometheus/fabricctl", ReadOnly: true},
				{Source: svc + "-data", Target: "/prometheus"},
			},
			NetworkAliases: []string{"prometheus"},
		}, nil
	}
	pw, err := e.Secret(monitoringOrg, "grafana-admin")
	if err != nil {
		return nodespec.NodeSpec{}, err
	}
	return nodespec.NodeSpec{
		Service: svc, NodeID: n.ID, Kind: string(n.Kind), Host: n.Host, Image: e.Pins.ImageGrafana,
		Env: map[string]string{
			"GF_SECURITY_ADMIN_PASSWORD":     pw,
			"GF_USERS_ALLOW_SIGN_UP":         "false",
			"GF_ANALYTICS_REPORTING_ENABLED": "false",
		},
		Ports: []nodespec.PortMap{{Host: n.Ports["listen"], Container: 3000}},
		Mounts: []nodespec.Mount{
			{Source: path.Join(dir, "grafana", "datasources"), Target: "/etc/grafana/provisioning/datasources", ReadOnly: true},
			{Source: path.Join(dir, "grafana", "dashboards"), Target: "/etc/grafana/provisioning/dashboards", ReadOnly: true},
			{Source: svc + "-data", Target: "/var/lib/grafana"},
		},
	}, nil
}

type scrapeTarget struct{ Address, Node, Org, Host string }
type scrapeJob struct {
	Name    string
	Targets []scrapeTarget
}

// RefreshMonitoring regenerates the scrape targets from state, writes the monitoring config on
// its host, starts Prometheus/Grafana if needed and reloads Prometheus.
func (e *Engine) RefreshMonitoring(ctx context.Context, announce bool) error {
	if !e.Net.Monitoring.Enabled {
		return nil
	}
	prom := e.St.Nodes[state.NodeID(monitoringOrg, "prometheus")]
	graf := e.St.Nodes[state.NodeID(monitoringOrg, "grafana")]
	if prom == nil || graf == nil {
		return nil
	}
	return e.Always("refresh monitoring (scrape targets, dashboards)", func() error {
		jobs := map[string][]scrapeTarget{}
		for _, n := range e.St.SortedNodes("") {
			if _, ok := n.Ports["operations"]; !ok || n.Status == "planned" {
				continue
			}
			jobs[string(n.Kind)] = append(jobs[string(n.Kind)], scrapeTarget{Address: e.Endpoint(n, "operations"), Node: n.ID, Org: n.Org, Host: n.Host})
		}
		var js []scrapeJob
		for k, t := range jobs {
			js = append(js, scrapeJob{Name: k, Targets: t})
		}
		sort.Slice(js, func(i, j int) bool { return js[i].Name < js[j].Name })
		files := map[string]string{}
		var err error
		render := func(dst, tmpl string, data any) {
			if err != nil {
				return
			}
			var out []byte
			out, err = nodespec.Execute(tmpl, data)
			files[dst] = string(out)
		}
		dir := e.monitoringDir()
		render(path.Join(dir, "prometheus", "prometheus.yml"), "monitoring/prometheus.yml.tmpl", map[string]any{"Network": e.Net.Name, "Jobs": js})
		render(path.Join(dir, "grafana", "datasources", "prometheus.yml"), "monitoring/datasource.yml.tmpl", map[string]string{"Prometheus": "prometheus"})
		render(path.Join(dir, "grafana", "dashboards", "provider.yml"), "monitoring/dashboards.yml.tmpl", nil)
		if err != nil {
			return err
		}
		dash, err := root.Templates.ReadFile("templates/monitoring/fabric-dashboard.json")
		if err != nil {
			return err
		}
		files[path.Join(dir, "grafana", "dashboards", "fabric.json")] = string(dash)
		h := e.Hosts[prom.Host]
		for p, data := range files {
			if err := h.WriteFile(ctx, p, []byte(data), 0o644); err != nil {
				return err
			}
		}
		// fabricctl creates host directories 0700 (they usually hold keys). Monitoring config is
		// not secret and Grafana/Prometheus run as unprivileged users: make it readable.
		if _, err := h.Run(ctx, "chmod -R a+rX "+host.ShellQuote(dir), nil); err != nil {
			return err
		}
		if err := e.ApplyHost(ctx, prom.Host, prom.ID, graf.ID); err != nil {
			return err
		}
		// Prometheus re-reads its config on SIGHUP; no restart, no lost samples.
		_, err = h.Docker(ctx, nil, "kill", "-s", "HUP", e.Service(prom.Org, prom.Name))
		if err == nil && announce {
			e.Printf("Monitoring: Prometheus %s, Grafana %s (admin password in %s)\n",
				fmt.Sprintf("http://%s", e.AdminEndpoint(prom, "listen")), fmt.Sprintf("http://%s", e.AdminEndpoint(graf, "listen")),
				e.secretFile(monitoringOrg, "grafana-admin"))
		}
		return err
	})
}
