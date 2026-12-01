package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hyperledger/fabric-config/configtx"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/your-org/fabricctl/internal/configupdate"
	"github.com/your-org/fabricctl/internal/fabric/bftconfig"
	"github.com/your-org/fabricctl/internal/fabric/channelcfg"
	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/spec"
)

// BundleReport is what an operator reviews before signing or submitting a bundle.
type BundleReport struct {
	Bundle      *configupdate.Bundle `json:"-"`
	ID          string               `json:"id"`
	Channel     string               `json:"channel"`
	Description string               `json:"description"`
	Changes     []string             `json:"changes"` // derived from the update bytes
	Required    []string             `json:"requiredPolicies"`
	Signers     []string             `json:"signedBy"`
	Missing     []string             `json:"unsatisfiedPolicies"`
	CanSign     []string             `json:"couldSign"`
	Stale       bool                 `json:"stale"`
	config      *cb.Config
	update      *cb.ConfigUpdate
}

// InspectBundle evaluates a bundle against this operator's own view of the channel config.
func (e *Engine) InspectBundle(ctx context.Context, path string) (*BundleReport, error) {
	b, err := configupdate.Load(path)
	if err != nil {
		return nil, err
	}
	if e.Net.Channel(b.Channel) == nil {
		return nil, fmt.Errorf("bundle is for channel %q, which is not in this network.yaml", b.Channel)
	}
	cfg, _, err := e.FetchConfig(ctx, b.Channel)
	if err != nil {
		return nil, err
	}
	cu, err := b.ConfigUpdate()
	if err != nil {
		return nil, err
	}
	r := &BundleReport{Bundle: b, ID: b.ID, Channel: b.Channel, Description: b.Description, Signers: b.Signers(),
		Changes: channelcfg.Describe(cfg, cu), Required: channelcfg.RequiredPolicies(cfg, cu),
		Stale: cfg.Sequence != b.BaseSequence, config: cfg, update: cu}
	if r.Missing, err = channelcfg.Missing(cfg, cu, b.Signers()); err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, p := range r.Required {
		for _, m := range channelcfg.AdminMSPsOf(cfg, p) {
			set[m] = true
		}
	}
	for m := range set {
		r.CanSign = append(r.CanSign, m)
	}
	sort.Strings(r.CanSign)
	return r, nil
}

// PrintReport renders a bundle report.
func (e *Engine) PrintReport(r *BundleReport) {
	e.Printf("Bundle %s for channel %s\n", r.ID, r.Channel)
	e.Printf("  stated purpose (unverified): %s\n", r.Description)
	e.Printf("  changes (decoded from the update itself):\n")
	for _, c := range r.Changes {
		e.Printf("    %s\n", c)
	}
	e.Printf("  required policies: %s\n", strings.Join(r.Required, ", "))
	e.Printf("  signed by:         %s\n", strings.Join(r.Signers, ", "))
	if len(r.Missing) == 0 {
		e.Printf("  status:            READY to submit\n")
	} else {
		e.Printf("  status:            needs more signatures (%s); can be signed by %s\n", strings.Join(r.Missing, ", "), strings.Join(r.CanSign, ", "))
	}
	if r.Stale {
		e.Printf("  WARNING: the channel config changed since this bundle was created; it can no longer be applied and must be regenerated.\n")
	}
}

// SignBundle adds the signatures of this operator's relevant org admins after review.
func (e *Engine) SignBundle(ctx context.Context, path, out string) error {
	r, err := e.InspectBundle(ctx, path)
	if err != nil {
		return err
	}
	e.PrintReport(r)
	if r.Stale {
		return errors.New("refusing to sign a stale bundle")
	}
	ch := e.Net.Channel(r.Channel)
	local, err := e.ChannelSigners(ch)
	if err != nil {
		return err
	}
	var relevant []*pki.SigningIdentity
	for _, id := range local {
		if contains(r.CanSign, id.MSPID) && !r.Bundle.HasSigned(id.MSPID) {
			relevant = append(relevant, id)
		}
	}
	if len(relevant) == 0 {
		return fmt.Errorf("none of your orgs can contribute a needed signature (needed from: %s)", strings.Join(r.CanSign, ", "))
	}
	names := make([]string, len(relevant))
	for i, id := range relevant {
		names[i] = id.MSPID
	}
	if err := e.Confirm(fmt.Sprintf("Sign these changes as %s?", strings.Join(names, ", "))); err != nil {
		return err
	}
	for _, id := range relevant {
		if err := r.Bundle.Sign(id); err != nil {
			return err
		}
	}
	if out == "" {
		out = path
	}
	if err := r.Bundle.Save(out); err != nil {
		return err
	}
	missing, err := channelcfg.Missing(r.config, r.update, r.Bundle.Signers())
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		e.Printf("Signed as %s. The bundle is now complete: submit it with `fabricctl configupdate submit %s`.\n", strings.Join(names, ", "), out)
	} else {
		e.Printf("Signed as %s. Still unsatisfied: %s.\n", strings.Join(names, ", "), strings.Join(missing, ", "))
	}
	return nil
}

// SubmitBundle submits a complete bundle (anyone with channel write access can do this).
func (e *Engine) SubmitBundle(ctx context.Context, path string) error {
	r, err := e.InspectBundle(ctx, path)
	if err != nil {
		return err
	}
	e.PrintReport(r)
	if r.Stale {
		return errors.New("bundle is stale: the channel config changed since it was created; regenerate it")
	}
	if len(r.Missing) > 0 {
		return fmt.Errorf("bundle is not fully signed: %s unsatisfied (can be signed by %s)", strings.Join(r.Missing, ", "), strings.Join(r.CanSign, ", "))
	}
	if err := e.Confirm("Submit this config update?"); err != nil {
		return err
	}
	if err := e.submit(ctx, e.Net.Channel(r.Channel), r.Bundle, r.config.Sequence); err != nil {
		return err
	}
	_ = os.Remove(e.bundlePath(r.Channel, r.ID))
	e.Printf("Config update %s committed on %s.\n", r.ID, r.Channel)
	return nil
}

// ListBundles lists pending bundles in the state dir.
func (e *Engine) ListBundles() ([]string, error) {
	files, err := filepath.Glob(e.Store.Path("updates", "*.json"))
	sort.Strings(files)
	return files, err
}

// ImportOrg registers another party's org and, with channels, proposes adding it to them:
// a peer org joins the Application group; an orderer org joins the Orderer group and then
// each of its consenters is proposed one at a time. Every proposal that local signatures
// cannot satisfy becomes a bundle; re-run after it has been submitted to continue.
func (e *Engine) ImportOrg(ctx context.Context, path string, channels []string) error {
	d, err := e.ImportDefinition(path)
	if err != nil {
		return err
	}
	e.Printf("Registered %s (%s, %s org) as operated by another party.\n", d.Name, d.MSPID, d.Kind)
	if len(channels) == 0 {
		return nil
	}
	if err := e.EditSpec(func(ed *spec.Editor) error { return ed.AddToChannels(d.Kind, d.Name, channels) }); err != nil {
		return err
	}
	for _, chName := range channels {
		ch := e.Net.Channel(chName)
		signers, err := e.ChannelSigners(ch)
		if err != nil {
			return err
		}
		if d.Kind == "peer" {
			if err := e.UpdateChannel(ctx, ch, "add org "+d.Name, signers, func(tx *configtx.ConfigTx) error {
				org, err := d.Organization(true)
				if err != nil {
					return err
				}
				return tx.Application().SetOrganization(org)
			}); err != nil {
				return err
			}
			continue
		}
		if err := e.UpdateChannel(ctx, ch, "add orderer org "+d.Name, signers, func(tx *configtx.ConfigTx) error {
			org, err := d.Organization(false)
			if err != nil {
				return err
			}
			return tx.Orderer().SetOrganization(org)
		}); err != nil {
			return err
		}
		for i, c := range d.Consenters {
			c := c
			if err := e.UpdateChannel(ctx, ch, fmt.Sprintf("add consenter %d of %s (%s:%d)", i+1, d.Name, c.Host, c.Port), signers,
				verifyBFT(func(tx *configtx.ConfigTx) error {
					cur, err := bftconfig.Consenters(tx.UpdatedConfig())
					if err != nil {
						return err
					}
					next := uint32(0)
					for _, x := range cur {
						if string(x.Identity) == c.Identity {
							return nil // already a consenter
						}
						next = max(next, x.Id)
					}
					return bftconfig.AddConsenter(tx, &cb.Consenter{Id: next + 1, Host: c.Host, Port: uint32(c.Port), //nolint:gosec // port validated
						MspId: d.MSPID, Identity: []byte(c.Identity), ClientTlsCert: []byte(c.TLSCert), ServerTlsCert: []byte(c.TLSCert)})
				})); err != nil {
				return err
			}
			e.Printf("Consenter %s:%d proposed; its operator must now run `fabricctl channel join %s` and let it catch up before the next consenter change.\n", c.Host, c.Port, chName)
		}
	}
	return nil
}
