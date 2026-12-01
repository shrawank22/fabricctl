// Package peer wraps the pinned `peer` CLI for operations that require a peer admin:
// channel join, chaincode lifecycle, snapshots. It runs on the admin machine against the
// peer's published address, using the org admin identity.
package peer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/your-org/fabricctl/internal/fabric/tools"
)

// Target is a peer plus the admin identity used to talk to it.
type Target struct {
	MSPID     string
	AdminMSP  string // admin MSP dir
	Address   string // host:port reachable from the admin machine
	TLSRoot   string // peer org TLS CA root file
	ClientCrt string // optional mutual TLS
	ClientKey string
}

func (t Target) env() map[string]string {
	env := map[string]string{
		"CORE_PEER_LOCALMSPID":         t.MSPID,
		"CORE_PEER_MSPCONFIGPATH":      t.AdminMSP,
		"CORE_PEER_ADDRESS":            t.Address,
		"CORE_PEER_TLS_ENABLED":        "true",
		"CORE_PEER_TLS_ROOTCERT_FILE":  t.TLSRoot,
		"FABRIC_LOGGING_SPEC":          "WARNING",
		"CORE_PEER_CLIENT_CONNTIMEOUT": "15s",
	}
	if t.ClientCrt != "" {
		env["CORE_PEER_TLS_CLIENTCERT_FILE"] = t.ClientCrt
		env["CORE_PEER_TLS_CLIENTKEY_FILE"] = t.ClientKey
	}
	return env
}

// Orderer identifies an orderer for commands that submit transactions.
type Orderer struct {
	Address string // host:port reachable from the admin machine
	TLSRoot string // orderer org TLS CA root file
}

func (o Orderer) args() []string {
	return []string{"-o", o.Address, "--tls", "--cafile", o.TLSRoot}
}

type CLI struct{ T *tools.Tools }

func (c CLI) run(ctx context.Context, t Target, args ...string) (string, error) {
	return c.T.Run(ctx, t.env(), nil, "peer", args...)
}

// JoinedChannels lists channels the peer has joined.
func (c CLI) JoinedChannels(ctx context.Context, t Target) ([]string, error) {
	out, err := c.run(ctx, t, "channel", "list")
	if err != nil {
		return nil, err
	}
	var chans []string
	started := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Channels peers has joined") {
			started = true
			continue
		}
		if started && line != "" {
			chans = append(chans, line)
		}
	}
	return chans, nil
}

// Join joins the peer to a channel from a config block (genesis or latest config block).
func (c CLI) Join(ctx context.Context, t Target, blockFile string) error {
	_, err := c.run(ctx, t, "channel", "join", "-b", blockFile)
	return err
}

// JoinBySnapshot joins a channel from a ledger snapshot directory on the peer's host.
func (c CLI) JoinBySnapshot(ctx context.Context, t Target, snapshotDir string) error {
	_, err := c.run(ctx, t, "channel", "joinbysnapshot", "--snapshotpath", snapshotDir)
	return err
}

// Height returns the peer's ledger height for a channel.
func (c CLI) Height(ctx context.Context, t Target, channel string) (uint64, error) {
	out, err := c.run(ctx, t, "channel", "getinfo", "-c", channel)
	if err != nil {
		return 0, err
	}
	i := strings.Index(out, "{")
	if i < 0 {
		return 0, fmt.Errorf("unexpected getinfo output: %s", out)
	}
	var info struct {
		Height uint64 `json:"height"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out[i:])), &info); err != nil {
		return 0, err
	}
	return info.Height, nil
}

// InstalledPackages returns installed chaincode package IDs.
func (c CLI) InstalledPackages(ctx context.Context, t Target) (map[string]bool, error) {
	out, err := c.run(ctx, t, "lifecycle", "chaincode", "queryinstalled", "-O", "json")
	if err != nil {
		return nil, err
	}
	var res struct {
		Installed []struct {
			PackageID string `json:"package_id"`
		} `json:"installed_chaincodes"`
	}
	ids := map[string]bool{}
	if strings.TrimSpace(out) == "" {
		return ids, nil
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		return nil, err
	}
	for _, i := range res.Installed {
		ids[i.PackageID] = true
	}
	return ids, nil
}

// Install installs a chaincode package (idempotent: skipped if already installed).
func (c CLI) Install(ctx context.Context, t Target, pkgFile, packageID string) error {
	have, err := c.InstalledPackages(ctx, t)
	if err != nil {
		return err
	}
	if have[packageID] {
		return nil
	}
	_, err = c.run(ctx, t, "lifecycle", "chaincode", "install", pkgFile)
	return err
}

// Definition is a chaincode definition for approve/commit.
type Definition struct {
	Channel, Name, Version string
	Sequence               int64
	PackageID              string
	SignaturePolicy        string
	ChannelConfigPolicy    string
	CollectionsConfig      string
	InitRequired           bool
}

func (d Definition) args() []string {
	a := []string{"--channelID", d.Channel, "--name", d.Name, "--version", d.Version, "--sequence", fmt.Sprint(d.Sequence)}
	if d.SignaturePolicy != "" {
		a = append(a, "--signature-policy", d.SignaturePolicy)
	}
	if d.ChannelConfigPolicy != "" {
		a = append(a, "--channel-config-policy", d.ChannelConfigPolicy)
	}
	if d.CollectionsConfig != "" {
		a = append(a, "--collections-config", d.CollectionsConfig)
	}
	if d.InitRequired {
		a = append(a, "--init-required")
	}
	return a
}

// Approved reports whether the org (of target t) has approved the definition.
func (c CLI) Approved(ctx context.Context, t Target, d Definition) (bool, error) {
	args := append([]string{"lifecycle", "chaincode", "queryapproved", "-O", "json"}, "--channelID", d.Channel, "--name", d.Name, "--sequence", fmt.Sprint(d.Sequence))
	out, err := c.run(ctx, t, args...)
	if err != nil {
		if strings.Contains(err.Error(), "could not fetch") || strings.Contains(err.Error(), "not found") {
			return false, nil
		}
		return false, err
	}
	// Shape (peer 3.1): {"version":..,"source":{"Type":{"LocalPackage":{"package_id":..}}}}
	var res struct {
		Version string `json:"version"`
		Source  struct {
			Type struct {
				LocalPackage struct {
					PackageID string `json:"package_id"`
				} `json:"LocalPackage"`
			} `json:"Type"`
		} `json:"source"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		return false, nil
	}
	return res.Version == d.Version && res.Source.Type.LocalPackage.PackageID == d.PackageID, nil
}

// Approve approves the definition for t's org.
func (c CLI) Approve(ctx context.Context, t Target, o Orderer, d Definition) error {
	args := append([]string{"lifecycle", "chaincode", "approveformyorg"}, o.args()...)
	args = append(args, d.args()...)
	args = append(args, "--package-id", d.PackageID, "--waitForEvent")
	_, err := c.run(ctx, t, args...)
	if err != nil && strings.Contains(err.Error(), "with unchanged content") {
		return nil // an earlier attempt (e.g. one that timed out waiting) already approved it
	}
	return err
}

// CommittedSequence returns the committed sequence of a chaincode (0 if none).
func (c CLI) CommittedSequence(ctx context.Context, t Target, channel, name string) (int64, error) {
	out, err := c.run(ctx, t, "lifecycle", "chaincode", "querycommitted", "--channelID", channel, "--name", name, "-O", "json")
	if err != nil {
		if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "is not defined") {
			return 0, nil
		}
		return 0, err
	}
	var res struct {
		Sequence int64 `json:"sequence"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		return 0, err
	}
	return res.Sequence, nil
}

// Commit commits the definition, collecting endorsements from one peer per org.
func (c CLI) Commit(ctx context.Context, t Target, o Orderer, d Definition, endorsers []Target) error {
	args := append([]string{"lifecycle", "chaincode", "commit"}, o.args()...)
	args = append(args, d.args()...)
	for _, p := range endorsers {
		args = append(args, "--peerAddresses", p.Address, "--tlsRootCertFiles", p.TLSRoot)
	}
	args = append(args, "--waitForEvent")
	_, err := c.run(ctx, t, args...)
	return err
}

// Invoke submits a transaction (used by smoke tests).
func (c CLI) Invoke(ctx context.Context, t Target, o Orderer, channel, name string, args []string, endorsers []Target) (string, error) {
	payload, _ := json.Marshal(map[string][]string{"Args": args})
	cmd := append([]string{"chaincode", "invoke"}, o.args()...)
	cmd = append(cmd, "-C", channel, "-n", name, "-c", string(payload), "--waitForEvent", "--waitForEventTimeout", "120s")
	for _, p := range endorsers {
		cmd = append(cmd, "--peerAddresses", p.Address, "--tlsRootCertFiles", p.TLSRoot)
	}
	return c.run(ctx, t, cmd...)
}

// Query evaluates a chaincode function on t.
func (c CLI) Query(ctx context.Context, t Target, channel, name string, args []string) (string, error) {
	payload, _ := json.Marshal(map[string][]string{"Args": args})
	out, err := c.run(ctx, t, "chaincode", "query", "-C", channel, "-n", name, "-c", string(payload))
	return strings.TrimSpace(out), err
}

// FetchBlock fetches a block ("config", "oldest", "newest" or a number) from an orderer
// through the normal deliver service (needs channel read access, not orderer admin rights).
func (c CLI) FetchBlock(ctx context.Context, t Target, o Orderer, channel, which, out string) error {
	_, err := c.run(ctx, t, append([]string{"channel", "fetch", which, out, "-c", channel}, o.args()...)...)
	return err
}

// SubmitUpdate broadcasts a signed CONFIG_UPDATE envelope to an orderer. The CLI also adds the
// local identity's signature, which is harmless.
func (c CLI) SubmitUpdate(ctx context.Context, t Target, o Orderer, channel, envFile string) error {
	_, err := c.run(ctx, t, append([]string{"channel", "update", "-f", envFile, "-c", channel}, o.args()...)...)
	return err
}

// Committed returns the committed sequence and version of a chaincode (0, "" if none).
func (c CLI) Committed(ctx context.Context, t Target, channel, name string) (int64, string, error) {
	out, err := c.run(ctx, t, "lifecycle", "chaincode", "querycommitted", "--channelID", channel, "--name", name, "-O", "json")
	if err != nil {
		if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "is not defined") {
			return 0, "", nil
		}
		return 0, "", err
	}
	var res struct {
		Sequence int64  `json:"sequence"`
		Version  string `json:"version"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		return 0, "", err
	}
	return res.Sequence, res.Version, nil
}

// CommitReadiness returns which orgs have approved a definition.
func (c CLI) CommitReadiness(ctx context.Context, t Target, d Definition) (map[string]bool, error) {
	args := append([]string{"lifecycle", "chaincode", "checkcommitreadiness", "-O", "json"}, d.args()...)
	out, err := c.run(ctx, t, args...)
	if err != nil {
		return nil, err
	}
	var res struct {
		Approvals map[string]bool `json:"approvals"`
	}
	return res.Approvals, json.Unmarshal([]byte(out), &res)
}

// SnapshotRequest asks the peer to snapshot the channel at its last committed block.
func (c CLI) SnapshotRequest(ctx context.Context, t Target, channel string) error {
	_, err := c.run(ctx, t, "snapshot", "submitrequest", "-c", channel, "-b", "0", "--peerAddress", t.Address, "--tlsRootCertFile", t.TLSRoot)
	if err != nil && strings.Contains(err.Error(), "snapshot already generated for block number") {
		return nil // no new block since the last snapshot: it is current
	}
	return err
}

// SnapshotsPending reports whether snapshot requests are still pending.
func (c CLI) SnapshotsPending(ctx context.Context, t Target, channel string) (bool, error) {
	out, err := c.run(ctx, t, "snapshot", "listpending", "-c", channel, "--peerAddress", t.Address, "--tlsRootCertFile", t.TLSRoot)
	if err != nil {
		return false, err
	}
	i := strings.LastIndex(out, "[")
	return i >= 0 && strings.TrimSpace(out[i:]) != "[]", nil
}

// JoinBySnapshotStatus reports whether a join-by-snapshot is still in progress.
func (c CLI) JoinBySnapshotStatus(ctx context.Context, t Target) (bool, error) {
	out, err := c.run(ctx, t, "channel", "joinbysnapshotstatus")
	if err != nil {
		return false, err
	}
	// Idle output is "No joinbysnapshot operation is in progress".
	return !strings.Contains(out, "No joinbysnapshot operation"), nil
}
