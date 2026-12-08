# `go2rtc-ptz-ui` — Architecture & Implementation Plan

A lightweight, self-contained web UI and ONVIF PTZ sidecar designed to pair with [`go2rtc`](https://github.com/AlexxIT/go2rtc), published as a multi-arch public Docker image (`ghcr.io/<owner>/go2rtc-ptz-ui`).

---

## 1. Goals & Non-Goals

### Goals
- **Unified stream + PTZ UI:** Serve a responsive web page that renders `go2rtc` live streams alongside Pan/Tilt/Zoom controls in any desktop, tablet, or mobile browser.
- **Hide `go2rtc` admin surface:** Proxy only the streaming/signaling endpoints needed by the browser (`/video-stream.js`, `/video-rtc.js`, `/api/ws`, `/api/webrtc`) so `go2rtc`'s config/admin UI does not need to be exposed.
- **Consistent `go2rtc` auth model:** Mirrors `go2rtc.yaml`'s `api.username` / `api.password` HTTP Basic Auth when configured (and passes it upstream to `go2rtc`), or leaves auth open for reverse-proxy/LAN gating when unset.
- **Zero-duplication configuration:** Reads camera streams, ONVIF credentials, and optional API Basic Auth directly from the mounted `go2rtc.yaml` (`GO2RTC_CONFIG_PATH`), with minimal runtime env vars (`LISTEN_ADDR`, `GO2RTC_URL`, `GO2RTC_CONFIG_PATH`, `PTZ_*`).
- **Edge-friendly footprint:** Target `linux/arm64` (Raspberry Pi 4) and `linux/amd64` with minimal RAM/CPU overhead (~10–20 MiB RAM, ~0% CPU when idle).
- **Zero-build, zero-CDN frontend:** Work reliably on isolated LANs without external internet/CDN access.

### Non-Goals
- Video recording, NVR timelines, or motion detection (handled elsewhere or on camera microSD).
- Video/audio transcoding (delegated to `go2rtc`).
- Built-in OIDC / user management / RBAC (delegated to the reverse proxy or network layer, e.g., Caddy `@lan_clients` or Tailnet, while `api.username` / `api.password` in `go2rtc.yaml` provides Basic Auth matching `go2rtc`).

---

## 2. System Architecture & `go2rtc` Wire-Up

```
Browser (Desktop / Mobile)
   │  HTTPS / WSS (:443)
   ▼
Reverse Proxy (e.g. Caddy / Nginx)
   │  single reverse_proxy -> go2rtc-ptz-ui:8080
   ▼
go2rtc-ptz-ui (:8080)
   ├── [Optional Basic Auth Middleware] (enforced if api.username/password set in go2rtc.yaml)
   ├── GET  /                     ──► Responsive HTML/CSS/JS UI
   ├── GET  /api/cameras          ──► Sanitized camera list (no passwords)
   ├── POST /api/ptz              ──► ONVIF SOAP (WS-Security) ──► Camera :2020
   ├── GET  /healthz              ──► Readiness / liveness probe (bypasses auth)
   └── Proxy /video-stream.js, /video-rtc.js, /api/ws, /api/webrtc
          │  (forwards Basic Auth header if api.username/password set)
          ▼
       go2rtc (:1984) ──► RTSP/WebRTC (:8555)
```

### Why the Sidecar Proxies `go2rtc` Streaming Paths
- **Single-upstream simplicity:** Downstream reverse proxies (Caddy, Nginx, Traefik) only need one `reverse_proxy go2rtc-ptz-ui:8080` directive—no per-path routing rules or CORS configuration.
- **Reduced attack surface:** `go2rtc`'s `/`, `/config.html`, `/api/config`, and `/log` are never exposed through the proxy.
- **WebRTC media path unchanged:** WebRTC media still flows directly between the browser and `go2rtc` on `:8555` TCP/UDP (as configured in `go2rtc.yaml`).

---

## 3. Technology Stack

### Backend: Go (Single Static Binary)
- **Why Go:** Compiles to a small static binary (`CGO_ENABLED=0`) in a `distroless` / `scratch` image (~10–15 MB), uses ~5–15 MiB RAM at runtime, handles HTTP + WebSocket reverse proxying cleanly, and cross-compiles trivially for `linux/amd64` and `linux/arm64`.
- **ONVIF PTZ:** Lightweight raw ONVIF SOAP 1.2 client over `net/http` with WS-Security `UsernameToken` (SHA-1 `PasswordDigest` + `Nonce` + `Created`), avoiding heavy WSDL/code-gen dependencies:
  - Discovery/init: `tds:GetServices` / `trt:GetProfiles` (cached per camera, or overridable via `profile_token` in config) to resolve the PTZ `MediaProfile` token and PTZ service URL.
  - Control: `tptz:ContinuousMove` (pan/tilt/zoom velocity vector), `tptz:Stop` (`PanTilt: true, Zoom: true`), and optional `tptz:GetPresets` / `tptz:GotoPreset`.
  - Safety: Auto-stop timer on the server (e.g., if a client disconnects mid-hold or `Stop` is missed, issue `Stop` after a configurable max hold duration such as `3s`).

### Frontend: Responsive Web UI Using Existing `go2rtc` Components
- **Existing streaming component:** Reuse `go2rtc`'s official `<video-stream>` custom element (`/video-stream.js` + `/video-rtc.js`, proxied directly from `go2rtc`):
  - Automatically negotiates the best transport per browser (`WebRTC` → `MSE` → `HLS` → `MJPEG`).
  - Built-in visibility management pauses streams when tabs are backgrounded or scrolled out of view.
  - Standard HTML element that scales natively inside CSS Grid/Flexbox (`width: 100%; height: auto;`).
- **Responsive layout (no heavy JS framework or external CDN):**
  - `<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">`
  - **Tabbed single-camera view:** Selecting a camera from a horizontally scrollable tab list starts its stream and stops the previous one, ensuring only one camera streams at a time. The PTZ D-pad is always rendered and disabled when unavailable; an SD/HD toggle appears beside zoom when a sub-stream exists.
  - **Stream quality toggle:** Switch seamlessly between main stream (`<stream>`) and sub-stream (`<sub_stream>`, e.g., `sala_sub`) for low-bandwidth mobile viewing.
  - **Cross-device PTZ controls:**
    - Use unified `PointerEvent`s so the same D-pad works with mouse, touchscreens, and styluses; each press sends `ContinuousMove` followed by an automatic short-pulse `Stop`.
    - Set `touch-action: none` and `user-select: none` on the D-pad so mobile browsers do not scroll or select text while holding a direction.
    - Make short nudge pulses followed by `Stop` the default for directional and keyboard inputs (`Arrow` keys / `WASD`).
  - **Mobile Safari / Chrome considerations:**
    - Start `<video-stream>` muted for iOS Safari autoplay; use the component's built-in audio and fullscreen controls.

---

## 4. Configuration Approach (`go2rtc.yaml` + Minimal Env Vars)

Camera topology, ONVIF credentials, and optional HTTP Basic Auth are **not duplicated**—`go2rtc-ptz-ui` reads the same `go2rtc.yaml` used by `go2rtc` (via `GO2RTC_CONFIG_PATH`), while container runtime settings come from a small set of environment variables.

### Camera & Auth Discovery from `go2rtc.yaml`
On startup, `go2rtc-ptz-ui` parses `go2rtc.yaml` from `GO2RTC_CONFIG_PATH` (default `/config/go2rtc.yaml`):
- **Streams & PTZ (`streams:`):**
  - Any stream containing an `onvif://user:pass@ip:port` source is exposed with **PTZ enabled**, using that stream's own ONVIF host, port, and URL-decoded credentials (supporting distinct credentials per camera).
  - Any `<name>_sub` stream is automatically paired as the **sub-stream toggle** for `<name>`.
  - Streams without `onvif://` (and not a `_sub` of another stream) still appear in the live viewer without PTZ controls.
- **HTTP Basic Auth (`api.username` / `api.password`):**
  - If `api.username` and `api.password` are set in `go2rtc.yaml`, `go2rtc-ptz-ui` enforces HTTP Basic Auth (constant-time credential check) on all routes except `/healthz`, matching `go2rtc`'s own UI behavior, and forwards `Authorization: Basic ...` on proxied requests to `go2rtc` so the browser only prompts once.
  - If unset, `go2rtc-ptz-ui` serves without Basic Auth (relying on network/reverse-proxy isolation such as `@lan_clients`).

### Runtime Environment Variables
| Variable | Default | Description |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `GO2RTC_URL` | `http://go2rtc:1984` | Upstream `go2rtc` HTTP API base URL (for streaming/signaling proxy) |
| `GO2RTC_CONFIG_PATH` | `/config/go2rtc.yaml` | Path to mounted `go2rtc.yaml` |
| `PTZ_DEFAULT_SPEED` | `0.5` | Default ONVIF PTZ velocity (`0.1..1.0`) |
| `PTZ_MAX_HOLD_MS` | `3000` | Server-side safety auto-stop timeout |

- **Secret hygiene & fail-closed startup:** Never serialize ONVIF passwords, `api.password`, or raw `go2rtc.yaml` contents to `/api/cameras`, HTML, or logs. Validate `GO2RTC_CONFIG_PATH` is readable and yields at least one stream, and `GO2RTC_URL` is a valid URL; exit non-zero on error.

---

## 5. Public Docker Image & Release Pipeline

### Multi-Stage `Dockerfile`
- **Builder:** `golang:1.23-alpine` (`CGO_ENABLED=0`, `GOOS=linux`, `GOARCH=${TARGETARCH}`) with embedded static UI assets (`//go:embed web/*`).
- **Runtime:** `gcr.io/distroless/static-debian12:nonroot` (runs as non-root `65532:65532`), exposing `8080`.
- **Clean image guarantees:** Zero baked-in IPs, hostnames, credentials, or domain names.

### GitHub Actions (`.github/workflows/release.yml`)
- Trigger on `push` to `main` and version tags (`v*.*.*`), plus PR validation (`go test ./...`, `go vet ./...`, Docker build check).
- Use `docker/setup-qemu-action` + `docker/setup-buildx-action` + `docker/build-push-action` to publish multi-arch manifests (`linux/amd64`, `linux/arm64`) to **`ghcr.io/<owner>/go2rtc-ptz-ui`**.
- Tagging: semver tags (`v0.1.0`, `0.1`, `latest` on releases) and commit SHA tags for traceability.

---

## 6. Integration Plan for `home-infra`

Once `ghcr.io/<owner>/go2rtc-ptz-ui:v0.1.0` is published:
1. **`server/cameras/docker/compose.yml.j2`:** Add the `go2rtc-ptz-ui` service on `ingress_public` and `cameras_egress`, mounting the same `./secrets/go2rtc.yaml:/config/go2rtc.yaml:ro`.
2. **`server/cameras/docker/ingress/public.caddy.j2`:** Change `reverse_proxy go2rtc:1984` to `reverse_proxy go2rtc-ptz-ui:8080` (keeping `@lan_clients` restriction).
3. **`server/cameras/playbook.yml`:** Set `secrets/go2rtc.yaml` group/mode (e.g. `0640`, group `65532`) so the non-root `distroless` container (`65532:65532`) can read it, and add health checks on `/healthz` and `/api/cameras`.

---

## 7. Implementation Milestones & Verification

1. **Milestone 1 — Core Server, Auth & Proxy:**
   - Repo skeleton (`cmd/server`, `internal/config`, `internal/proxy`, `internal/onvif`, `web/`).
   - `go2rtc.yaml` stream/ONVIF/API-auth parser + env-var loader + fail-closed validation.
   - Optional Basic Auth middleware (when `api.username` / `api.password` is set in `go2rtc.yaml`) + reverse proxy to `GO2RTC_URL` scoped to `/video-stream.js`, `/video-rtc.js`, `/api/ws`, `/api/webrtc` (including WebSocket upgrade and upstream `Authorization` injection).
2. **Milestone 2 — ONVIF PTZ Client & API:**
   - WS-Security header generator + `GetProfiles` + `ContinuousMove` + `Stop` + `GotoPreset` / `GetPresets`.
   - `POST /api/ptz` (`camera`, `action`: `move|stop|preset`, `pan`, `tilt`, `zoom`, `preset`) + server-side auto-stop timer.
   - Unit tests against a mock ONVIF HTTP server (`httptest`).
3. **Milestone 3 — Responsive UI:**
   - Embed `web/index.html`, `web/app.js`, `web/styles.css` using `<video-stream>`.
   - Camera tabs with a single selected-camera view and automatic start/stop on tab selection, main/sub stream toggle, pointer D-pad, desktop keyboard controls, mobile Safari/Chrome layout & audio handling.
4. **Milestone 4 — Container & GHCR Release:**
   - Multi-arch `Dockerfile`, `.github/workflows/ci.yml`, `.github/workflows/release.yml`, and `README.md`.
   - Smoke test `linux/arm64` image on `edge` (Raspberry Pi 4) with `sala` and `quarto_bia` Tapo C210 cameras.
5. **Milestone 5 — `home-infra` Cutover:**
   - Wire pinned GHCR image into `server/cameras/` and deploy to `edge`.
