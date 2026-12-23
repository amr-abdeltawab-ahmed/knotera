package safenet

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestPermitted(t *testing.T) {
	for _, ip := range []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0",
		"224.0.0.1", "255.255.255.255", "198.18.0.1", "::1", "::", "fe80::1", "fe80::1%eth0", "fd00:ec2::254",
		"ff02::1", "::ffff:127.0.0.1", "::ffff:169.254.169.254", "::127.0.0.1", "64:ff9b::7f00:1", "2002:7f00:1::",
	} {
		if permitted(netip.MustParseAddr(ip), nil) {
			t.Errorf("%s must be blocked", ip)
		}
	}
	for _, ip := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if !permitted(netip.MustParseAddr(ip), nil) {
			t.Errorf("%s must be permitted", ip)
		}
	}
	if !permitted(netip.MustParseAddr("10.1.2.3"), parse("10.1.0.0/16")) {
		t.Error("an allowed private range must be permitted")
	}
}

func TestClient(t *testing.T) {
	server := httptest.NewServer(http.RedirectHandler("/elsewhere", http.StatusFound))
	defer server.Close()

	byName := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	for _, url := range []string{server.URL, byName} {
		if _, err := NewClient(NewDialer(nil)).Get(url); !errors.Is(err, ErrBlocked) {
			t.Errorf("GET %s: got %v, want ErrBlocked", url, err)
		}
	}
	res, err := NewClient(NewDialer(parse("127.0.0.0/8"))).Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Errorf("redirect was followed: %d", res.StatusCode)
	}
}
