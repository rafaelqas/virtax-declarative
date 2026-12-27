package client

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestEndpoints(t *testing.T) {
	for _, api := range []string{"", "http://api.example.org", "api.example.org", "https://127.0.0.1", "https://a:443", "https://name@host", "https://host/path", "https://bad..host", "10.0.0.2"} {
		if _, _, e := endpoint(api); e == nil {
			t.Errorf("accepted %q", api)
		}
	}
	for _, api := range []string{"https://api.example.org/", "127.0.0.1", "::1"} {
		target, creds, e := endpoint(api)
		if e != nil {
			t.Fatal(e)
		}
		if strings.HasPrefix(api, "https") && (target != "api.example.org:443" || creds.Info().SecurityProtocol != "tls" || creds.Info().ServerName != "api.example.org") {
			t.Fatal("missing TLS identity")
		}
		if !strings.HasPrefix(api, "https") && !strings.HasSuffix(target, ":7400") {
			t.Fatal(target)
		}
	}
}

func TestBearer(t *testing.T) {
	t.Setenv("VIRTAX_API", "https://api.example.org")
	t.Setenv("VIRTAX_API_KEY", "")
	if _, err := New("stack", time.Second); err == nil {
		t.Fatal("accepted missing key")
	}
	t.Setenv("VIRTAX_API_KEY", "invalid\n")
	if _, err := New("stack", time.Second); err == nil || strings.Contains(err.Error(), "invalid\n") {
		t.Fatal("bad key handling")
	}
	value := t.Name()
	t.Setenv("VIRTAX_API_KEY", value)
	c, err := New("stack", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b := bearer{key: value, tls: true}
	md, err := b.GetRequestMetadata(context.Background())
	if err != nil || md["authorization"] != "Bearer "+value || !b.RequireTransportSecurity() {
		t.Fatal("wrong authentication metadata")
	}
}
