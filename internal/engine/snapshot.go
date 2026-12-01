package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/your-org/fabricctl/internal/fabric/peer"
	"github.com/your-org/fabricctl/internal/state"
)

const (
	snapshotsCompleted = "/var/hyperledger/production/snapshots/completed"
	snapshotsImport    = "/var/hyperledger/production/snapshots/import"
)

// Snapshot generates a ledger snapshot of a channel on a peer at its last committed block and
// returns the block number (the snapshot directory name).
func (e *Engine) Snapshot(ctx context.Context, peerID, ch string) (uint64, error) {
	n := e.St.Nodes[peerID]
	if n == nil || n.Kind != state.KindPeer {
		return 0, fmt.Errorf("peer %s not found", peerID)
	}
	t, err := e.Tools(ctx)
	if err != nil {
		return 0, err
	}
	cli, tgt := peer.CLI{T: t}, e.PeerTarget(n)
	h, err := cli.Height(ctx, tgt, ch)
	if err != nil {
		return 0, err
	}
	if err := cli.SnapshotRequest(ctx, tgt, ch); err != nil {
		return 0, err
	}
	if err := withRetry(ctx, 120, time.Second, func() error {
		pending, err := cli.SnapshotsPending(ctx, tgt, ch)
		if err == nil && pending {
			err = fmt.Errorf("snapshot of %s on %s still pending", ch, peerID)
		}
		return err
	}); err != nil {
		return 0, err
	}
	return h - 1, nil
}

// copySnapshot streams a completed snapshot from one peer container to another, across hosts,
// through the two Docker contexts (tar over the docker API; nothing is staged on disk).
func (e *Engine) copySnapshot(ctx context.Context, src, dst *state.Node, ch string, block uint64) (string, error) {
	srcSvc, dstSvc := e.Service(src.Org, src.Name), e.Service(dst.Org, dst.Name)
	tarball, err := e.Hosts[src.Host].Docker(ctx, nil, "exec", srcSvc, "tar", "-C", snapshotsCompleted+"/"+ch, "-cf", "-", fmt.Sprint(block))
	if err != nil {
		return "", fmt.Errorf("read snapshot from %s: %w", src.ID, err)
	}
	dstDir := snapshotsImport + "/" + ch
	dh := e.Hosts[dst.Host]
	if _, err := dh.Docker(ctx, nil, "exec", dstSvc, "mkdir", "-p", dstDir); err != nil {
		return "", err
	}
	if _, err := dh.Docker(ctx, strings.NewReader(tarball), "cp", "-", dstSvc+":"+dstDir); err != nil {
		return "", fmt.Errorf("write snapshot to %s: %w", dst.ID, err)
	}
	return fmt.Sprintf("%s/%d", dstDir, block), nil
}

// JoinFromSnapshot joins a peer (with no ledger for the channel) from a fresh snapshot of
// another peer: much faster than replaying every block for long-lived channels.
func (e *Engine) JoinFromSnapshot(ctx context.Context, src, dst *state.Node, ch string) error {
	t, err := e.Tools(ctx)
	if err != nil {
		return err
	}
	cli, tgt := peer.CLI{T: t}, e.PeerTarget(dst)
	if joined, err := cli.JoinedChannels(ctx, tgt); err == nil && contains(joined, ch) {
		return nil // already joined (e.g. a resumed command)
	}
	block, err := e.Snapshot(ctx, src.ID, ch)
	if err != nil {
		return err
	}
	path, err := e.copySnapshot(ctx, src, dst, ch, block)
	if err != nil {
		return err
	}
	if err := cli.JoinBySnapshot(ctx, tgt, path); err != nil {
		return err
	}
	return withRetry(ctx, 180, time.Second, func() error {
		busy, err := cli.JoinBySnapshotStatus(ctx, tgt)
		if err != nil {
			return err
		}
		if busy {
			return fmt.Errorf("join by snapshot in progress")
		}
		h, err := cli.Height(ctx, tgt, ch)
		if err == nil && h < block+1 {
			err = fmt.Errorf("height %d < %d", h, block+1)
		}
		return err
	})
}

// Restore rebuilds a peer whose ledger is lost or corrupt: its containers and volumes are
// recreated empty and every channel is joined from a snapshot of a healthy peer of the same
// org; chaincodes are reinstalled. Identity and keys are kept.
func (e *Engine) Restore(ctx context.Context, peerID, fromID string) error {
	n, src := e.St.Nodes[peerID], e.St.Nodes[fromID]
	if n == nil || n.Kind != state.KindPeer || src == nil || src.Kind != state.KindPeer {
		return fmt.Errorf("both %s and %s must be peers", peerID, fromID)
	}
	if n.Org != src.Org {
		return fmt.Errorf("restore from a peer of the same org (%s), not %s", n.Org, src.Org)
	}
	if err := e.Confirm(fmt.Sprintf("Delete the ledger of %s and rebuild it from snapshots of %s?", peerID, fromID)); err != nil {
		return err
	}
	ids := []string{n.ID}
	if c := e.St.Nodes[n.ID+"-couchdb"]; c != nil {
		ids = append(ids, c.ID)
	}
	if err := e.Always("wipe the ledger of "+peerID, func() error {
		var svcs, vols []string
		for _, id := range ids {
			x := e.St.Nodes[id]
			svcs = append(svcs, e.Service(x.Org, x.Name))
			vols = append(vols, e.Service(x.Org, x.Name)+"-data")
		}
		d := e.Docker(n.Host)
		if err := d.Remove(ctx, false, svcs...); err != nil {
			return err
		}
		return d.RemoveVolumes(ctx, vols...)
	}); err != nil {
		return err
	}
	if err := e.ApplyHost(ctx, n.Host, ids...); err != nil {
		return err
	}
	for _, ch := range e.orgChannels(n.Org) {
		if cs := e.St.Channels[ch.Name]; cs == nil || !cs.Created {
			continue
		}
		if err := e.Always(fmt.Sprintf("join %s to %s from a snapshot of %s", peerID, ch.Name, fromID), func() error {
			return e.JoinFromSnapshot(ctx, src, n, ch.Name)
		}); err != nil {
			return err
		}
	}
	// Reinstall on this peer only: its chaincode installation lived in the wiped volume.
	for k := range e.St.Journal {
		if strings.HasSuffix(k, ":install:"+n.ID) {
			delete(e.St.Journal, k)
		}
	}
	if err := e.Save(); err != nil {
		return err
	}
	if err := e.deployOrgChaincodes(ctx, n.Org); err != nil {
		return err
	}
	e.Printf("Restored %s from snapshots of %s.\n", peerID, fromID)
	return nil
}
