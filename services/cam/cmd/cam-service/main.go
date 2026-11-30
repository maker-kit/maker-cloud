package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/cam"
	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/transport"
)

func main() {
	// Public verification material only; no User signing key or owner fallback.
	publicPEM := os.Getenv("CAM_USER_VERIFICATION_PUBLIC_KEY")
	if keyFile := os.Getenv("CAM_USER_VERIFICATION_PUBLIC_KEY_FILE"); keyFile != "" {
		if publicPEM != "" {
			log.Fatal("cam-service: configure one User verification key source")
		}
		data, err := os.ReadFile(keyFile)
		if err != nil {
			log.Fatal("cam-service: cannot read User verification public key file")
		}
		publicPEM = string(data)
	}
	verifier, err := transport.NewUserVerifier(publicPEM, nil)
	if err != nil {
		log.Fatal("cam-service: valid User Ed25519 verification public key is required")
	}
	workerPath := os.Getenv("CAM_WORKER_PATH")
	if workerPath == "" {
		log.Fatal("cam-service: CAM_WORKER_PATH is required")
	}
	if filepath.Base(workerPath) == "cam-fixture-worker" && os.Getenv("CAM_ALLOW_FIXTURE_WORKER") != "1" {
		log.Fatal("cam-service: fixture worker requires CAM_ALLOW_FIXTURE_WORKER=1")
	}
	workerPath, err = filepath.Abs(workerPath)
	if err != nil {
		log.Fatalf("cam-service: worker path: %v", err)
	}
	workerDigest, err := executableSHA256(workerPath)
	if err != nil {
		log.Fatalf("cam-service: trusted worker artifact: %v", err)
	}
	objectRoot := envOr("CAM_OBJECT_ROOT", "./var/cam/objects")
	stateRoot := envOr("CAM_STATE_ROOT", "./var/cam/state")
	listenAddr := envOr("CAM_LISTEN_ADDR", "127.0.0.1:8084")

	service, err := cam.NewService(cam.Config{
		ObjectRoot: objectRoot, StateRoot: stateRoot, WorkerArtifactSHA256: workerDigest,
		Runner: cam.ProcessRunner{Command: []string{workerPath, "--request"}},
	})
	if err != nil {
		log.Fatalf("cam-service: initialize: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	service.Start(ctx)

	mux := http.NewServeMux()
	mux.Handle("/mcp", transport.MCPHandler(service, verifier))
	mux.Handle("/", transport.HTTPHandler(service, transport.HTTPOptions{
		ArchiveUploadEnabled: os.Getenv("CAM_BROWSER_UPLOAD_ENABLED") == "1",
		Verifier:             verifier,
	}))
	server := &http.Server{Addr: listenAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	log.Printf("cam-service listening on %s", listenAddr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("cam-service: %v", err)
	}
}

func executableSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
