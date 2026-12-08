package onvif

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrealbinop/go2rtc-ptz-ui/internal/config"
)

type mockONVIFServer struct {
	mu      sync.Mutex
	actions []string
	lastReq string
	srv     *httptest.Server
}

func newMockONVIFServer(t *testing.T) *mockONVIFServer {
	t.Helper()
	m := &mockONVIFServer{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		text := string(body)

		m.mu.Lock()
		m.lastReq = text
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/soap+xml; charset=utf-8")

		switch {
		case strings.Contains(text, "GetServices"):
			m.record("GetServices")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl">
  <s:Body>
    <tds:GetServicesResponse>
      <tds:Service>
        <tds:Namespace>http://www.onvif.org/ver10/media/wsdl</tds:Namespace>
        <tds:XAddr>` + m.srv.URL + `/onvif/service</tds:XAddr>
      </tds:Service>
      <tds:Service>
        <tds:Namespace>http://www.onvif.org/ver20/ptz/wsdl</tds:Namespace>
        <tds:XAddr>` + m.srv.URL + `/onvif/service</tds:XAddr>
      </tds:Service>
    </tds:GetServicesResponse>
  </s:Body>
</s:Envelope>`))
		case strings.Contains(text, "GetProfiles"):
			m.record("GetProfiles")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:trt="http://www.onvif.org/ver10/media/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema">
  <s:Body>
    <trt:GetProfilesResponse>
      <trt:Profiles token="profile_1">
        <tt:PTZConfiguration token="ptz_1"/>
      </trt:Profiles>
    </trt:GetProfilesResponse>
  </s:Body>
</s:Envelope>`))
		case strings.Contains(text, "ContinuousMove"):
			m.record("ContinuousMove")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl">
  <s:Body><tptz:ContinuousMoveResponse/></s:Body>
</s:Envelope>`))
		case strings.Contains(text, "Stop"):
			m.record("Stop")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl">
  <s:Body><tptz:StopResponse/></s:Body>
</s:Envelope>`))
		case strings.Contains(text, "GetPresets"):
			m.record("GetPresets")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema">
  <s:Body>
    <tptz:GetPresetsResponse>
      <tptz:Preset token="1"><tt:Name>Door</tt:Name></tptz:Preset>
      <tptz:Preset token="2"><tt:Name>Window</tt:Name></tptz:Preset>
    </tptz:GetPresetsResponse>
  </s:Body>
</s:Envelope>`))
		case strings.Contains(text, "GotoPreset"):
			m.record("GotoPreset")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tptz="http://www.onvif.org/ver20/ptz/wsdl">
  <s:Body><tptz:GotoPresetResponse/></s:Body>
</s:Envelope>`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockONVIFServer) record(action string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, action)
}

func (m *mockONVIFServer) Actions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.actions))
	copy(out, m.actions)
	return out
}

func TestWSSecurityDigest(t *testing.T) {
	ts := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	hdr, err := buildWSSecurityHeader("camuser", "campass", ts)
	if err != nil {
		t.Fatal(err)
	}

	type secXML struct {
		UsernameToken struct {
			Username string `xml:"Username"`
			Password string `xml:"Password"`
			Nonce    string `xml:"Nonce"`
			Created  string `xml:"Created"`
		} `xml:"UsernameToken"`
	}
	var parsed secXML
	if err := xml.Unmarshal([]byte(hdr), &parsed); err != nil {
		t.Fatalf("unmarshal WS-Security header: %v", err)
	}
	if parsed.UsernameToken.Username != "camuser" {
		t.Errorf("Username = %q, want camuser", parsed.UsernameToken.Username)
	}

	nonceBytes, err := base64.StdEncoding.DecodeString(parsed.UsernameToken.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	h := sha1.New()
	h.Write(nonceBytes)
	h.Write([]byte(parsed.UsernameToken.Created))
	h.Write([]byte("campass"))
	wantDigest := base64.StdEncoding.EncodeToString(h.Sum(nil))
	if parsed.UsernameToken.Password != wantDigest {
		t.Errorf("PasswordDigest = %q, want %q", parsed.UsernameToken.Password, wantDigest)
	}
}

func TestManagerMoveAutoStopAndPresets(t *testing.T) {
	mock := newMockONVIFServer(t)
	cams := []config.Camera{
		{
			Name:       "sala",
			PTZEnabled: true,
			ONVIF: &config.ONVIFConfig{
				BaseURL:  mock.srv.URL,
				Username: "camuser",
				Password: "campass",
			},
		},
	}

	mgr := NewManager(cams, 60*time.Millisecond, mock.srv.Client())
	defer mgr.Close()

	ctx := context.Background()
	if err := mgr.Move(ctx, "sala", 0.5, 0, 0); err != nil {
		t.Fatalf("Move() error = %v", err)
	}

	// Wait for auto-stop timer to fire.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		actions := mock.Actions()
		if len(actions) >= 4 && actions[len(actions)-1] == "Stop" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	actions := mock.Actions()
	want := []string{"GetServices", "GetProfiles", "ContinuousMove", "Stop"}
	if len(actions) != len(want) {
		t.Fatalf("actions = %v, want %v", actions, want)
	}
	for i := range want {
		if actions[i] != want[i] {
			t.Fatalf("actions[%d] = %q, want %q (all: %v)", i, actions[i], want[i], actions)
		}
	}

	presets, err := mgr.GetPresets(ctx, "sala")
	if err != nil {
		t.Fatalf("GetPresets() error = %v", err)
	}
	if len(presets) != 2 || presets[0].Token != "1" || presets[0].Name != "Door" {
		t.Fatalf("unexpected presets: %+v", presets)
	}

	if err := mgr.GotoPreset(ctx, "sala", "2"); err != nil {
		t.Fatalf("GotoPreset() error = %v", err)
	}
}
