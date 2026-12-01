// Package nodespec describes containers independently of how they are deployed. Builders
// turn spec+state into NodeSpecs (using the node templates); renderers (compose today,
// Kubernetes later) turn NodeSpecs into deployment manifests.
package nodespec

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"text/template"

	root "github.com/your-org/fabricctl"
)

// NodeSpec is one container.
type NodeSpec struct {
	Service        string // container + service name, unique per physical host
	NodeID         string // state node ID
	Kind           string
	Host           string // inventory host name
	Image          string
	Command        []string
	Env            map[string]string
	Ports          []PortMap
	Mounts         []Mount
	ExtraHosts     []string
	NetworkAliases []string
	Health         *Health
}

type PortMap struct{ Host, Container int }

// Mount is a bind mount (Source is an absolute host path) or a named volume.
type Mount struct {
	Source   string
	Target   string
	ReadOnly bool
}

func (m Mount) String() string {
	s := m.Source + ":" + m.Target
	if m.ReadOnly {
		s += ":ro"
	}
	return s
}

type Health struct {
	Test        []string
	Interval    string
	Retries     int
	StartPeriod string
}

type KV struct{ K, V string }

// EnvSorted returns env in a stable order (deterministic manifests => no spurious restarts).
func (n NodeSpec) EnvSorted() []KV {
	keys := make([]string, 0, len(n.Env))
	for k := range n.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]KV, len(keys))
	for i, k := range keys {
		out[i] = KV{k, n.Env[k]}
	}
	return out
}

// Funcs are available to every template.
var Funcs = template.FuncMap{
	"join":  strings.Join,
	"quote": func(s string) string { b, _ := json.Marshal(s); return string(b) },
	"json":  func(v any) string { b, _ := json.Marshal(v); return string(b) },
	"deref": func(b *bool) bool { return b != nil && *b },
	"policy": func(m map[string]string, key, def string) string {
		if v, ok := m[key]; ok && v != "" {
			return v
		}
		return def
	},
}

// Execute renders an embedded template (path relative to templates/).
func Execute(name string, data any) ([]byte, error) {
	src, err := root.Templates.ReadFile("templates/" + name)
	if err != nil {
		return nil, err
	}
	t, err := template.New(name).Funcs(Funcs).Option("missingkey=error").Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("parse template %s: %w", name, err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("render template %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

// ExecuteEnv renders an env template (KEY=VALUE lines) into a map.
func ExecuteEnv(name string, data any) (map[string]string, error) {
	out, err := Execute(name, data)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("template %s: invalid env line %q", name, line)
		}
		env[k] = v
	}
	return env, nil
}

// HTTPHealth checks an operations endpoint's /healthz with bash's /dev/tcp (Fabric images
// ship bash but no curl/wget).
func HTTPHealth(port int) *Health {
	script := fmt.Sprintf(`exec 3<>/dev/tcp/127.0.0.1/%d && printf 'GET /healthz HTTP/1.0\r\n\r\n' >&3 && grep -q '"status":"OK"' <&3`, port)
	return &Health{Test: []string{"CMD", "bash", "-c", script}, Interval: "5s", Retries: 30, StartPeriod: "10s"}
}

// TCPHealth checks that a port accepts connections.
func TCPHealth(port int) *Health {
	script := fmt.Sprintf(`exec 3<>/dev/tcp/127.0.0.1/%d`, port)
	return &Health{Test: []string{"CMD", "bash", "-c", script}, Interval: "5s", Retries: 30, StartPeriod: "5s"}
}
