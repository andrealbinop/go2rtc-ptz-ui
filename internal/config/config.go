package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"gopkg.in/yaml.v3"
)

const (
	defaultListenAddr     = ":8080"
	defaultGo2RTCURL      = "http://go2rtc:1984"
	defaultConfigPath     = "/config/go2rtc.yaml"
	defaultPTZSpeed       = 0.5
	defaultPTZMaxHoldMS   = 3000
)

// ONVIFConfig holds internal ONVIF connection details for a camera.
// It is never serialized to JSON responses.
type ONVIFConfig struct {
	BaseURL  string `json:"-"`
	Username string `json:"-"`
	Password string `json:"-"`
}

// Camera represents a discovered camera stream and its optional PTZ configuration.
type Camera struct {
	Name       string       `json:"name"`
	SubStream  string       `json:"sub_stream,omitempty"`
	PTZEnabled bool         `json:"ptz_enabled"`
	ONVIF      *ONVIFConfig `json:"-"`
}

// APIAuth holds optional HTTP Basic Auth credentials mirrored from go2rtc.yaml.
type APIAuth struct {
	Username string `json:"-"`
	Password string `json:"-"`
}

// Enabled reports whether HTTP Basic Auth is configured.
func (a APIAuth) Enabled() bool {
	return a.Username != "" && a.Password != ""
}

// Config holds the validated runtime configuration for go2rtc-ptz-ui.
type Config struct {
	ListenAddr      string
	Go2RTCURL       *url.URL
	ConfigPath      string
	PTZDefaultSpeed float64
	PTZMaxHold      time.Duration
	APIAuth         APIAuth
	Cameras         []Camera
}

type rawGo2RTCConfig struct {
	API struct {
		Username string `yaml:"username"`
		Password string `yaml:"password"`
	} `yaml:"api"`
	Streams map[string]any `yaml:"streams"`
}

// Load reads environment variables and parses go2rtc.yaml, failing closed on any error.
func Load() (*Config, error) {
	listenAddr := envOrDefault("LISTEN_ADDR", defaultListenAddr)
	go2rtcRaw := envOrDefault("GO2RTC_URL", defaultGo2RTCURL)
	configPath := envOrDefault("GO2RTC_CONFIG_PATH", defaultConfigPath)

	go2rtcURL, err := url.Parse(go2rtcRaw)
	if err != nil || (go2rtcURL.Scheme != "http" && go2rtcURL.Scheme != "https") || go2rtcURL.Host == "" {
		return nil, fmt.Errorf("invalid GO2RTC_URL %q: must be an http/https URL with host", go2rtcRaw)
	}

	speed := defaultPTZSpeed
	if rawSpeed := strings.TrimSpace(os.Getenv("PTZ_DEFAULT_SPEED")); rawSpeed != "" {
		parsed, err := strconv.ParseFloat(rawSpeed, 64)
		if err != nil || parsed < 0.1 || parsed > 1.0 {
			return nil, fmt.Errorf("invalid PTZ_DEFAULT_SPEED %q: must be between 0.1 and 1.0", rawSpeed)
		}
		speed = parsed
	}

	maxHoldMS := defaultPTZMaxHoldMS
	if rawHold := strings.TrimSpace(os.Getenv("PTZ_MAX_HOLD_MS")); rawHold != "" {
		parsed, err := strconv.Atoi(rawHold)
		if err != nil || parsed <= 0 {
			return nil, fmt.Errorf("invalid PTZ_MAX_HOLD_MS %q: must be a positive integer", rawHold)
		}
		maxHoldMS = parsed
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("read GO2RTC_CONFIG_PATH %q: %w", configPath, err)
	}

	auth, cameras, err := ParseGo2RTCYAML(data)
	if err != nil {
		return nil, err
	}

	return &Config{
		ListenAddr:      listenAddr,
		Go2RTCURL:       go2rtcURL,
		ConfigPath:      configPath,
		PTZDefaultSpeed: speed,
		PTZMaxHold:      time.Duration(maxHoldMS) * time.Millisecond,
		APIAuth:         auth,
		Cameras:         cameras,
	}, nil
}

// ParseGo2RTCYAML parses go2rtc.yaml bytes into APIAuth and discovered Cameras.
func ParseGo2RTCYAML(data []byte) (APIAuth, []Camera, error) {
	var raw rawGo2RTCConfig
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return APIAuth{}, nil, fmt.Errorf("parse go2rtc.yaml: %w", err)
	}

	if (raw.API.Username != "") != (raw.API.Password != "") {
		return APIAuth{}, nil, errors.New("api.username and api.password must both be set when configuring Basic Auth")
	}
	auth := APIAuth{
		Username: raw.API.Username,
		Password: raw.API.Password,
	}

	if len(raw.Streams) == 0 {
		return APIAuth{}, nil, errors.New("go2rtc.yaml contains no streams")
	}

	names := make([]string, 0, len(raw.Streams))
	for name := range raw.Streams {
		names = append(names, name)
	}
	sort.Strings(names)

	cameras := make([]Camera, 0, len(names))
	for _, name := range names {
		if strings.HasSuffix(name, "_sub") {
			base := strings.TrimSuffix(name, "_sub")
			if _, ok := raw.Streams[base]; ok {
				continue
			}
		}

		cam := Camera{
			Name: name,
		}
		if _, hasSub := raw.Streams[name+"_sub"]; hasSub {
			cam.SubStream = name + "_sub"
		}

		sources := extractSources(raw.Streams[name])
		if onvifCfg := findONVIFConfig(sources); onvifCfg != nil {
			cam.PTZEnabled = true
			cam.ONVIF = onvifCfg
		}

		cameras = append(cameras, cam)
	}

	if len(cameras) == 0 {
		return APIAuth{}, nil, errors.New("go2rtc.yaml yielded no cameras")
	}

	return auth, cameras, nil
}

func extractSources(val any) []string {
	switch v := val.(type) {
	case string:
		return []string{v}
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func findONVIFConfig(sources []string) *ONVIFConfig {
	for _, src := range sources {
		if !strings.HasPrefix(src, "onvif://") {
			continue
		}
		u, err := url.Parse(src)
		if err != nil || u.Host == "" {
			continue
		}
		var username, password string
		if u.User != nil {
			username = u.User.Username()
			password, _ = u.User.Password()
		}
		return &ONVIFConfig{
			BaseURL:  "http://" + u.Host,
			Username: username,
			Password: password,
		}
	}
	return nil
}

func envOrDefault(key, fallback string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	return fallback
}
