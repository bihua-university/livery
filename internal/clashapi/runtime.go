package clashapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// StatusError is a controller answer outside 2xx: its HTTP status and the start of its body.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("clash api HTTP %d: %s", e.Code, e.Body)
}

// StatusCode returns the HTTP status of a controller answer err reports, or 0.
func StatusCode(err error) int {
	if se, ok := errors.AsType[*StatusError](err); ok {
		return se.Code
	}
	return 0
}

// TUNConfig is the TUN part of the core's running configuration.
type TUNConfig struct {
	Enable bool   `json:"enable"`
	Device string `json:"device"`
	Stack  string `json:"stack"`
}

// RuntimeConfig is what GET /configs reports of the inbounds the core runs.
type RuntimeConfig struct {
	MixedPort *int       `json:"mixed-port"`
	HTTPPort  *int       `json:"port"`
	SOCKSPort *int       `json:"socks-port"`
	TUN       *TUNConfig `json:"tun"`
}

// InboundPort returns the port local programs reach the core through, mixed first, then HTTP,
// then SOCKS, and whether the core reported its inbounds at all.
func (c RuntimeConfig) InboundPort() (port int, reported bool) {
	for _, p := range []*int{c.MixedPort, c.HTTPPort, c.SOCKSPort} {
		if p != nil && *p > 0 {
			return *p, true
		}
	}
	return 0, c.MixedPort != nil || c.HTTPPort != nil || c.SOCKSPort != nil
}

// Runtime returns the inbounds and TUN state of the running core.
func (c *Client) Runtime(ctx context.Context) (RuntimeConfig, error) {
	resp, err := c.do(ctx, http.MethodGet, "/configs", nil)
	if err != nil {
		return RuntimeConfig{}, err
	}
	var cfg RuntimeConfig
	if err := decodeJSON(resp, &cfg); err != nil {
		return RuntimeConfig{}, err
	}
	return cfg, nil
}

// QueryDNS resolves name's A records through the core's own resolver (GET /dns/query). Cores
// without the endpoint answer ErrUnsupported.
func (c *Client) QueryDNS(ctx context.Context, name string) ([]string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/dns/query?"+url.Values{"name": {name}, "type": {"A"}}.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		resp.Body.Close()
		return nil, ErrUnsupported
	}
	var res struct {
		Status int `json:"Status"`
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		} `json:"Answer"`
	}
	if err := decodeJSON(resp, &res); err != nil {
		return nil, err
	}
	if res.Status != 0 {
		return nil, fmt.Errorf("DNS rcode %d", res.Status)
	}
	var out []string
	for _, ans := range res.Answer {
		if ans.Type == 1 || ans.Type == 28 {
			out = append(out, strings.TrimSpace(ans.Data))
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no A record")
	}
	return out, nil
}
