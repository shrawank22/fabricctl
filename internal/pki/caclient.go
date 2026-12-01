package pki

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// CAClient speaks the Fabric CA REST API directly (no fabric-ca Go library dependency).
type CAClient struct {
	URL    string // https://host:port
	CAName string
	http   *http.Client
}

// NewCAClient trusts only the given CA TLS root.
func NewCAClient(url, caName string, tlsRootPEM []byte) (*CAClient, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(tlsRootPEM) {
		return nil, fmt.Errorf("invalid CA TLS root for %s", url)
	}
	return &CAClient{
		URL:    strings.TrimSuffix(url, "/"),
		CAName: caName,
		http: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}},
		},
	}, nil
}

type caResponse struct {
	Success bool            `json:"success"`
	Result  json.RawMessage `json:"result"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
}

// CAError is a structured error from the CA.
type CAError struct {
	Code    int
	Message string
}

func (e *CAError) Error() string { return fmt.Sprintf("fabric-ca error %d: %s", e.Code, e.Message) }

func (c *CAClient) do(ctx context.Context, path string, body any, auth func(*http.Request, []byte) error, out any) error {
	var data []byte
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != nil {
		if err := auth(req, data); err != nil {
			return err
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return err
	}
	var r caResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("%s %s: HTTP %d: %s", http.MethodPost, path, resp.StatusCode, string(raw))
	}
	if !r.Success {
		if len(r.Errors) > 0 {
			return &CAError{Code: r.Errors[0].Code, Message: r.Errors[0].Message}
		}
		return fmt.Errorf("%s: HTTP %d", path, resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

// Enrollment is the outcome of an admin-side enrollment.
type Enrollment struct {
	CertPEM  []byte
	ChainPEM []byte // CA chain (root[+intermediates])
	KeyPEM   []byte
}

// AttrReq requests an attribute in the enrollment certificate.
type AttrReq struct {
	Name     string `json:"name"`
	Optional bool   `json:"optional,omitempty"`
}

// Enroll generates a key locally and enrolls with basic auth. Used for admin/user identities
// that live on the admin machine (never for node identities).
func (c *CAClient) Enroll(ctx context.Context, id, secret, profile string, hosts []string, attrs []AttrReq) (*Enrollment, error) {
	key, err := GenerateKey()
	if err != nil {
		return nil, err
	}
	csr, err := CSR(key, id, hosts)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"certificate_request": string(csr), "caname": c.CAName}
	if profile != "" {
		body["profile"] = profile
	}
	if len(attrs) > 0 {
		body["attr_reqs"] = attrs
	}
	var res struct {
		Cert       string `json:"Cert"`
		ServerInfo struct {
			CAChain string `json:"CAChain"`
		} `json:"ServerInfo"`
	}
	err = c.do(ctx, "/api/v1/enroll", body, func(r *http.Request, _ []byte) error {
		r.SetBasicAuth(id, secret)
		return nil
	}, &res)
	if err != nil {
		return nil, fmt.Errorf("enroll %s at %s: %w", id, c.URL, err)
	}
	cert, err := base64.StdEncoding.DecodeString(res.Cert)
	if err != nil {
		return nil, err
	}
	chain, err := base64.StdEncoding.DecodeString(res.ServerInfo.CAChain)
	if err != nil {
		return nil, err
	}
	kp, err := KeyPEM(key)
	if err != nil {
		return nil, err
	}
	return &Enrollment{CertPEM: cert, ChainPEM: chain, KeyPEM: kp}, nil
}

// tokenAuth builds Fabric CA's token: b64(cert) "." b64(sig over method.b64(uri).b64(body).b64(cert)).
func tokenAuth(reg *SigningIdentity) func(*http.Request, []byte) error {
	return func(r *http.Request, body []byte) error {
		b64cert := base64.StdEncoding.EncodeToString(reg.CertPEM)
		payload := r.Method + "." + base64.StdEncoding.EncodeToString([]byte(r.URL.RequestURI())) + "." +
			base64.StdEncoding.EncodeToString(body) + "." + b64cert
		sig, err := SignECDSA(reg.Key, []byte(payload))
		if err != nil {
			return err
		}
		r.Header.Set("Authorization", b64cert+"."+base64.StdEncoding.EncodeToString(sig))
		return nil
	}
}

// Attr is a registered identity attribute (ECert=true puts it in certificates by default).
type Attr struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	ECert bool   `json:"ecert"`
}

// RegisterRequest registers a new identity.
type RegisterRequest struct {
	ID             string `json:"id"`
	Type           string `json:"type"`
	Secret         string `json:"secret"`
	MaxEnrollments int    `json:"max_enrollments"`
	Affiliation    string `json:"affiliation"`
	Attrs          []Attr `json:"attrs,omitempty"`
	CAName         string `json:"caname"`
}

// Register registers an identity using the registrar's token. Already-registered identities
// are not an error (idempotent re-runs); the stored secret remains valid.
func (c *CAClient) Register(ctx context.Context, registrar *SigningIdentity, req RegisterRequest) error {
	req.CAName = c.CAName
	if req.MaxEnrollments == 0 {
		req.MaxEnrollments = -1
	}
	err := c.do(ctx, "/api/v1/register", req, tokenAuth(registrar), nil)
	if e := (*CAError)(nil); errors.As(err, &e) && strings.Contains(e.Message, "already registered") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("register %s at %s: %w", req.ID, c.URL, err)
	}
	return nil
}

// Revoke revokes a certificate (by serial+AKI) or every certificate of an identity, and
// returns the freshly generated CRL (PEM).
func (c *CAClient) Revoke(ctx context.Context, registrar *SigningIdentity, id string, cert *x509.Certificate, reason string) ([]byte, error) {
	body := map[string]any{"caname": c.CAName, "reason": reason, "gencrl": true}
	if cert != nil {
		body["serial"] = hex.EncodeToString(cert.SerialNumber.Bytes())
		body["aki"] = hex.EncodeToString(cert.AuthorityKeyId)
	} else {
		body["id"] = id
	}
	var res struct {
		CRL string `json:"CRL"`
	}
	if err := c.do(ctx, "/api/v1/revoke", body, tokenAuth(registrar), &res); err != nil {
		return nil, fmt.Errorf("revoke at %s: %w", c.URL, err)
	}
	return base64.StdEncoding.DecodeString(res.CRL)
}

// CAInfo returns the CA's certificate chain (used to verify CA identity).
func (c *CAClient) CAInfo(ctx context.Context) ([]byte, error) {
	var res struct {
		CAChain string `json:"CAChain"`
	}
	if err := c.do(ctx, "/api/v1/cainfo", map[string]string{"caname": c.CAName}, nil, &res); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.CAChain)
}

// Reenroll obtains a new certificate for an existing identity, authenticating with its current
// certificate and key (token auth). A new key is generated unless reuseKey.
func (c *CAClient) Reenroll(ctx context.Context, current *SigningIdentity, cn string, reuseKey bool) (*Enrollment, error) {
	key := current.Key
	if !reuseKey {
		var err error
		if key, err = GenerateKey(); err != nil {
			return nil, err
		}
	}
	csr, err := CSR(key, cn, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Cert       string `json:"Cert"`
		ServerInfo struct {
			CAChain string `json:"CAChain"`
		} `json:"ServerInfo"`
	}
	body := map[string]any{"certificate_request": string(csr), "caname": c.CAName}
	if err := c.do(ctx, "/api/v1/reenroll", body, tokenAuth(current), &res); err != nil {
		return nil, fmt.Errorf("reenroll %s at %s: %w", cn, c.URL, err)
	}
	cert, err := base64.StdEncoding.DecodeString(res.Cert)
	if err != nil {
		return nil, err
	}
	chain, err := base64.StdEncoding.DecodeString(res.ServerInfo.CAChain)
	if err != nil {
		return nil, err
	}
	kp, err := KeyPEM(key)
	if err != nil {
		return nil, err
	}
	return &Enrollment{CertPEM: cert, ChainPEM: chain, KeyPEM: kp}, nil
}
