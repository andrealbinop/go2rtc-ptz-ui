package proxy

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/http/httputil"
	"net/url"

	"github.com/andrealbinop/go2rtc-ptz-ui/internal/config"
)

// AllowedGo2RTCPaths lists the only upstream go2rtc paths exposed by the proxy.
var AllowedGo2RTCPaths = []string{
	"/video-stream.js",
	"/video-rtc.js",
	"/api/ws",
	"/api/webrtc",
}

// BasicAuthMiddleware enforces constant-time HTTP Basic Auth on all routes
// except /healthz when auth is enabled.
func BasicAuthMiddleware(auth config.APIAuth, next http.Handler) http.Handler {
	if !auth.Enabled() {
		return next
	}

	expectedUser := sha256.Sum256([]byte(auth.Username))
	expectedPass := sha256.Sum256([]byte(auth.Password))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}

		user, pass, ok := r.BasicAuth()
		gotUser := sha256.Sum256([]byte(user))
		gotPass := sha256.Sum256([]byte(pass))

		userMatch := subtle.ConstantTimeCompare(gotUser[:], expectedUser[:])
		passMatch := subtle.ConstantTimeCompare(gotPass[:], expectedPass[:])

		if !ok || userMatch != 1 || passMatch != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="go2rtc-ptz-ui"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// NewGo2RTCProxy returns a reverse proxy targeting go2rtc that injects
// Basic Auth credentials upstream when configured.
func NewGo2RTCProxy(target *url.URL, auth config.APIAuth) *httputil.ReverseProxy {
	var encodedAuth string
	if auth.Enabled() {
		encodedAuth = base64.StdEncoding.EncodeToString([]byte(auth.Username + ":" + auth.Password))
	}

	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			// Preserve the browser-facing Host: go2rtc's WebSocket upgrader rejects the
			// handshake (403) when the Origin host differs from the request Host.
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
			if encodedAuth != "" {
				pr.Out.Header.Set("Authorization", "Basic "+encodedAuth)
			}
		},
	}
}

// RegisterGo2RTCPaths mounts only the allowed streaming/signaling paths on mux.
func RegisterGo2RTCPaths(mux *http.ServeMux, p http.Handler) {
	for _, path := range AllowedGo2RTCPaths {
		mux.Handle(path, p)
	}
}
