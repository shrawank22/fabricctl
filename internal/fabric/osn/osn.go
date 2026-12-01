// Package osn is a native client for the orderer channel participation API (what osnadmin
// does), over mutual TLS with an orderer-org admin's TLS client certificate.
// Fabric 3.1.2+ adds config-update submission and block fetch to this API.
package osn

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"
)

type Client struct {
	Endpoint string // host:port of the admin listener
	http     *http.Client
}

// TLSMaterial holds PEM data for mTLS.
type TLSMaterial struct {
	CACert     []byte // orderer TLS CA root
	ClientCert []byte
	ClientKey  []byte
}

func New(endpoint string, m TLSMaterial) (*Client, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(m.CACert) {
		return nil, errors.New("osn: invalid TLS CA certificate")
	}
	pair, err := tls.X509KeyPair(m.ClientCert, m.ClientKey)
	if err != nil {
		return nil, fmt.Errorf("osn: client key pair: %w", err)
	}
	return &Client{
		Endpoint: endpoint,
		http: &http.Client{
			Timeout: 60 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{
				RootCAs: pool, Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12,
			}},
		},
	}, nil
}

// ChannelInfo mirrors orderer/common/types.ChannelInfo.
type ChannelInfo struct {
	Name              string `json:"name"`
	URL               string `json:"url"`
	ConsensusRelation string `json:"consensusRelation"`
	Status            string `json:"status"`
	Height            uint64 `json:"height"`
}

// ErrNotFound is returned when the channel does not exist on the orderer.
var ErrNotFound = errors.New("channel not found on orderer")

// ErrAlreadyExists is returned when joining a channel the orderer already has.
var ErrAlreadyExists = errors.New("orderer already joined channel")

func (c *Client) url(p string) string { return "https://" + c.Endpoint + "/participation/v1/" + p }

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, ctype string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.url(path), body)
	if err != nil {
		return nil, 0, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 200<<20))
	return data, resp.StatusCode, err
}

func apiError(op string, status int, body []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return fmt.Errorf("%s: HTTP %d: %s", op, status, e.Error)
	}
	return fmt.Errorf("%s: HTTP %d: %s", op, status, string(body))
}

// List returns the channels the orderer participates in.
func (c *Client) List(ctx context.Context) ([]string, error) {
	data, status, err := c.do(ctx, http.MethodGet, "channels", nil, "")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, apiError("list channels", status, data)
	}
	var res struct {
		Channels []struct {
			Name string `json:"name"`
		} `json:"channels"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]string, len(res.Channels))
	for i, ch := range res.Channels {
		out[i] = ch.Name
	}
	return out, nil
}

// Info returns status and height of one channel.
func (c *Client) Info(ctx context.Context, channel string) (*ChannelInfo, error) {
	data, status, err := c.do(ctx, http.MethodGet, "channels/"+channel, nil, "")
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if status != http.StatusOK {
		return nil, apiError("channel info", status, data)
	}
	var info ChannelInfo
	return &info, json.Unmarshal(data, &info)
}

func multipartFile(field, filename string, data []byte) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(data); err != nil {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

// Join makes the orderer join a channel from a config block (genesis or latest config).
func (c *Client) Join(ctx context.Context, configBlock []byte) (*ChannelInfo, error) {
	body, ctype, err := multipartFile("config-block", "config.block", configBlock)
	if err != nil {
		return nil, err
	}
	data, status, err := c.do(ctx, http.MethodPost, "channels", body, ctype)
	if err != nil {
		return nil, err
	}
	if status == http.StatusMethodNotAllowed {
		return nil, ErrAlreadyExists
	}
	if status != http.StatusCreated {
		return nil, apiError("join channel", status, data)
	}
	var info ChannelInfo
	return &info, json.Unmarshal(data, &info)
}

// Remove removes the channel from this orderer (its ledger is deleted on that node).
func (c *Client) Remove(ctx context.Context, channel string) error {
	data, status, err := c.do(ctx, http.MethodDelete, "channels/"+channel, nil, "")
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return nil
	}
	if status != http.StatusNoContent {
		return apiError("remove channel", status, data)
	}
	return nil
}

// FetchBlock returns a block by number or "newest" | "oldest" | "config".
func (c *Client) FetchBlock(ctx context.Context, channel, id string) (*cb.Block, error) {
	data, status, err := c.do(ctx, http.MethodGet, "channels/"+channel+"/blocks/"+id, nil, "")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, apiError("fetch block", status, data)
	}
	var b cb.Block
	return &b, proto.Unmarshal(data, &b)
}

// Update submits a signed config update envelope (Fabric 3.1.2+).
func (c *Client) Update(ctx context.Context, env *cb.Envelope) error {
	raw, err := proto.Marshal(env)
	if err != nil {
		return err
	}
	body, ctype, err := multipartFile("config-update-envelope", "config-update.envelope", raw)
	if err != nil {
		return err
	}
	data, status, err := c.do(ctx, http.MethodPut, "channels", body, ctype)
	if err != nil {
		return err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return apiError("config update", status, data)
	}
	return nil
}
