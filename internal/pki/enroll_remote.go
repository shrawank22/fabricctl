package pki

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/your-org/fabricctl/internal/host"
)

// RemoteEnroll describes an enrollment executed ON the node's host: a pinned fabric-ca-client
// container generates the private key directly into the node's directory there. Only the
// public certificate is read back by the caller.
type RemoteEnroll struct {
	Image     string // pinned fabric-ca image
	User      string // uid:gid of the host login user; output is chowned to it, keys 0600
	CAURL     string // https://addr:port as reachable from the host
	CAName    string
	TLSRoot   string // host path of the CA server TLS root
	ID        string
	Secret    string
	Profile   string // "" (ecert) or "tls"
	Hosts     []string
	OutDir    string // host path; becomes an MSP dir (msp/) or TLS dir (tls/)
	TLSLayout bool   // rewrite MSP layout to server.key/server.crt/ca.crt
	EnvDir    string // admin-side dir for the transient env file carrying the secret
}

// Run executes the enrollment. The enrollment secret travels in an env file that the local
// docker CLI reads and sends over the (SSH) docker context; it never touches the remote disk.
func (r RemoteEnroll) Run(ctx context.Context, h host.Host) error {
	envFile, err := os.CreateTemp(r.EnvDir, "enroll-*.env")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(envFile.Name()) }()
	u := strings.TrimPrefix(r.CAURL, "https://")
	if _, err := fmt.Fprintf(envFile, "FABRIC_CA_CLIENT_URL=https://%s:%s@%s\n", r.ID, r.Secret, u); err != nil {
		_ = envFile.Close()
		return err
	}
	if err := envFile.Close(); err != nil {
		return err
	}

	out := r.OutDir
	tmp := out + ".enroll"
	script := []string{
		"set -eu",
		"umask 077",
		"rm -rf " + host.ShellQuote(tmp),
		"export FABRIC_CA_CLIENT_HOME=" + host.ShellQuote(tmp+"/home"),
		fmt.Sprintf("fabric-ca-client enroll --caname %s --tls.certfiles %s --csr.hosts %s -M %s %s",
			host.ShellQuote(r.CAName), host.ShellQuote(r.TLSRoot), host.ShellQuote(strings.Join(r.Hosts, ",")),
			host.ShellQuote(tmp+"/msp"), profileFlag(r.Profile)),
	}
	if r.TLSLayout {
		script = append(script,
			"mkdir -p "+host.ShellQuote(tmp+"/out"),
			"cp "+host.ShellQuote(tmp+"/msp/keystore/")+"* "+host.ShellQuote(tmp+"/out/server.key"),
			"cp "+host.ShellQuote(tmp+"/msp/signcerts/")+"* "+host.ShellQuote(tmp+"/out/server.crt"),
			"cat \"$(ls -d "+host.ShellQuote(tmp+"/msp/tlscacerts/")+"* "+host.ShellQuote(tmp+"/msp/cacerts/")+"* 2>/dev/null | head -n1)\" > "+host.ShellQuote(tmp+"/out/ca.crt"),
		)
	} else {
		script = append(script,
			"mkdir -p "+host.ShellQuote(tmp+"/out"),
			"cp -r "+host.ShellQuote(tmp+"/msp/")+". "+host.ShellQuote(tmp+"/out/"),
			"for f in "+host.ShellQuote(tmp+"/out/cacerts/")+"*; do mv \"$f\" "+host.ShellQuote(tmp+"/out/cacerts/ca.pem")+"; done",
			"rm -rf "+host.ShellQuote(tmp+"/out/IssuerPublicKey")+" "+host.ShellQuote(tmp+"/out/IssuerRevocationPublicKey")+" "+host.ShellQuote(tmp+"/out/user"),
		)
	}
	script = append(script,
		"find "+host.ShellQuote(tmp+"/out")+" -type f -exec chmod 0644 {} +",
		"find "+host.ShellQuote(tmp+"/out")+" \\( -name '*_sk' -o -name 'server.key' \\) -exec chmod 0600 {} +",
		"rm -rf "+host.ShellQuote(out),
		"mv "+host.ShellQuote(tmp+"/out")+" "+host.ShellQuote(out),
		"rm -rf "+host.ShellQuote(tmp),
		// Hand everything to the host login user (also repairs root-owned leftovers).
		"chown -R \"$OWNER\" "+host.ShellQuote(path.Dir(out)),
	)

	// The container runs as root (so stale root-owned directories never block it) and
	// chowns its output to the host login user at the end.
	parent := path.Dir(out)
	if _, err := h.Run(ctx, "umask 077 && mkdir -p "+host.ShellQuote(parent)+" 2>/dev/null || true", nil); err != nil {
		return err
	}
	args := []string{"run", "--rm", "--pull", "never", "--network", "host",
		"--env-file", envFile.Name(), "-e", "OWNER=" + r.User,
		"-v", parent + ":" + parent,
		"-v", r.TLSRoot + ":" + r.TLSRoot + ":ro",
		r.Image, "sh", "-c", strings.Join(script, "\n")}
	if _, err := h.Docker(ctx, nil, args...); err != nil {
		return fmt.Errorf("enroll %s on host %s: %w", r.ID, h.Name(), err)
	}
	return nil
}

func profileFlag(p string) string {
	if p == "" {
		return ""
	}
	return "--enrollment.profile " + host.ShellQuote(p)
}
