// Package state persists what fabricctl has actually done to a network (.fabricctl/state.json):
// concrete placement and ports, consenter IDs, channel membership, chaincode sequences, and a
// journal of completed actions so interrupted commands resume on re-run.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

const SchemaVersion = 1

type NodeKind string

const (
	KindOrderer  NodeKind = "orderer"
	KindPeer     NodeKind = "peer"
	KindCA       NodeKind = "ca"
	KindCouchDB  NodeKind = "couchdb"
	KindCC       NodeKind = "chaincode"
	KindMonitor  NodeKind = "monitoring"
	KindExplorer NodeKind = "explorer"
)

type State struct {
	SchemaVersion   int                        `json:"schemaVersion"`
	Network         string                     `json:"network"`
	Nodes           map[string]*Node           `json:"nodes"`
	Channels        map[string]*Channel        `json:"channels"`
	Chaincodes      map[string]*Chaincode      `json:"chaincodes"`
	NextConsenterID uint32                     `json:"nextConsenterID"`
	Journal         map[string]JournalEntry    `json:"journal,omitempty"`
	Hosts           map[string]*HostInfo       `json:"hosts,omitempty"`
	Extra           map[string]json.RawMessage `json:"extra,omitempty"`
}

// Node is any container fabricctl manages. ID is "<org>/<name>" (e.g. "Org1/peer0").
type Node struct {
	ID          string         `json:"id"`
	Kind        NodeKind       `json:"kind"`
	Org         string         `json:"org"`
	Name        string         `json:"name"`
	Host        string         `json:"host"`
	Ports       map[string]int `json:"ports"`
	ConsenterID uint32         `json:"consenterID,omitempty"`
	Status      string         `json:"status"` // planned | running | stopped | removed
	CertExpiry  time.Time      `json:"certExpiry,omitzero"`
	TLSExpiry   time.Time      `json:"tlsExpiry,omitzero"`
	// Meta carries kind-specific data (e.g. chaincode image and package ID).
	Meta map[string]string `json:"meta,omitempty"`
}

type Channel struct {
	Name     string   `json:"name"`
	Created  bool     `json:"created"`
	Orderers []string `json:"orderers"` // node IDs joined via channel participation
	Peers    []string `json:"peers"`
}

type Chaincode struct {
	Name     string            `json:"name"`
	Version  string            `json:"version"`
	Sequence int64             `json:"sequence"`
	Label    string            `json:"label"`
	Digest   string            `json:"digest"`           // source digest; a change triggers an upgrade
	Policy   string            `json:"policy,omitempty"` // committed endorsement policy
	Packages map[string]string `json:"packages"`         // org -> package ID
	Channels []string          `json:"channels"`
}

type HostInfo struct {
	DockerVersion  string    `json:"dockerVersion,omitempty"`
	ComposeVersion string    `json:"composeVersion,omitempty"`
	CheckedAt      time.Time `json:"checkedAt,omitzero"`
}

type JournalEntry struct {
	At     time.Time `json:"at"`
	Detail string    `json:"detail,omitempty"`
}

func New(network string) *State {
	return &State{
		SchemaVersion: SchemaVersion,
		Network:       network,
		Nodes:         map[string]*Node{},
		Channels:      map[string]*Channel{},
		Chaincodes:    map[string]*Chaincode{},
		Journal:       map[string]JournalEntry{},
		Hosts:         map[string]*HostInfo{},
	}
}

func NodeID(org, name string) string { return org + "/" + name }

// SortedNodes returns nodes filtered by kind (empty = all), sorted by ID.
func (s *State) SortedNodes(kind NodeKind) []*Node {
	var out []*Node
	for _, n := range s.Nodes {
		if (kind == "" || n.Kind == kind) && n.Status != "removed" {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Done reports whether a journal step completed; Mark records it.
func (s *State) Done(step string) bool { _, ok := s.Journal[step]; return ok }

func (s *State) Mark(step, detail string) {
	s.Journal[step] = JournalEntry{At: time.Now().UTC(), Detail: detail}
}

func (s *State) Forget(prefix string) {
	for k := range s.Journal {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			delete(s.Journal, k)
		}
	}
}

// Store manages the state directory: state.json, a process lock, and subdirectories.
type Store struct {
	Dir  string
	lock *os.File
}

// Open creates the state dir (0700) and takes an exclusive lock so two fabricctl
// processes never mutate the same network concurrently.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another fabricctl process holds the lock on %s", dir)
	}
	return &Store{Dir: dir, lock: f}, nil
}

func (st *Store) Close() error {
	if st.lock == nil {
		return nil
	}
	_ = syscall.Flock(int(st.lock.Fd()), syscall.LOCK_UN)
	return st.lock.Close()
}

func (st *Store) path() string { return filepath.Join(st.Dir, "state.json") }

// Path returns a path inside the state dir.
func (st *Store) Path(elem ...string) string {
	return filepath.Join(append([]string{st.Dir}, elem...)...)
}

// Load returns the saved state, or a fresh one for network if none exists.
func (st *Store) Load(network string) (*State, error) {
	data, err := os.ReadFile(st.path())
	if errors.Is(err, os.ErrNotExist) {
		return New(network), nil
	}
	if err != nil {
		return nil, err
	}
	s := New(network)
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("corrupt state file %s: %w", st.path(), err)
	}
	if s.SchemaVersion > SchemaVersion {
		return nil, fmt.Errorf("state file schema %d is newer than this fabricctl supports (%d)", s.SchemaVersion, SchemaVersion)
	}
	if s.Network != network {
		return nil, fmt.Errorf("state dir belongs to network %q, not %q", s.Network, network)
	}
	return s, nil
}

// Save writes atomically (write temp + fsync + rename) with 0600 permissions.
func (st *Store) Save(s *State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(st.Dir, "state-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), st.path())
}
