// projerchestral mostra e controla projetos Docker Compose de uma VPS, com acesso
// somente pelo Tailscale Serve.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/murandido/projerchestral/internal/server"
)

// version é definida na compilação.
var version = "dev"

func main() {
	show := flag.Bool("version", false, "mostra a versão e sai")
	flag.Parse()
	if *show {
		fmt.Println(version)
		return
	}
	log.SetFlags(0)
	cfg, err := server.LoadConfig()
	if err != nil {
		log.Fatal(err)
	}
	panel := server.New(cfg)
	srv := &http.Server{Addr: cfg.Addr, Handler: panel,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 150 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	go panel.Watch(ctx, time.Minute)
	log.Printf("projerchestral %s: painel em http://%s para https://%s", version, cfg.Addr, cfg.Host)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
