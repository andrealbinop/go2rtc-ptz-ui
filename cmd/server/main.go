package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/andrealbinop/go2rtc-ptz-ui/internal/config"
	"github.com/andrealbinop/go2rtc-ptz-ui/internal/onvif"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("startup configuration error: %v", err)
	}

	ptzMgr := onvif.NewManager(cfg.Cameras, cfg.PTZMaxHold, nil)
	defer ptzMgr.Close()

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           newHandler(cfg, ptzMgr),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("go2rtc-ptz-ui listening on %s (%d cameras)", cfg.ListenAddr, len(cfg.Cameras))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}
