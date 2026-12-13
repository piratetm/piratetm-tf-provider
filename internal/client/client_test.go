package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecodeErrorShapes(t *testing.T) {
	cases := []struct {
		name, body    string
		code, message string
		fields        int
	}{
		{"platform", `{"error":{"code":"project_not_empty","message":"not empty","fields":{"vps":"2"}}}`, "project_not_empty", "not empty", 1},
		{"proxied text", `{"error":"Server not found"}`, "", "Server not found", 0},
		{"message only", `{"message":"deleted"}`, "", "deleted", 0},
		{"html", `<html>bad gateway</html>`, "", "Bad Gateway", 0},
		{"empty", ``, "", "Bad Gateway", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := decodeError("GET", "/x", http.StatusBadGateway, []byte(c.body))
			if e.Code != c.code || e.Message != c.message || len(e.Fields) != c.fields {
				t.Fatalf("got code %q message %q fields %v", e.Code, e.Message, e.Fields)
			}
		})
	}
}

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(Config{Endpoint: srv.URL, Token: "tvp_x", ProjectID: "p1", MaxRetries: 3})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRetriesRateLimitedRequests(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tvp_x" || r.Header.Get(ProjectHeader) != "p1" {
			t.Errorf("headers: %v", r.Header)
		}
		if calls.Add(1) < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "ok"})
	})
	var out map[string]string
	if err := c.Do(context.Background(), Request{Method: http.MethodPost, Path: "/cloud/projects", Body: map[string]string{}}, &out); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || out["id"] != "ok" {
		t.Fatalf("calls %d, out %v", calls.Load(), out)
	}
}

func TestCreateIsNotRepeatedAfterGatewayError(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	err := c.Do(context.Background(), Request{Method: http.MethodPost, Path: "/cloud/vps"}, nil)
	if err == nil || calls.Load() != 1 {
		t.Fatalf("err %v, calls %d", err, calls.Load())
	}
}

func TestReadIsRepeatedAfterGatewayError(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"items":[]}`))
	})
	start := time.Now()
	if _, err := c.ListNetworks(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || time.Since(start) > 5*time.Second {
		t.Fatalf("calls %d in %s", calls.Load(), time.Since(start))
	}
}

func TestNotFoundHelpers(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"network_not_found","message":"no such network"}}`))
	})
	err := c.DeleteNetwork(context.Background(), "", "n1")
	if !IsNotFound(err) || !HasCode(err, "network_not_found") || IsConflict(err) {
		t.Fatalf("unexpected %v", err)
	}
}

func TestExtractList(t *testing.T) {
	for _, raw := range []string{`[{"id":1}]`, `{"items":[{"id":1}],"total":1}`, `{"servers":[{"id":1}]}`, `{"ssh_keys":[{"id":"1"}]}`} {
		items, err := DecodeList[struct {
			ID FlexString `json:"id"`
		}](([]byte)(raw), "servers", "ssh_keys")
		if err != nil || len(items) != 1 || items[0].ID.String() != "1" {
			t.Fatalf("%s: %v %v", raw, items, err)
		}
	}
	if items, err := ExtractList([]byte(`{"servers":null}`), "servers"); err != nil || len(items) != 0 {
		t.Fatalf("null list: %v %v", items, err)
	}
	if _, err := ExtractList([]byte(`{"other":[]}`)); err == nil {
		t.Fatal("expected an error for an unknown wrapper")
	}
}

func TestParseVPSOrder(t *testing.T) {
	cases := map[string][2]string{
		`{"server":{"id":0,"server_id":"vps-1"}}`:                           {"", "vps-1"},
		`{"id":42,"server_id":"vps-2"}`:                                     {"42", "vps-2"},
		`{"servers":[{"id":"7","server_id":"vps-3"}]}`:                      {"7", "vps-3"},
		`{"server":{"id":5,"server_id":"vps-4"},"access":{"password":"x"}}`: {"5", "vps-4"},
	}
	for raw, want := range cases {
		got, err := parseVPSOrder([]byte(raw))
		if err != nil || got.ID != want[0] || got.ServerID != want[1] {
			t.Fatalf("%s: %+v %v", raw, got, err)
		}
	}
	if _, err := parseVPSOrder([]byte(`{"failed":{"name":"a","error":"no room"}}`)); err == nil {
		t.Fatal("expected the failure to be reported")
	}
}

func TestPublicAndPrivateAddresses(t *testing.T) {
	v := VPS{IP: "10.64.0.5", Networks: []VPSAddress{{IP: "203.0.113.7"}, {IP: "100.64.1.2"}, {IP: "2001:db8::1"}, {IP: "203.0.113.7"}}}
	if got := v.PublicIPv4(); len(got) != 1 || got[0] != "203.0.113.7" {
		t.Fatalf("public %v", got)
	}
	if got := v.PrivateIPv4(); got != "10.64.0.5" {
		t.Fatalf("private %q", got)
	}
}

func TestNewValidatesConfig(t *testing.T) {
	if _, err := New(Config{Endpoint: "ftp://x", Token: "t"}); err == nil {
		t.Fatal("ftp endpoint accepted")
	}
	if _, err := New(Config{Endpoint: "https://x"}); err == nil {
		t.Fatal("missing token accepted")
	}
	c, err := New(Config{Token: "t"})
	if err != nil || c.Endpoint() != DefaultEndpoint {
		t.Fatalf("default endpoint: %v %v", c, err)
	}
}
