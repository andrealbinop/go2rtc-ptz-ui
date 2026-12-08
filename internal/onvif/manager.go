package onvif

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/andrealbinop/go2rtc-ptz-ui/internal/config"
)

var (
	// ErrCameraNotFound is returned when the requested camera does not exist.
	ErrCameraNotFound = errors.New("camera not found")
	// ErrPTZDisabled is returned when the camera has no ONVIF configuration.
	ErrPTZDisabled = errors.New("PTZ is not enabled for this camera")
)

type cameraRunner struct {
	client *Client
	mu     sync.Mutex
	timer  *time.Timer
}

// Manager coordinates ONVIF PTZ clients and enforces server-side auto-stop timers.
type Manager struct {
	maxHold time.Duration
	runners map[string]*cameraRunner
}

// NewManager builds a Manager for all PTZ-enabled cameras in cfg.
func NewManager(cameras []config.Camera, maxHold time.Duration, httpClient *http.Client) *Manager {
	runners := make(map[string]*cameraRunner)
	for _, cam := range cameras {
		if cam.PTZEnabled && cam.ONVIF != nil {
			runners[cam.Name] = &cameraRunner{
				client: NewClient(cam.ONVIF, httpClient),
			}
		}
	}
	return &Manager{
		maxHold: maxHold,
		runners: runners,
	}
}

// Move issues a ContinuousMove and schedules an automatic Stop after maxHold.
func (m *Manager) Move(ctx context.Context, camera string, pan, tilt, zoom float64) error {
	r, err := m.runner(camera)
	if err != nil {
		return err
	}

	pan = clampVelocity(pan)
	tilt = clampVelocity(tilt)
	zoom = clampVelocity(zoom)

	if err := r.client.ContinuousMove(ctx, pan, tilt, zoom); err != nil {
		return err
	}

	r.mu.Lock()
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(m.maxHold, func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), defaultHTTPTimeout)
		defer cancel()
		_ = r.client.Stop(stopCtx)
	})
	r.mu.Unlock()

	return nil
}

// Stop cancels any pending auto-stop timer and sends an ONVIF Stop command.
func (m *Manager) Stop(ctx context.Context, camera string) error {
	r, err := m.runner(camera)
	if err != nil {
		return err
	}

	r.mu.Lock()
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.mu.Unlock()

	return r.client.Stop(ctx)
}

// GetPresets returns the camera's ONVIF PTZ presets.
func (m *Manager) GetPresets(ctx context.Context, camera string) ([]Preset, error) {
	r, err := m.runner(camera)
	if err != nil {
		return nil, err
	}
	return r.client.GetPresets(ctx)
}

// GotoPreset cancels any pending move timer and moves to the given preset token.
func (m *Manager) GotoPreset(ctx context.Context, camera, presetToken string) error {
	r, err := m.runner(camera)
	if err != nil {
		return err
	}

	r.mu.Lock()
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.mu.Unlock()

	return r.client.GotoPreset(ctx, presetToken)
}

// Close stops all pending auto-stop timers.
func (m *Manager) Close() {
	for _, r := range m.runners {
		r.mu.Lock()
		if r.timer != nil {
			r.timer.Stop()
			r.timer = nil
		}
		r.mu.Unlock()
	}
}

func (m *Manager) runner(camera string) (*cameraRunner, error) {
	r, ok := m.runners[camera]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrPTZDisabled, camera)
	}
	return r, nil
}

func clampVelocity(v float64) float64 {
	if v < -1.0 {
		return -1.0
	}
	if v > 1.0 {
		return 1.0
	}
	return v
}
