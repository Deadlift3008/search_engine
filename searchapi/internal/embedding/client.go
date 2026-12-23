// Package embedding calls the gRPC service that turns text into a vector.
package embedding

import (
	"context"
	"fmt"
	"net"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"search_engine/searchapi/internal/embedding/pb"
)

const defaultTimeout = 30 * time.Second

// Client talks to EmbeddingService.
type Client struct {
	conn *grpc.ClientConn
	api  pb.EmbeddingServiceClient
	dims int
}

// New dials addr, for example embedding-service:50051.
func New(addr string, dims int) (*Client, error) {
	if addr == "" {
		return nil, fmt.Errorf("embedding address is empty")
	}
	if dims < 1 {
		return nil, fmt.Errorf("embedding dims must be positive")
	}
	conn, err := grpc.NewClient(
		addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDisableServiceConfig(),
		grpc.WithContextDialer(dialIPv4),
	)
	if err != nil {
		return nil, fmt.Errorf("dial embedding service: %w", err)
	}
	return &Client{conn: conn, api: pb.NewEmbeddingServiceClient(conn), dims: dims}, nil
}

// dialIPv4 opens a TCP connection to an IPv4 address. Docker Desktop publishes
// container ports on IPv4. An IPv6 address is refused here so the resolver
// moves on to the IPv4 address of the same host.
func dialIPv4(ctx context.Context, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return nil, fmt.Errorf("embedding address %s is ipv6", address)
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, "tcp4", address)
}

// Close releases the gRPC connection.
func (c *Client) Close() error {
	return c.conn.Close()
}

// Embed returns the configured vector for text.
func (c *Client) Embed(ctx context.Context, text string) ([]float32, error) {
	callCtx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()
	resp, err := c.api.Embed(callCtx, &pb.EmbedRequest{Text: text})
	if err != nil {
		return nil, err
	}
	vector := resp.GetVector()
	if len(vector) != c.dims {
		return nil, fmt.Errorf("embedding has %d dimensions, want %d", len(vector), c.dims)
	}
	return vector, nil
}
