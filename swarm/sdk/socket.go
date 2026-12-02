package sdk

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"time"
)

// NewUnixClient connects to the private HTTP socket used by swarmd.
func NewUnixClient(socket, mission, actor string) (*Client, error) {
	address, err := filepath.Abs(socket)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", address)
	}}
	return NewClient("http://swarm.local", mission, actor, &http.Client{Transport: transport, Timeout: 15 * time.Second})
}
