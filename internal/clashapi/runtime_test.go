package clashapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testClient(t *testing.T, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().(*net.TCPAddr)
	return New("127.0.0.1", addr.Port, "s3cret")
}

func TestRuntimeReportsInboundsAndTUN(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			http.Error(w, `{"message":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"mixed-port":0,"port":7891,"socks-port":0,"tun":{"enable":true,"device":"livery-tun","stack":"mixed"}}`))
	}))
	cfg, err := c.Runtime(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if port, reported := cfg.InboundPort(); port != 7891 || !reported {
		t.Fatalf("InboundPort = %d, %v", port, reported)
	}
	if cfg.TUN == nil || !cfg.TUN.Enable || cfg.TUN.Device != "livery-tun" {
		t.Fatalf("TUN = %+v", cfg.TUN)
	}
	if port, reported := (RuntimeConfig{}).InboundPort(); port != 0 || reported {
		t.Fatalf("empty config: %d, %v", port, reported)
	}
}

func TestStatusErrorKeepsItsMessage(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	}))
	_, err := c.Version(context.Background())
	if StatusCode(err) != http.StatusUnauthorized || err.Error() != "clash api HTTP 401: Unauthorized" {
		t.Fatalf("err = %v (code %d)", err, StatusCode(err))
	}
	if StatusCode(errors.New("other")) != 0 {
		t.Fatal("a plain error has no status")
	}
}

func TestQueryDNS(t *testing.T) {
	var answer string
	var status int
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dns/query" || r.URL.Query().Get("name") != "example.com" || r.URL.Query().Get("type") != "A" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		w.Write([]byte(answer))
	}))
	status, answer = 200, `{"Status":0,"Answer":[{"name":"example.com.","type":5,"TTL":60,"data":"cdn.example.net."},{"name":"cdn.example.net.","type":1,"TTL":60,"data":"198.18.0.4"}]}`
	addrs, err := c.QueryDNS(context.Background(), "example.com")
	if err != nil || len(addrs) != 1 || addrs[0] != "198.18.0.4" {
		t.Fatalf("addrs %v, err %v", addrs, err)
	}
	status, answer = 200, `{"Status":3}`
	if _, err := c.QueryDNS(context.Background(), "example.com"); err == nil {
		t.Fatal("NXDOMAIN should fail")
	}
	status, answer = 404, `404 page not found`
	if _, err := c.QueryDNS(context.Background(), "example.com"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("missing endpoint: %v", err)
	}
	status, answer = 500, `{"message":"DNS section is disabled"}`
	if _, err := c.QueryDNS(context.Background(), "example.com"); StatusCode(err) != 500 {
		t.Fatalf("disabled DNS: %v", err)
	}
}
