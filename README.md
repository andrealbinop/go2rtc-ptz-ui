# go2rtc-ptz-ui

A lightweight, self-contained web UI and ONVIF PTZ sidecar for [`go2rtc`](https://github.com/AlexxIT/go2rtc), packaged as a non-root multi-arch `distroless` container image (`ghcr.io/andrealbinop/go2rtc-ptz-ui`).

## Features

- **Zero-duplication `go2rtc.yaml` discovery:** Reads streams, `onvif://` credentials, `<name>_sub` sub-stream pairings, and optional `api.username` / `api.password` directly from your existing `go2rtc.yaml`.
- **Tabbed single-camera live view + camera controls:** Zero-CDN, zero-build HTML5/CSS/JS UI using `go2rtc`'s `<video-stream>` component; selecting a camera tab starts its stream and stops the previous one. The D-pad is always shown (disabled when PTZ is unavailable), directional presses nudge briefly, and an SD/HD toggle sits beside zoom when a sub-stream exists. Audio and fullscreen use the video component's own controls.
- **Reduced attack surface:** Proxies only `/video-stream.js`, `/video-rtc.js`, `/api/ws`, and `/api/webrtc` to `go2rtc`, keeping `go2rtc`'s admin/config/log endpoints unexposed.
- **Mirrored HTTP Basic Auth:** Automatically enforces constant-time HTTP Basic Auth on all routes (except `/healthz`) when `api.username` and `api.password` are set in `go2rtc.yaml`, and injects `Authorization: Basic ...` on proxied requests to `go2rtc`.
- **Server-side PTZ safety:** Raw ONVIF SOAP 1.2 + WS-Security `UsernameToken` client with automatic server-side `Stop` timer (`PTZ_MAX_HOLD_MS`) if a client disconnects mid-hold.
- **Minimal footprint:** Static Go binary in `gcr.io/distroless/static-debian12:nonroot` (UID/GID `65532`) for `linux/amd64` and `linux/arm64`.

## Quick Start

### `docker run`

Point `GO2RTC_URL` at your existing go2rtc instance and mount its `go2rtc.yaml` read-only:

```sh
docker run -d \
  --name go2rtc-ptz-ui \
  -p 8080:8080 \
  -e GO2RTC_URL=http://your-go2rtc-host:1984 \
  -v ./go2rtc.yaml:/config/go2rtc.yaml:ro \
  ghcr.io/andrealbinop/go2rtc-ptz-ui:latest
```

## Supported `go2rtc.yaml` Conventions

`go2rtc-ptz-ui` discovers cameras and auth settings from `GO2RTC_CONFIG_PATH` (`/config/go2rtc.yaml` by default):

- **`streams:` with `onvif://`:** Any stream whose sources include an `onvif://user:pass@host:port` URI is exposed with PTZ enabled using that camera's host, port, and URL-decoded credentials. Streams without `onvif://` appear in the live viewer with PTZ actions disabled.
- **`<name>_sub` sub-stream pairing:** Any stream named `<name>_sub` is paired automatically as the low-bandwidth SD option for `<name>` rather than shown as a separate camera.
- **`api.username` / `api.password`:** When both are set under `api:` in `go2rtc.yaml`, `go2rtc-ptz-ui` enforces HTTP Basic Auth on all endpoints except `/healthz` and forwards the Basic Auth header upstream to `go2rtc`. When unset, `go2rtc-ptz-ui` serves without Basic Auth (intended for trusted LAN access).

Example `go2rtc.yaml`:

```yaml
api:
  username: admin
  password: secret

streams:
  living_room:
    - rtsp://cam-user:cam-pass@192.168.1.50:554/stream1
    - onvif://cam-user:cam-pass@192.168.1.50:2020
  living_room_sub:
    - rtsp://cam-user:cam-pass@192.168.1.50:554/stream2
  porch:
    - rtsp://cam-user:cam-pass@192.168.1.51:554/stream1
```

## Environment Variables

All environment variables are optional:

| Variable | Default | Description |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | HTTP server listen address |
| `GO2RTC_URL` | `http://go2rtc:1984` | Upstream `go2rtc` base URL for streaming/signaling proxy |
| `GO2RTC_CONFIG_PATH` | `/config/go2rtc.yaml` | Path to the mounted `go2rtc.yaml` |
| `PTZ_DEFAULT_SPEED` | `0.5` | Default ONVIF PTZ velocity (`0.1` to `1.0`) |
| `PTZ_MAX_HOLD_MS` | `3000` | Server-side safety auto-stop timeout in milliseconds |

## Networking & Container Notes

- **WebRTC media ports (`:8555`):** Signaling goes through `/api/ws` and `/api/webrtc` on `go2rtc-ptz-ui`, while WebRTC media itself flows directly between the browser and your existing go2rtc instance on port `8555` TCP/UDP. Ensure those ports are reachable by browsers.
- **Non-root UID `65532` file permissions:** The container runs as `nonroot` (`65532:65532`). Make sure the mounted `go2rtc.yaml` is readable by UID/GID `65532` (for example, `chmod 0644 go2rtc.yaml` or `chown :65532 go2rtc.yaml && chmod 0640 go2rtc.yaml`).

## Local Development & Testing

Run the static checks and race-enabled unit tests:

```sh
go vet ./...
go test -race ./...
```

Run locally against a sample `go2rtc.yaml` and a running `go2rtc` instance:

```sh
GO2RTC_CONFIG_PATH=./go2rtc.yaml GO2RTC_URL=http://localhost:1984 go run ./cmd/server
```
