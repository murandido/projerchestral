// demo abre o painel em http://localhost:8090 com projetos de mentira.
// Só para desenvolvimento: aqui o usuário do Tailscale é simulado.
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"github.com/murandido/projerchestral/internal/deploy"
	"github.com/murandido/projerchestral/internal/fakedocker"
	"github.com/murandido/projerchestral/internal/server"
)

func main() {
	dir, err := os.MkdirTemp("", "projerchestral")
	if err != nil {
		log.Fatal(err)
	}
	sock := filepath.Join(dir, "docker.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		log.Fatal(err)
	}
	go http.Serve(l, fakedocker.Handler())

	apps := filepath.Join(dir, "apps")
	if err := fakedocker.Apps(apps); err != nil {
		log.Fatal(err)
	}
	reg := httptest.NewServer(fakedocker.Registry())

	hub := httptest.NewServer(fakedocker.Example())

	const host, user = "demo.ts.net", "demo@exemplo.com"
	app := server.New(server.Config{Host: host, Users: map[string]bool{user: true}, Socket: sock,
		Deploy: deploy.Config{Dir: apps, Socket: sock, ConfigDir: dir, RegistryURL: reg.URL, GitHubURL: hub.URL, Run: fakedocker.Run, Settle: time.Second,
			Host: host, TailscaleIP: "100.64.0.1", Sites: dir, Caddy: "caddy-1", ProxyNetwork: "web",
			Lookup: func(context.Context, string) error { return nil },
			// A porta 1 nunca responde, para mostrar o cadastro sendo desfeito.
			Dial: func(_ context.Context, _ string, port int) error {
				if port == 1 {
					return errors.New("sem resposta")
				}
				return nil
			}}})
	go app.Watch(context.Background(), 5*time.Second)
	log.Print("demo em http://localhost:8090")
	log.Fatal(http.ListenAndServe("127.0.0.1:8090", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = host
		r.Header.Set("Tailscale-User-Login", user)
		if r.Header.Get("Origin") != "" {
			r.Header.Set("Origin", "https://"+host)
		}
		app.ServeHTTP(w, r)
	})))
}
