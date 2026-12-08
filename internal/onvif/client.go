package onvif

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/andrealbinop/go2rtc-ptz-ui/internal/config"
)

const (
	nsSOAP12    = "http://www.w3.org/2003/05/soap-envelope"
	nsDevice    = "http://www.onvif.org/ver10/device/wsdl"
	nsMedia     = "http://www.onvif.org/ver10/media/wsdl"
	nsPTZ       = "http://www.onvif.org/ver20/ptz/wsdl"
	nsSchema    = "http://www.onvif.org/ver10/schema"
	defaultHTTPTimeout = 5 * time.Second
)

// Preset represents a camera PTZ preset.
type Preset struct {
	Token string `json:"token"`
	Name  string `json:"name"`
}

// Client is a lightweight raw ONVIF SOAP 1.2 + WS-Security PTZ client.
type Client struct {
	baseURL    string
	username   string
	password   string
	httpClient *http.Client

	mu           sync.Mutex
	initialized  bool
	mediaURL     string
	ptzURL       string
	profileToken string
}

// NewClient constructs an ONVIF client for a camera's ONVIFConfig.
func NewClient(cfg *config.ONVIFConfig, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return &Client{
		baseURL:    strings.TrimRight(cfg.BaseURL, "/"),
		username:   cfg.Username,
		password:   cfg.Password,
		httpClient: httpClient,
	}
}

// ContinuousMove starts panning, tilting, and/or zooming at the given velocities [-1.0, 1.0].
func (c *Client) ContinuousMove(ctx context.Context, pan, tilt, zoom float64) error {
	ptzURL, profileToken, err := c.ensureInitialized(ctx)
	if err != nil {
		return err
	}

	body := fmt.Sprintf(
		`<tptz:ContinuousMove xmlns:tptz="%s" xmlns:tt="%s">`+
			`<tptz:ProfileToken>%s</tptz:ProfileToken>`+
			`<tptz:Velocity>`+
			`<tt:PanTilt x="%.3f" y="%.3f"/>`+
			`<tt:Zoom x="%.3f"/>`+
			`</tptz:Velocity>`+
			`</tptz:ContinuousMove>`,
		nsPTZ, nsSchema, escapeXML(profileToken), pan, tilt, zoom,
	)

	_, err = c.doSOAP(ctx, ptzURL, body)
	return err
}

// Stop halts any active pan, tilt, and zoom movement.
func (c *Client) Stop(ctx context.Context) error {
	ptzURL, profileToken, err := c.ensureInitialized(ctx)
	if err != nil {
		return err
	}

	body := fmt.Sprintf(
		`<tptz:Stop xmlns:tptz="%s">`+
			`<tptz:ProfileToken>%s</tptz:ProfileToken>`+
			`<tptz:PanTilt>true</tptz:PanTilt>`+
			`<tptz:Zoom>true</tptz:Zoom>`+
			`</tptz:Stop>`,
		nsPTZ, escapeXML(profileToken),
	)

	_, err = c.doSOAP(ctx, ptzURL, body)
	return err
}

// GetPresets fetches the configured PTZ presets for the camera's active profile.
func (c *Client) GetPresets(ctx context.Context) ([]Preset, error) {
	ptzURL, profileToken, err := c.ensureInitialized(ctx)
	if err != nil {
		return nil, err
	}

	body := fmt.Sprintf(
		`<tptz:GetPresets xmlns:tptz="%s">`+
			`<tptz:ProfileToken>%s</tptz:ProfileToken>`+
			`</tptz:GetPresets>`,
		nsPTZ, escapeXML(profileToken),
	)

	respBytes, err := c.doSOAP(ctx, ptzURL, body)
	if err != nil {
		return nil, err
	}

	return parsePresetsResponse(respBytes)
}

// GotoPreset moves the camera to the specified preset token.
func (c *Client) GotoPreset(ctx context.Context, presetToken string) error {
	if presetToken == "" {
		return errors.New("preset token is required")
	}
	ptzURL, profileToken, err := c.ensureInitialized(ctx)
	if err != nil {
		return err
	}

	body := fmt.Sprintf(
		`<tptz:GotoPreset xmlns:tptz="%s">`+
			`<tptz:ProfileToken>%s</tptz:ProfileToken>`+
			`<tptz:PresetToken>%s</tptz:PresetToken>`+
			`</tptz:GotoPreset>`,
		nsPTZ, escapeXML(profileToken), escapeXML(presetToken),
	)

	_, err = c.doSOAP(ctx, ptzURL, body)
	return err
}

func (c *Client) ensureInitialized(ctx context.Context) (ptzURL, profileToken string, err error) {
	c.mu.Lock()
	if c.initialized {
		ptzURL, profileToken = c.ptzURL, c.profileToken
		c.mu.Unlock()
		return ptzURL, profileToken, nil
	}
	c.mu.Unlock()

	mediaURL := c.baseURL + "/onvif/media_service"
	ptzURL = c.baseURL + "/onvif/ptz_service"

	if discoveredMedia, discoveredPTZ, svcErr := c.discoverServices(ctx); svcErr == nil {
		if discoveredMedia != "" {
			mediaURL = discoveredMedia
		}
		if discoveredPTZ != "" {
			ptzURL = discoveredPTZ
		}
	}

	profileToken, err = c.fetchProfileToken(ctx, mediaURL)
	if err != nil {
		return "", "", err
	}

	c.mu.Lock()
	c.mediaURL = mediaURL
	c.ptzURL = ptzURL
	c.profileToken = profileToken
	c.initialized = true
	c.mu.Unlock()

	return ptzURL, profileToken, nil
}

func (c *Client) discoverServices(ctx context.Context) (mediaURL, ptzURL string, err error) {
	body := fmt.Sprintf(
		`<tds:GetServices xmlns:tds="%s"><tds:IncludeCapability>false</tds:IncludeCapability></tds:GetServices>`,
		nsDevice,
	)
	respBytes, err := c.doSOAP(ctx, c.baseURL+"/onvif/device_service", body)
	if err != nil {
		return "", "", err
	}

	type serviceEntry struct {
		Namespace string `xml:"Namespace"`
		XAddr     string `xml:"XAddr"`
	}
	type envelope struct {
		Body struct {
			GetServicesResponse struct {
				Services []serviceEntry `xml:"Service"`
			} `xml:"GetServicesResponse"`
		} `xml:"Body"`
	}

	var env envelope
	if err := xml.Unmarshal(respBytes, &env); err != nil {
		return "", "", err
	}

	for _, svc := range env.Body.GetServicesResponse.Services {
		switch svc.Namespace {
		case nsMedia:
			mediaURL = svc.XAddr
		case nsPTZ:
			ptzURL = svc.XAddr
		}
	}
	return mediaURL, ptzURL, nil
}

func (c *Client) fetchProfileToken(ctx context.Context, mediaURL string) (string, error) {
	body := fmt.Sprintf(`<trt:GetProfiles xmlns:trt="%s"/>`, nsMedia)
	respBytes, err := c.doSOAP(ctx, mediaURL, body)
	if err != nil {
		return "", fmt.Errorf("onvif GetProfiles: %w", err)
	}

	type profile struct {
		Token            string    `xml:"token,attr"`
		PTZConfiguration *struct{} `xml:"PTZConfiguration"`
	}
	type envelope struct {
		Body struct {
			GetProfilesResponse struct {
				Profiles []profile `xml:"Profiles"`
			} `xml:"GetProfilesResponse"`
		} `xml:"Body"`
	}

	var env envelope
	if err := xml.Unmarshal(respBytes, &env); err != nil {
		return "", fmt.Errorf("parse GetProfiles response: %w", err)
	}

	profiles := env.Body.GetProfilesResponse.Profiles
	if len(profiles) == 0 {
		return "", errors.New("onvif GetProfiles returned no media profiles")
	}

	for _, p := range profiles {
		if p.PTZConfiguration != nil && p.Token != "" {
			return p.Token, nil
		}
	}
	if profiles[0].Token == "" {
		return "", errors.New("onvif GetProfiles returned profile with empty token")
	}
	return profiles[0].Token, nil
}

func parsePresetsResponse(respBytes []byte) ([]Preset, error) {
	type presetXML struct {
		Token string `xml:"token,attr"`
		Name  string `xml:"Name"`
	}
	type envelope struct {
		Body struct {
			GetPresetsResponse struct {
				Presets []presetXML `xml:"Preset"`
			} `xml:"GetPresetsResponse"`
		} `xml:"Body"`
	}

	var env envelope
	if err := xml.Unmarshal(respBytes, &env); err != nil {
		return nil, fmt.Errorf("parse GetPresets response: %w", err)
	}

	presets := make([]Preset, 0, len(env.Body.GetPresetsResponse.Presets))
	for _, p := range env.Body.GetPresetsResponse.Presets {
		if p.Token == "" {
			continue
		}
		name := p.Name
		if name == "" {
			name = p.Token
		}
		presets = append(presets, Preset{Token: p.Token, Name: name})
	}
	return presets, nil
}

func (c *Client) doSOAP(ctx context.Context, endpoint, bodyXML string) ([]byte, error) {
	envelope, err := c.buildEnvelope(bodyXML)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(envelope))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/soap+xml; charset=utf-8")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}

	if fault := extractSOAPFault(respBytes); fault != "" {
		return nil, fmt.Errorf("onvif SOAP fault (HTTP %d): %s", resp.StatusCode, fault)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("onvif HTTP %d", resp.StatusCode)
	}
	return respBytes, nil
}

func (c *Client) buildEnvelope(bodyXML string) ([]byte, error) {
	var header string
	if c.username != "" || c.password != "" {
		secHeader, err := buildWSSecurityHeader(c.username, c.password, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		header = "<s:Header>" + secHeader + "</s:Header>"
	}

	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	buf.WriteString(`<s:Envelope xmlns:s="` + nsSOAP12 + `">`)
	buf.WriteString(header)
	buf.WriteString(`<s:Body>`)
	buf.WriteString(bodyXML)
	buf.WriteString(`</s:Body></s:Envelope>`)
	return buf.Bytes(), nil
}

func buildWSSecurityHeader(username, password string, now time.Time) (string, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate WS-Security nonce: %w", err)
	}
	created := now.UTC().Format("2006-01-02T15:04:05.000Z")

	h := sha1.New()
	h.Write(nonce)
	h.Write([]byte(created))
	h.Write([]byte(password))
	digest := base64.StdEncoding.EncodeToString(h.Sum(nil))
	nonceB64 := base64.StdEncoding.EncodeToString(nonce)

	return fmt.Sprintf(
		`<wsse:Security s:mustUnderstand="true" xmlns:wsse="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd" xmlns:wsu="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd">`+
			`<wsse:UsernameToken>`+
			`<wsse:Username>%s</wsse:Username>`+
			`<wsse:Password Type="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-username-token-profile-1.0#PasswordDigest">%s</wsse:Password>`+
			`<wsse:Nonce EncodingType="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-soap-message-security-1.0#Base64Binary">%s</wsse:Nonce>`+
			`<wsu:Created>%s</wsu:Created>`+
			`</wsse:UsernameToken>`+
			`</wsse:Security>`,
		escapeXML(username), digest, nonceB64, created,
	), nil
}

func extractSOAPFault(respBytes []byte) string {
	type soapFault struct {
		Body struct {
			Fault *struct {
				Reason struct {
					Text string `xml:"Text"`
				} `xml:"Reason"`
				FaultString string `xml:"faultstring"`
			} `xml:"Fault"`
		} `xml:"Body"`
	}

	var f soapFault
	if err := xml.Unmarshal(respBytes, &f); err != nil || f.Body.Fault == nil {
		return ""
	}
	if f.Body.Fault.Reason.Text != "" {
		return strings.TrimSpace(f.Body.Fault.Reason.Text)
	}
	if f.Body.Fault.FaultString != "" {
		return strings.TrimSpace(f.Body.Fault.FaultString)
	}
	return "unknown SOAP fault"
}

func escapeXML(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}
