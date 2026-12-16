package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientLoginAndCall(t *testing.T) {
	var logins atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/login":
			logins.Add(1)
			if r.Method != http.MethodPost {
				t.Fatalf("login method = %s", r.Method)
			}
			var request map[string]any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			if request["username"] != "operator" || request["password"] != "secret" || request["authType"] != "pam" {
				t.Fatalf("unexpected login body: %#v", request)
			}
			_, _ = w.Write([]byte(`{"status":"success","message":"ok","data":{"token":"test-token"},"error":""}`))
		case "/api/info/node":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer test-token" {
				t.Fatalf("unexpected authenticated request: %s %q", r.Method, r.Header.Get("Authorization"))
			}
			if r.Header.Get("User-Agent") != "terraform-provider-sylve/"+providerVersion {
				t.Fatalf("user agent = %q", r.Header.Get("User-Agent"))
			}
			_, _ = w.Write([]byte(`{"status":"success","message":"ok","data":{"hostname":"node1"},"error":""}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := newClient(clientConfig{Endpoint: server.URL, Username: "operator", Password: "secret", AuthType: "pam", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		var result struct {
			Hostname string `json:"hostname"`
		}
		if err := client.call(context.Background(), http.MethodGet, "/info/node", nil, &result); err != nil {
			t.Fatal(err)
		}
		if result.Hostname != "node1" {
			t.Fatalf("hostname = %q", result.Hostname)
		}
	}
	if logins.Load() != 1 {
		t.Fatalf("login calls = %d", logins.Load())
	}
}

func TestClientDirectTokenAndAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer configured-token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"status":"error","message":"vm_not_found","data":null,"error":"missing"}`))
	}))
	defer server.Close()

	client, err := newClient(clientConfig{Endpoint: server.URL + "/api", Token: "configured-token", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	var output any
	err = client.call(context.Background(), http.MethodGet, "/vm/999", nil, &output)
	if err == nil || !vmMissing(err) || !strings.Contains(err.Error(), "vm_not_found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClientNoContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := newClient(clientConfig{Endpoint: server.URL, Token: "token", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.call(context.Background(), http.MethodGet, "/health/http", nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestNewClientConnectionValidation(t *testing.T) {
	tests := []struct {
		name   string
		config clientConfig
		ok     bool
	}{
		{"https token", clientConfig{Endpoint: "https://sylve.example", Token: "token"}, true},
		{"http explicit insecure", clientConfig{Endpoint: "http://sylve.example:8182", Token: "token", Insecure: true}, true},
		{"http rejected by default", clientConfig{Endpoint: "http://sylve.example", Token: "token"}, false},
		{"credentials in URL", clientConfig{Endpoint: "https://user:pass@sylve.example", Token: "token"}, false},
		{"query in URL", clientConfig{Endpoint: "https://sylve.example?x=1", Token: "token"}, false},
		{"CA conflicts with insecure", clientConfig{Endpoint: "https://sylve.example", Token: "token", CAFile: "ca.pem", Insecure: true}, false},
		{"missing auth", clientConfig{Endpoint: "https://sylve.example"}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := newClient(test.config)
			if (err == nil) != test.ok {
				t.Fatalf("error = %v, want success %t", err, test.ok)
			}
		})
	}
}

func TestValidAPIPath(t *testing.T) {
	for _, value := range []string{"/network/switch", "/zfs/datasets?type=filesystem", "/jail/bootstraps?pool=zroot"} {
		if !validAPIPath(value) {
			t.Errorf("expected valid path %q", value)
		}
	}
	for _, value := range []string{"network/switch", "//example.com/path", "https://example.com", "/../auth", "/a/./b", "/path#fragment",
		"/container/301/logs",
		"/container/catalog/builtin/icon",
		"/utilities/downloads/ticket/abc", `/path\\other`, "/auth/users", "/vnc/5900", "/vm/1/console", "/events/stream", "/system/file-explorer/download", "/network/firewall/logs/live"} {
		if validAPIPath(value) {
			t.Errorf("expected invalid path %q", value)
		}
	}
}

func TestRequestTimeouts(t *testing.T) {
	if got := requestTimeout(http.MethodGet, "/vm"); got != 45*time.Second {
		t.Fatalf("GET timeout = %s", got)
	}
	if got := requestTimeout(http.MethodDelete, "/vm/1"); got != 30*time.Minute {
		t.Fatalf("DELETE timeout = %s", got)
	}
	if got := requestTimeout(http.MethodPatch, "/vm/1/options/ram"); got != 2*time.Minute {
		t.Fatalf("PATCH timeout = %s", got)
	}
}

func TestCredentialSessionRefreshesOneGET(t *testing.T) {
	var logins atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/auth/login" {
			login := logins.Add(1)
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"token":"token-%d"}}`, login)
			return
		}
		if r.Header.Get("Authorization") == "Bearer token-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":"error","message":"unauthorized","error":"expired"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"hostname":"node1"}}`))
	}))
	defer server.Close()

	client, err := newClient(clientConfig{Endpoint: server.URL, Username: "operator", Password: "secret", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Hostname string `json:"hostname"`
	}
	if err := client.call(context.Background(), http.MethodGet, "/info/node", nil, &result); err != nil {
		t.Fatal(err)
	}
	if result.Hostname != "node1" || logins.Load() != 2 {
		t.Fatalf("result = %#v, logins = %d", result, logins.Load())
	}
}
