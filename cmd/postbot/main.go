package main

import (
	"context"
	"errors"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/server"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/writeconcern"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	c, e := server.Configure(os.Environ())
	if e != nil {
		log.Fatal(e)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	features := len(os.Args) == 2 && os.Args[1] == "serve-features"
	if !features && len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "register-webhook" {
			log.Fatal("unknown command")
		}
		reg := server.Server{Config: c, Client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
		if err := reg.RegisterWebhook(ctx); err != nil {
			log.Fatal(err)
		}
		log.Print("Webhook registration verified")
		return
	}
	db, e := mongo.Connect(options.Client().ApplyURI(c.URI).SetBSONOptions(&options.BSONOptions{DefaultDocumentM: true}).SetWriteConcern(writeconcern.Majority()).SetTimeout(10 * time.Second))
	if e != nil {
		log.Fatal("database configuration failed")
	}
	defer db.Disconnect(context.Background())
	s := server.Server{NativeQueues: true, Config: c, DB: db.Database(c.Database), Wake: make(chan struct{}, 1), Client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if features {
		cleanup, err := startFeatures(ctx, stop, &s)
		if err != nil {
			log.Fatal(err)
		}
		defer cleanup()
	}
	if s.Init(ctx) != nil {
		log.Fatal("database initialization failed")
	}
	srv := http.Server{Addr: "0.0.0.0:" + c.Port, Handler: s.Routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 90 * time.Second, WriteTimeout: 180 * time.Second, IdleTimeout: 60 * time.Second}
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		log.Fatal("listener failed")
	}
	defer listener.Close()
	if !features && c.RegisterOnStart {
		if err := s.RegisterWebhook(ctx); err != nil {
			log.Fatalf("Webhook startup failed: %v", err)
		}
		log.Print("Webhook registration verified")
	}
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	go func() {
		if e := srv.Serve(listener); !errors.Is(e, http.ErrServerClosed) {
			log.Print("listener failed")
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	srv.Shutdown(shutdown)
	<-done
}
