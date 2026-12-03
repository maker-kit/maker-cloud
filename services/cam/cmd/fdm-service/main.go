package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/fdm"
	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/transport"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	key, err := os.ReadFile(os.Getenv("FDM_USER_VERIFICATION_PUBLIC_KEY_FILE"))
	if err != nil {
		return errors.New("FDM_USER_VERIFICATION_PUBLIC_KEY_FILE is required")
	}
	verifier, err := transport.NewUserVerifier(string(key), nil)
	if err != nil {
		return err
	}
	root, err := os.MkdirTemp(os.Getenv("FDM_STATE_PARENT"), "cavo-fdm-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	engine, err := fdm.NewEngine(os.Getenv("FDM_SLICER_PATH"), os.Getenv("FDM_PROFILE_PATH"),
		os.Getenv("FDM_PREVIEW_PARSER_PATH"), os.Getenv("FDM_NODE_PATH"), filepath.Join(root, "engine"))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	service := fdm.NewService(ctx, root, engine)
	defer func() { stop(); service.Wait() }()
	address := os.Getenv("FDM_LISTEN_ADDR")
	if address == "" {
		address = "127.0.0.1:8085"
	}
	server := http.Server{Addr: address, Handler: fdm.Handler(service, verifier), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 45 * time.Second, WriteTimeout: 45 * time.Second}
	go func() {
		<-ctx.Done()
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if server.Shutdown(deadline) != nil {
			_ = server.Close()
		}
	}()
	log.Printf("fdm-service listening on %s", address)
	if err = server.ListenAndServe(); errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
