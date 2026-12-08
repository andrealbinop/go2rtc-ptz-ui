package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/andrealbinop/go2rtc-ptz-ui/internal/config"
	"github.com/andrealbinop/go2rtc-ptz-ui/internal/onvif"
	"github.com/andrealbinop/go2rtc-ptz-ui/internal/proxy"
	"github.com/andrealbinop/go2rtc-ptz-ui/web"
)

type camerasResponse struct {
	DefaultSpeed float64         `json:"default_speed"`
	Cameras      []config.Camera `json:"cameras"`
}

type ptzRequest struct {
	Camera string  `json:"camera"`
	Action string  `json:"action"`
	Pan    float64 `json:"pan"`
	Tilt   float64 `json:"tilt"`
	Zoom   float64 `json:"zoom"`
	Preset string  `json:"preset"`
}

func newHandler(cfg *config.Config, ptzMgr *onvif.Manager) http.Handler {
	mux := http.NewServeMux()

	camByName := make(map[string]config.Camera, len(cfg.Cameras))
	for _, cam := range cfg.Cameras {
		camByName[cam.Name] = cam
	}

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("GET /api/cameras", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, camerasResponse{
			DefaultSpeed: cfg.PTZDefaultSpeed,
			Cameras:      cfg.Cameras,
		})
	})

	mux.HandleFunc("GET /api/ptz/presets", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("camera")
		cam, ok := camByName[name]
		if !ok {
			writeJSONError(w, http.StatusNotFound, "camera not found")
			return
		}
		if !cam.PTZEnabled {
			writeJSONError(w, http.StatusBadRequest, "PTZ is not enabled for this camera")
			return
		}

		presets, err := ptzMgr.GetPresets(r.Context(), name)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"presets": presets})
	})

	mux.HandleFunc("POST /api/ptz", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var req ptzRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}

		cam, ok := camByName[req.Camera]
		if !ok {
			writeJSONError(w, http.StatusNotFound, "camera not found")
			return
		}
		if !cam.PTZEnabled {
			writeJSONError(w, http.StatusBadRequest, "PTZ is not enabled for this camera")
			return
		}

		var err error
		switch req.Action {
		case "move":
			err = ptzMgr.Move(r.Context(), req.Camera, req.Pan, req.Tilt, req.Zoom)
		case "stop":
			err = ptzMgr.Stop(r.Context(), req.Camera)
		case "preset":
			if req.Preset == "" {
				writeJSONError(w, http.StatusBadRequest, "preset token is required")
				return
			}
			err = ptzMgr.GotoPreset(r.Context(), req.Camera, req.Preset)
		default:
			writeJSONError(w, http.StatusBadRequest, "unsupported action")
			return
		}

		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, onvif.ErrPTZDisabled) {
				status = http.StatusBadRequest
			}
			writeJSONError(w, status, err.Error())
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Explicit 404 for any unmapped /api/* routes (keeps go2rtc admin routes unexposed).
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSONError(w, http.StatusNotFound, "not found")
	})

	go2rtcProxy := proxy.NewGo2RTCProxy(cfg.Go2RTCURL, cfg.APIAuth)
	proxy.RegisterGo2RTCPaths(mux, go2rtcProxy)

	mux.Handle("/", http.FileServer(http.FS(web.Assets)))

	return proxy.BasicAuthMiddleware(cfg.APIAuth, mux)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
