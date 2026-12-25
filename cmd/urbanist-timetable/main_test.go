package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"testing"
)

// TestMain keeps tests off live servers and out of the cache of whoever
// runs them: commands reach for a catalog system's real feeds and save what
// they load, and only local fakes may answer.
func TestMain(m *testing.M) {
	transport := http.DefaultTransport.(*http.Transport)
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); host != "127.0.0.1" && host != "::1" {
			return nil, fmt.Errorf("test tried to reach %s", addr)
		}
		return new(net.Dialer).DialContext(ctx, network, addr)
	}
	os.Exit(runWithCache(m))
}

func runWithCache(m *testing.M) int {
	cache, err := os.MkdirTemp("", "urbanist-timetable-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(cache) }()
	if err := os.Setenv("TIMETABLE_CACHE", cache); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}
