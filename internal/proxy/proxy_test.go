package proxy

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/andrealbinop/go2rtc-ptz-ui/internal/config"
)

func TestBasicAuthMiddleware(t *testing.T) {
	auth := config.APIAuth{Username: "alice", Password: "s3cr3t"}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/api/cameras", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("[]"))
	})

	handler := BasicAuthMiddleware(auth, mux)

	t.Run("healthz bypasses auth", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})

	t.Run("missing credentials returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/cameras", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got == "" {
			t.Fatal("expected WWW-Authenticate header")
		}
	})

	t.Run("wrong credentials returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/cameras", nil)
		req.SetBasicAuth("alice", "wrong")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("valid credentials succeed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/cameras", nil)
		req.SetBasicAuth("alice", "s3cr3t")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})
}

func TestScopedGo2RTCProxyAndAuthInjection(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "alice" || pass != "s3cr3t" {
			http.Error(w, "upstream unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/video-stream.js":
			_, _ = w.Write([]byte("// video-stream"))
		case "/api/ws":
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				hj, ok := w.(http.Hijacker)
				if !ok {
					http.Error(w, "hijack unsupported", http.StatusInternalServerError)
					return
				}
				conn, rw, err := hj.Hijack()
				if err != nil {
					return
				}
				defer conn.Close()
				_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\nhello-ws")
				_ = rw.Flush()
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		default:
			_, _ = w.Write([]byte("unexpected path: " + r.URL.Path))
		}
	}))
	defer upstream.Close()

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	auth := config.APIAuth{Username: "alice", Password: "s3cr3t"}
	mux := http.NewServeMux()
	RegisterGo2RTCPaths(mux, NewGo2RTCProxy(target, auth))

	srv := httptest.NewServer(BasicAuthMiddleware(auth, mux))
	defer srv.Close()

	// Allowed path succeeds and injects Basic Auth upstream.
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/video-stream.js", nil)
	req.SetBasicAuth("alice", "s3cr3t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "// video-stream" {
		t.Fatalf("unexpected /video-stream.js response: %d %q", resp.StatusCode, body)
	}

	// Admin path is NOT exposed.
	reqAdmin, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/config", nil)
	reqAdmin.SetBasicAuth("alice", "s3cr3t")
	respAdmin, err := http.DefaultClient.Do(reqAdmin)
	if err != nil {
		t.Fatal(err)
	}
	respAdmin.Body.Close()
	if respAdmin.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for /api/config, got %d", respAdmin.StatusCode)
	}

	// WebSocket upgrade on /api/ws succeeds.
	srvURL, _ := url.Parse(srv.URL)
	wsReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/ws?src=sala", nil)
	wsReq.SetBasicAuth("alice", "s3cr3t")
	wsReq.Header.Set("Connection", "Upgrade")
	wsReq.Header.Set("Upgrade", "websocket")

	conn, err := (&http.Client{}).Do(wsReq)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Body.Close()
	if conn.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("expected 101 Switching Protocols on %s, got %d", srvURL.Host, conn.StatusCode)
	}
	reader := bufio.NewReader(conn.Body)
	buf := make([]byte, 8)
	if _, err := io.ReadFull(reader, buf); err != nil {
		t.Fatalf("failed reading upgraded stream: %v", err)
	}
	if string(buf) != "hello-ws" {
		t.Fatalf("got %q, want hello-ws", buf)
	}
}

func TestProxyPreservesIncomingHost(t *testing.T) {
	var gotHost string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	p := NewGo2RTCProxy(target, config.APIAuth{})

	req := httptest.NewRequest(http.MethodGet, "/api/ws?src=sala", nil)
	req.Host = "cameras.example.com"
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if gotHost != "cameras.example.com" {
		t.Fatalf("upstream Host = %q, want cameras.example.com", gotHost)
	}
}
