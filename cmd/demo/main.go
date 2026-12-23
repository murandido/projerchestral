// demo abre o painel em http://localhost:8090 com projetos de mentira.
// Só para desenvolvimento: aqui o usuário do Tailscale é simulado.
package main

import (
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"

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

	const host, user = "demo.ts.net", "demo@exemplo.com"
	app := server.New(server.Config{Host: host, Users: map[string]bool{user: true}, Socket: sock,
		Deploy: deploy.Config{Dir: apps, Socket: sock, ConfigDir: dir, RegistryURL: reg.URL, Run: fakedocker.Run}})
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
