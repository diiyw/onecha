package chat

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestStartupDialContinuesAfterPermissionIsGranted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()
		attempts := 0
		dial := func(context.Context, string, string) (net.Conn, error) {
			attempts++
			if attempts == 1 {
				return nil, &net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH}
			}
			return client, nil
		}

		conn, err := dialWhileAuthorizing(t.Context(), dial, "tcp", "device.local:80")
		if err != nil || conn != client || attempts != 2 {
			t.Fatalf("dial returned %v, %v after %d attempts", conn, err, attempts)
		}
	})
}

func TestStartupDialLeavesConnectionRefusedUntouched(t *testing.T) {
	attempts := 0
	dial := func(context.Context, string, string) (net.Conn, error) {
		attempts++
		return nil, syscall.ECONNREFUSED
	}
	conn, err := dialWhileAuthorizing(t.Context(), dial, "tcp", "device.local:80")
	if conn != nil || !errors.Is(err, syscall.ECONNREFUSED) || attempts != 1 {
		t.Fatalf("dial returned %v, %v after %d attempts", conn, err, attempts)
	}
}

func TestStartupDialTimesOutWhileWaitingForPermission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dial := func(context.Context, string, string) (net.Conn, error) {
			return nil, syscall.EHOSTUNREACH
		}
		start := time.Now()
		conn, err := dialWhileAuthorizing(t.Context(), dial, "tcp", "device.local:80")
		if conn != nil || !errors.Is(err, syscall.EHOSTUNREACH) || !strings.Contains(err.Error(), "系统设置") {
			t.Fatalf("dial returned %v, %v", conn, err)
		}
		if elapsed := time.Since(start); elapsed != 30*time.Second {
			t.Fatalf("dial took %s", elapsed)
		}
	})
}
