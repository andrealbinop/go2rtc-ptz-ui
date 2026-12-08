# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/go2rtc-ptz-ui ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/go2rtc-ptz-ui /go2rtc-ptz-ui

USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/go2rtc-ptz-ui"]
