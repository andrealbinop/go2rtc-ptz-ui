package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseGo2RTCYAML(t *testing.T) {
	yamlData := []byte(`
api:
  username: admin
  password: secret-password

streams:
  sala:
    - rtsp://cam1:pass1@192.168.1.10:554/stream1
    - onvif://cam1:p%40ss%3A1@192.168.1.10:2020
  sala_sub:
    - rtsp://cam1:pass1@192.168.1.10:554/stream2
  garagem: rtsp://192.168.1.11:554/stream1
  orphan_sub:
    - rtsp://192.168.1.12:554/stream2
`)

	auth, cams, err := ParseGo2RTCYAML(yamlData)
	if err != nil {
		t.Fatalf("ParseGo2RTCYAML() error = %v", err)
	}

	if !auth.Enabled() || auth.Username != "admin" || auth.Password != "secret-password" {
		t.Fatalf("unexpected auth: %+v", auth)
	}

	if len(cams) != 3 {
		t.Fatalf("expected 3 cameras, got %d: %+v", len(cams), cams)
	}

	// Sorted alphabetically: garagem, orphan_sub, sala
	if cams[0].Name != "garagem" || cams[0].PTZEnabled || cams[0].SubStream != "" {
		t.Errorf("unexpected garagem camera: %+v", cams[0])
	}
	if cams[1].Name != "orphan_sub" || cams[1].PTZEnabled {
		t.Errorf("unexpected orphan_sub camera: %+v", cams[1])
	}

	sala := cams[2]
	if sala.Name != "sala" || !sala.PTZEnabled || sala.SubStream != "sala_sub" {
		t.Errorf("unexpected sala camera: %+v", sala)
	}
	if sala.ONVIF == nil || sala.ONVIF.BaseURL != "http://192.168.1.10:2020" {
		t.Fatalf("unexpected ONVIF BaseURL: %+v", sala.ONVIF)
	}
	if sala.ONVIF.Username != "cam1" || sala.ONVIF.Password != "p@ss:1" {
		t.Errorf("expected URL-decoded ONVIF creds, got user=%q pass=%q", sala.ONVIF.Username, sala.ONVIF.Password)
	}

	// Verify JSON serialization never leaks ONVIF credentials.
	encoded, err := json.Marshal(cams)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), "p@ss:1") || strings.Contains(string(encoded), "192.168.1.10") {
		t.Fatalf("JSON output leaked sensitive ONVIF data: %s", encoded)
	}
}

func TestParseGo2RTCYAMLErrors(t *testing.T) {
	tests := []struct {
		name string
		yaml string
	}{
		{
			name: "empty streams",
			yaml: "streams: {}",
		},
		{
			name: "partial api auth",
			yaml: "api:\n  username: admin\nstreams:\n  cam: rtsp://1.2.3.4/1\n",
		},
		{
			name: "invalid yaml",
			yaml: "streams: [",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := ParseGo2RTCYAML([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestLoadFromEnv(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "go2rtc.yaml")
	if err := os.WriteFile(cfgPath, []byte("streams:\n  front: rtsp://10.0.0.2/live\n"), 0600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GO2RTC_CONFIG_PATH", cfgPath)
	t.Setenv("GO2RTC_URL", "http://127.0.0.1:1984")
	t.Setenv("LISTEN_ADDR", ":9090")
	t.Setenv("PTZ_DEFAULT_SPEED", "0.8")
	t.Setenv("PTZ_MAX_HOLD_MS", "2500")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ListenAddr != ":9090" {
		t.Errorf("ListenAddr = %q, want :9090", cfg.ListenAddr)
	}
	if cfg.PTZDefaultSpeed != 0.8 {
		t.Errorf("PTZDefaultSpeed = %v, want 0.8", cfg.PTZDefaultSpeed)
	}
	if cfg.PTZMaxHold != 2500*time.Millisecond {
		t.Errorf("PTZMaxHold = %v, want 2500ms", cfg.PTZMaxHold)
	}
	if cfg.APIAuth.Enabled() {
		t.Errorf("expected APIAuth.Enabled() == false")
	}
}

func TestLoadValidationErrors(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "go2rtc.yaml")
	if err := os.WriteFile(cfgPath, []byte("streams:\n  front: rtsp://10.0.0.2/live\n"), 0600); err != nil {
		t.Fatal(err)
	}

	t.Run("invalid go2rtc url", func(t *testing.T) {
		t.Setenv("GO2RTC_CONFIG_PATH", cfgPath)
		t.Setenv("GO2RTC_URL", "ftp://bad-scheme")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for invalid GO2RTC_URL")
		}
	})

	t.Run("invalid speed", func(t *testing.T) {
		t.Setenv("GO2RTC_CONFIG_PATH", cfgPath)
		t.Setenv("GO2RTC_URL", "http://go2rtc:1984")
		t.Setenv("PTZ_DEFAULT_SPEED", "1.5")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for out-of-range PTZ_DEFAULT_SPEED")
		}
	})

	t.Run("missing config file", func(t *testing.T) {
		t.Setenv("GO2RTC_CONFIG_PATH", filepath.Join(dir, "missing.yaml"))
		if _, err := Load(); err == nil {
			t.Fatal("expected error for missing config file")
		}
	})
}
