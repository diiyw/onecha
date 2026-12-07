package chat

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"time"
)

var startupMCPTransport = sync.OnceValue(func() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return dialWhileAuthorizing(ctx, dial, network, address)
	}
	return transport
})

// The first iOS local network operation can fail while the system alert is
// still on screen. Retry the dial before sending the MCP request.
func dialWhileAuthorizing(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error), network, address string) (net.Conn, error) {
	conn, err := dial(ctx, network, address)
	if !canWaitForNetworkPermission(err) {
		return conn, err
	}

	timeout := fmt.Errorf("连接未建立。如使用局域网服务器，请在系统设置中允许 Onecha 访问局域网：%w", err)
	wait, cancel := context.WithTimeoutCause(ctx, 30*time.Second, timeout)
	defer cancel()
	retry := time.NewTicker(time.Second)
	defer retry.Stop()
	for {
		select {
		case <-wait.Done():
			return nil, context.Cause(wait)
		case <-retry.C:
			if wait.Err() != nil {
				return nil, context.Cause(wait)
			}
			conn, err = dial(wait, network, address)
			if err != nil && wait.Err() != nil {
				return nil, context.Cause(wait)
			}
			if !canWaitForNetworkPermission(err) {
				return conn, err
			}
		}
	}
}

func canWaitForNetworkPermission(err error) bool {
	if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return true
	}
	var dnsError *net.DNSError
	return errors.As(err, &dnsError) &&
		strings.HasSuffix(strings.ToLower(strings.TrimSuffix(dnsError.Name, ".")), ".local")
}
