package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/server"
)

// One process owns all feature sessions. Never start a second Telegram receiver.
func startFeatures(ctx context.Context, stop context.CancelFunc, s *server.Server) (func(), error) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	fd, err := listener.File()
	if err != nil {
		return nil, err
	}
	defer fd.Close()
	secret := rand.Text()
	if err = s.AttachFeatures(listener.Addr().String(), secret); err != nil {
		return nil, err
	}
	cmd := exec.Command("python3", "-m", "gunicorn", "--no-control-socket", "--workers", "1", "--threads", "10", "--bind", "fd://3", "--timeout", "0", "--graceful-timeout", "22", "features_app:create_app()")
	cmd.ExtraFiles = []*os.File{fd}
	cmd.Env = append(os.Environ(), "POSTBOT_LOCAL_AUTH="+secret, "WEBHOOK_URL="+strings.TrimSuffix(s.Hook, "/webhook"), "GUNICORN_CMD_ARGS=")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Start(); err != nil {

		return nil, err
	}
	done := make(chan struct{})
	go func() {
		err := cmd.Wait()
		close(done)
		if ctx.Err() == nil {
			log.Printf("feature worker exited: %v", err)
			stop()
		}
	}()
	closeWorker := func() {

		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(25 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	startup, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	for startup.Err() == nil {
		if s.FeatureReady(startup) {
			return closeWorker, nil
		}
		select {
		case <-startup.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	closeWorker()
	return nil, errors.New("feature worker failed to initialize")
}
