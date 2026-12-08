package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/andrealbinop/go2rtc-ptz-ui/internal/config"
	"github.com/andrealbinop/go2rtc-ptz-ui/internal/onvif"
)

func TestServerEndpoints(t *testing.T) {
	onvifMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/soap+xml; charset=utf-8")
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(r.Body)
		body := buf.String()
		switch {
		case strings.Contains(body, "GetServices"):
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><tds:GetServicesResponse xmlns:tds="http://www.onvif.org/ver10/device/wsdl"/></s:Body></s:Envelope>`))
		case strings.Contains(body, "GetProfiles"):
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><trt:GetProfilesResponse xmlns:trt="http://www.onvif.org/ver10/media/wsdl"><trt:Profiles token="p1"/></trt:GetProfilesResponse></s:Body></s:Envelope>`))
		default:
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><tptz:Response xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl"/></s:Body></s:Envelope>`))
		}
	}))
	defer onvifMock.Close()

	go2rtcURL, _ := url.Parse("http://127.0.0.1:1984")
	cfg := &config.Config{
		ListenAddr:      ":8080",
		Go2RTCURL:       go2rtcURL,
		PTZDefaultSpeed: 0.5,
		PTZMaxHold:      2 * time.Second,
		APIAuth:         config.APIAuth{Username: "u", Password: "p"},
		Cameras: []config.Camera{
			{
				Name:       "sala",
				SubStream:  "sala_sub",
				PTZEnabled: true,
				ONVIF:      &config.ONVIFConfig{BaseURL: onvifMock.URL, Username: "cam", Password: "secret"},
			},
			{
				Name:       "porch",
				PTZEnabled: false,
			},
		},
	}

	mgr := onvif.NewManager(cfg.Cameras, cfg.PTZMaxHold, onvifMock.Client())
	defer mgr.Close()

	handler := newHandler(cfg, mgr)

	t.Run("GET /healthz without auth", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})

	t.Run("GET /api/cameras hides secrets", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/cameras", nil)
		req.SetBasicAuth("u", "p")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), onvifMock.URL) {
			t.Fatalf("response leaked ONVIF secret: %s", rec.Body.String())
		}
		var parsed camerasResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
			t.Fatal(err)
		}
		if len(parsed.Cameras) != 2 || parsed.DefaultSpeed != 0.5 {
			t.Fatalf("unexpected cameras response: %+v", parsed)
		}
	})

	t.Run("POST /api/ptz move and stop", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/ptz", strings.NewReader(`{"camera":"sala","action":"move","pan":0.5}`))
		req.SetBasicAuth("u", "p")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("move status = %d (%s), want 200", rec.Code, rec.Body.String())
		}

		reqStop := httptest.NewRequest(http.MethodPost, "/api/ptz", strings.NewReader(`{"camera":"sala","action":"stop"}`))
		reqStop.SetBasicAuth("u", "p")
		recStop := httptest.NewRecorder()
		handler.ServeHTTP(recStop, reqStop)
		if recStop.Code != http.StatusOK {
			t.Fatalf("stop status = %d (%s), want 200", recStop.Code, recStop.Body.String())
		}
	})

	t.Run("POST /api/ptz rejects non-PTZ camera", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/ptz", strings.NewReader(`{"camera":"porch","action":"move","pan":0.5}`))
		req.SetBasicAuth("u", "p")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})
}
