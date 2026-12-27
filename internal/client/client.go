package client

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"virtax-declarative/internal/proto/control/disk"
	"virtax-declarative/internal/proto/control/machine"
	"virtax-declarative/internal/proto/control/network"
	"virtax-declarative/internal/proto/control/point"
)

type Client struct {
	Network    network.NetworkClient
	Disk       disk.DiskClient
	Machine    machine.MachineClient
	Point      point.PointClient
	Stack      string
	Timeout    time.Duration
	CreateLock sync.Mutex
	conn       *grpc.ClientConn
}

var dnsLabel = regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")
var badAPI = errors.New("set VIRTAX_API to https:// plus a DNS name, or 127.0.0.1 for a local control tunnel")

func endpoint(api string) (string, credentials.TransportCredentials, error) {
	if api == "127.0.0.1" || api == "::1" {
		return net.JoinHostPort(api, "7400"), insecure.NewCredentials(), nil
	}
	if !strings.HasPrefix(api, "https://") {
		return "", nil, badAPI
	}
	host := strings.TrimSuffix(strings.TrimPrefix(api, "https://"), "/")
	if len(host) > 253 || strings.Trim(host, "0123456789.") == "" {
		return "", nil, badAPI
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if !dnsLabel.MatchString(label) {
			return "", nil, badAPI
		}
	}
	return net.JoinHostPort(host, "443"), credentials.NewTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}), nil
}

func New(stack string, timeout time.Duration) (*Client, error) {
	target, transport, err := endpoint(os.Getenv("VIRTAX_API"))
	if err != nil {
		return nil, err
	}
	opts := []grpc.DialOption{grpc.WithTransportCredentials(transport), grpc.WithDisableRetry()}
	key := os.Getenv("VIRTAX_API_KEY")
	if transport.Info().SecurityProtocol == "tls" && key == "" {
		return nil, errors.New("set VIRTAX_API_KEY for the remote API")
	}
	if key != "" {
		if strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			return nil, errors.New("VIRTAX_API_KEY contains invalid characters")
		}
		opts = append(opts, grpc.WithPerRPCCredentials(bearer{key: key, tls: transport.Info().SecurityProtocol == "tls"}))
	}
	conn, err := grpc.NewClient("passthrough:///"+target, opts...)
	if err != nil {
		return nil, errors.New("cannot configure Virtax gRPC connection")
	}
	return &Client{Stack: stack, Timeout: timeout, conn: conn, Network: network.NewNetworkClient(conn), Disk: disk.NewDiskClient(conn), Machine: machine.NewMachineClient(conn), Point: point.NewPointClient(conn)}, nil
}

func (c *Client) Close() error { return c.conn.Close() }

type bearer struct {
	key string
	tls bool
}

func (b bearer) RequireTransportSecurity() bool { return b.tls }
func (b bearer) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + b.key}, nil
}
