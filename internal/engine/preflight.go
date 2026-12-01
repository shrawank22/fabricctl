package engine

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/host"
	"github.com/your-org/fabricctl/internal/spec"
)

type CheckStatus string

const (
	OK   CheckStatus = "ok"
	Warn CheckStatus = "warn"
	Fail CheckStatus = "FAIL"
)

// Check is one preflight/doctor finding.
type Check struct {
	Host   string
	Name   string
	Status CheckStatus
	Detail string
}

const (
	clockWarn       = 500 * time.Millisecond
	clockFail       = 5 * time.Second
	minFreeDiskGB   = 10
	minDockerMajor  = 24
	minComposeMinor = 20 // compose v2.20+
)

// HostCheck runs preflight checks on the given hosts (all if empty).
func (e *Engine) HostCheck(ctx context.Context, names ...string) []Check {
	if len(names) == 0 {
		for _, h := range e.Net.Hosts {
			names = append(names, h.Name)
		}
	}
	var out []Check
	out = append(out, e.checkAdminCompose(ctx))
	for _, name := range names {
		hs := e.Net.Host(name)
		if hs == nil {
			out = append(out, Check{name, "inventory", Fail, "host not in network.yaml"})
			continue
		}
		out = append(out, e.checkHost(ctx, hs)...)
	}
	out = append(out, e.checkDNS(ctx, names)...)
	out = append(out, e.checkReachability(ctx, names)...)
	return out
}

func (e *Engine) checkAdminCompose(ctx context.Context) Check {
	c := Check{Host: "(admin)", Name: "docker compose"}
	out, err := exec.CommandContext(ctx, "docker", "compose", "version", "--short").Output()
	if err != nil {
		c.Status, c.Detail = Fail, "docker compose v2 plugin not found on the admin machine"
		return c
	}
	v := strings.TrimPrefix(strings.TrimSpace(string(out)), "v")
	parts := strings.Split(v, ".")
	major, _ := strconv.Atoi(parts[0])
	minor := 0
	if len(parts) > 1 {
		minor, _ = strconv.Atoi(parts[1])
	}
	c.Detail = v
	c.Status = OK
	if major < 2 || (major == 2 && minor < minComposeMinor) {
		c.Status, c.Detail = Fail, v+" (need >= 2."+strconv.Itoa(minComposeMinor)+")"
	}
	return c
}

func (e *Engine) checkHost(ctx context.Context, hs *spec.Host) []Check {
	h := e.Hosts[hs.Name]
	var out []Check
	add := func(name string, st CheckStatus, detail string) {
		out = append(out, Check{hs.Name, name, st, detail})
	}
	if !hs.IsLoopback() {
		if _, err := h.Run(ctx, "true", nil); err != nil {
			add("ssh", Fail, err.Error())
			return out
		}
		add("ssh", OK, hs.SSH.User+"@"+hs.Address)
	}
	if err := docker.EnsureContext(ctx, hs); err != nil {
		add("docker context", Fail, err.Error())
		return out
	}
	t0 := time.Now()
	info, err := h.Docker(ctx, nil, "info", "--format", "{{.ServerVersion}}|{{.SystemTime}}|{{.OSType}}|{{.Architecture}}")
	rtt := time.Since(t0)
	if err != nil {
		add("docker", Fail, err.Error())
		return out
	}
	f := strings.Split(strings.TrimSpace(info), "|")
	if len(f) < 4 {
		add("docker", Fail, "unexpected docker info: "+info)
		return out
	}
	major, _ := strconv.Atoi(strings.SplitN(f[0], ".", 2)[0])
	st := OK
	if major < minDockerMajor {
		st = Fail
	}
	add("docker", st, fmt.Sprintf("engine %s (%s/%s)", f[0], f[2], f[3]))

	if remote, err := time.Parse(time.RFC3339Nano, f[1]); err == nil {
		// The daemon's clock was sampled roughly mid-request.
		drift := remote.Sub(t0.Add(rtt / 2))
		if drift < 0 {
			drift = -drift
		}
		st, detail := OK, fmt.Sprintf("drift %s vs admin (rtt %s)", drift.Round(time.Millisecond), rtt.Round(time.Millisecond))
		if drift > clockFail {
			st = Fail
		} else if drift > clockWarn {
			st = Warn
		}
		add("clock", st, detail+"; certificates and BFT timeouts depend on synchronised clocks (NTP)")
	}

	// Disk space where the data dir lives (nearest existing ancestor).
	dfOut, err := h.Run(ctx, `d=`+host.ShellQuote(h.DataDir())+`; while [ ! -d "$d" ]; do d=$(dirname "$d"); done; df -Pk "$d" | tail -n1`, nil)
	if err == nil {
		fs := strings.Fields(dfOut)
		if len(fs) >= 4 {
			kb, _ := strconv.ParseInt(fs[3], 10, 64)
			gb := kb / (1 << 20)
			st := OK
			if gb < minFreeDiskGB {
				st = Warn
			}
			add("disk", st, fmt.Sprintf("%d GiB free for %s", gb, h.DataDir()))
		}
	}

	missing := []string{}
	for _, ref := range e.Pins.Images() {
		if !docker.ImagePresent(ctx, h, ref) {
			missing = append(missing, docker.StripDigest(ref))
		}
	}
	if len(missing) > 0 {
		add("images", Warn, "not present (will be pulled by up): "+strings.Join(missing, ", "))
	} else {
		add("images", OK, "all pinned images present with matching digests")
	}

	out = append(out, e.checkPorts(ctx, hs)...)
	return out
}

// checkPorts verifies that ports assigned to nodes on this host are either free or held by
// our own containers.
func (e *Engine) checkPorts(ctx context.Context, hs *spec.Host) []Check {
	list, err := e.ListeningPorts(ctx, hs.Name)
	if err != nil {
		return []Check{{hs.Name, "ports", Warn, "could not list listening ports: " + err.Error()}}
	}
	busy := map[int]bool{}
	for _, p := range list {
		busy[p] = true
	}
	running := map[string]bool{}
	if cs, err := e.Docker(hs.Name).PS(ctx); err == nil {
		for _, c := range cs {
			if c.State == "running" {
				running[c.Name] = true
			}
		}
	}
	var conflicts []string
	for _, n := range e.HostNodes(hs.Name) {
		if running[e.Service(n.Org, n.Name)] {
			continue
		}
		for name, p := range n.Ports {
			if busy[p] {
				conflicts = append(conflicts, fmt.Sprintf("%d (%s %s)", p, n.ID, name))
			}
		}
	}
	sort.Strings(conflicts)
	if len(conflicts) > 0 {
		return []Check{{hs.Name, "ports", Fail, "already in use by something else: " + strings.Join(conflicts, ", ")}}
	}
	return []Check{{hs.Name, "ports", OK, "assigned ports free or held by fabricctl containers"}}
}

// ListeningPorts returns TCP ports listening on a host (seen from the host network namespace).
func (e *Engine) ListeningPorts(ctx context.Context, hostName string) ([]int, error) {
	out, err := e.Hosts[hostName].Docker(ctx, nil, "run", "--rm", "--pull", "never", "--network", "host", e.Pins.ImageBusybox, "netstat", "-ltn")
	if err != nil {
		return nil, err
	}
	var ports []int
	for _, line := range strings.Split(out, "\n") {
		fs := strings.Fields(line)
		if len(fs) >= 4 && strings.HasPrefix(fs[0], "tcp") {
			if i := strings.LastIndex(fs[3], ":"); i >= 0 {
				if p, err := strconv.Atoi(fs[3][i+1:]); err == nil {
					ports = append(ports, p)
				}
			}
		}
	}
	return ports, nil
}

// ReservedPorts returns host ports published by any container on a host's Docker daemon,
// including stopped ones: their ports are not listening but come back on restart, so a new
// allocation must not take them (e.g. another network on the same machine).
func (e *Engine) ReservedPorts(ctx context.Context, hostName string) ([]int, error) {
	h := e.Hosts[hostName]
	ids, err := h.Docker(ctx, nil, "ps", "-aq")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ids) == "" {
		return nil, nil
	}
	args := append([]string{"inspect", "--format", `{{range $p, $b := .HostConfig.PortBindings}}{{range $b}}{{.HostPort}} {{end}}{{end}}`}, strings.Fields(ids)...)
	out, err := h.Docker(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	var ports []int
	for _, f := range strings.Fields(out) {
		if p, err := strconv.Atoi(f); err == nil {
			ports = append(ports, p)
		}
	}
	return ports, nil
}

// checkDNS resolves every host's address from inside a container on every other host, the
// same resolution path Fabric nodes use.
func (e *Engine) checkDNS(ctx context.Context, names []string) []Check {
	var out []Check
	for _, from := range names {
		var failed []string
		for _, to := range e.Net.Hosts {
			if to.LoopbackAddr() || isIP(to.Address) {
				continue
			}
			_, err := e.Hosts[from].Docker(ctx, nil, "run", "--rm", "--pull", "never", e.Pins.ImageBaseOS, "getent", "hosts", to.Address)
			if err != nil {
				failed = append(failed, to.Address)
			}
		}
		st, detail := OK, "all host names resolve"
		if len(failed) > 0 {
			st, detail = Fail, "cannot resolve "+strings.Join(failed, ", ")+" (fix DNS or /etc/hosts; names are in TLS SANs)"
		}
		out = append(out, Check{from, "dns", st, detail})
	}
	return out
}

// checkReachability probes, from each host, the published ports of running nodes on the other
// hosts (catches firewalls between hosts).
func (e *Engine) checkReachability(ctx context.Context, names []string) []Check {
	var out []Check
	for _, from := range names {
		var targets []string
		for _, n := range e.St.SortedNodes("") {
			if n.Host == from || n.Status != "running" || len(n.Ports) == 0 {
				continue
			}
			for _, p := range []string{"listen", "admin"} {
				if _, ok := n.Ports[p]; ok {
					targets = append(targets, e.Endpoint(n, p))
				}
			}
		}
		if len(targets) == 0 {
			continue
		}
		sort.Strings(targets)
		script := "fail=''; for t in " + strings.Join(targets, " ") +
			`; do h=${t%:*}; p=${t##*:}; timeout 3 bash -c "exec 3<>/dev/tcp/$h/$p" 2>/dev/null || fail="$fail $t"; done; echo "$fail"`
		res, err := e.Hosts[from].Docker(ctx, nil, "run", "--rm", "--pull", "never", "--add-host", DockerHostAlias+":host-gateway",
			e.Pins.ImageBaseOS, "bash", "-c", script)
		if err != nil {
			out = append(out, Check{from, "reachability", Warn, err.Error()})
			continue
		}
		if f := strings.TrimSpace(res); f != "" {
			out = append(out, Check{from, "reachability", Fail, "cannot reach:" + " " + f + " (firewall?)"})
		} else {
			out = append(out, Check{from, "reachability", OK, fmt.Sprintf("%d remote endpoints reachable", len(targets))})
		}
	}
	return out
}

func isIP(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && c != '.' && c != ':' {
			return false
		}
	}
	return true
}
