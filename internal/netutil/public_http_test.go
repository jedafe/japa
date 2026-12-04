package netutil

import (
	"context"
	"net"
	"testing"
)

func TestIsPublicIP(t *testing.T) {
	tests := []struct {
		ip   string
		want bool
	}{
		{"8.8.8.8", true},
		{"1.1.1.1", true},
		{"10.0.0.1", false},
		{"172.16.0.1", false},
		{"192.168.1.1", false},
		{"127.0.0.1", false},
		{"100.64.0.1", false},
		{"192.0.2.1", false},
		{"198.51.100.1", false},
		{"203.0.113.1", false},
		{"169.254.1.1", false},
		{"224.0.0.1", false},
		{"::1", false},
		{"fc00::1", false},
		{"2606:4700:4700::1111", true},
	}
	for _, tc := range tests {
		if got := IsPublicIP(net.ParseIP(tc.ip)); got != tc.want {
			t.Errorf("IsPublicIP(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestPublicTransportRejectsLoopback(t *testing.T) {
	tr := PublicTransport(false)
	conn, err := tr.DialContext(context.Background(), "tcp", "localhost:80")
	if conn != nil {
		_ = conn.Close()
	}
	if err == nil {
		t.Fatal("PublicTransport(false) dialed loopback")
	}
}
