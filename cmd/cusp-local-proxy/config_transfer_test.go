package main

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestConfigTransferDownload(t *testing.T) {
	const joined = "HTTP/1.1 200 OKDate: Mon, 14 Dec 2026 23:14:38 GMTServer: Apache/1.3.11 (Unix)Connection: closeContent-type: application/octet-stream"
	const body = "\x00\xff\r\n\r\n" + joined + "\r\n"
	for _, tc := range []struct {
		name    string
		headers string
	}{
		{"duplicate status", "HTTP/1.1 200 OK\r\n" + joined + "\r\n"},
		{"joined first line", joined + "\r\n"},
		{"interim response", "HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 200 OK\r\n" + joined + "\r\n"},
		{"standard headers", "HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != configTransferPath || r.Method != http.MethodPost {
					t.Errorf("unexpected device request %s %s", r.Method, r.URL.Path)
				}
				if err := r.ParseForm(); err != nil || r.PostForm.Get("download") != "1" {
					t.Errorf("unexpected download form %v (parse error %v)", r.PostForm, err)
				}
				conn, rw, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				// Split the device headers across TLS writes and omit Content-Length
				// so the proxy must stream the download until the device closes.
				rw.WriteString(tc.headers[:32])
				if err := rw.Flush(); err != nil {
					t.Error(err)
					return
				}
				rw.WriteString(tc.headers[32:])
				rw.WriteString("Content-Disposition: attachment; filename=cusp.cfg\r\n\r\n")
				rw.WriteString(body)
				if err := rw.Flush(); err != nil {
					t.Error(err)
				}
			}))
			upstream.TLS = &tls.Config{
				MinVersion:   tls.VersionTLS10,
				MaxVersion:   tls.VersionTLS10,
				CipherSuites: []uint16{tls.TLS_RSA_WITH_3DES_EDE_CBC_SHA},
			}
			upstream.StartTLS()
			defer upstream.Close()

			target, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			proxy := newProxy(config{timeout: time.Second, hostHeader: target.Host}, target)
			local := httptest.NewServer(proxy)
			defer local.Close()
			resp, err := local.Client().Post(local.URL+configTransferPath, "application/x-www-form-urlencoded", strings.NewReader("download=1"))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			download, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, body = %q", resp.StatusCode, download)
			}
			if got := resp.Header.Get("Content-Type"); got != "application/octet-stream" {
				t.Errorf("Content-Type = %q", got)
			}
			if got := resp.Header.Get("Content-Disposition"); got != "attachment; filename=cusp.cfg" {
				t.Errorf("Content-Disposition = %q", got)
			}
			if got := string(download); got != body {
				t.Errorf("download = %q, want %q", got, body)
			}
		})
	}
}
