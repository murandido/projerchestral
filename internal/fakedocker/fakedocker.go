// Package fakedocker imita o mínimo da API do Docker, para o modo demo.
package fakedocker

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

type item struct{ project, name, image, state, health string }

// Handler devolve um Docker de mentira com projetos de exemplo.
func Handler() http.Handler {
	var mu sync.Mutex
	items := []*item{
		{"caddy", "caddy-1", "caddy:2-alpine", "running", "healthy"},
		{"loja", "loja-api-1", "ghcr.io/exemplo/loja-api:1.4.2", "running", "healthy"},
		{"loja", "loja-db-1", "postgres:16-alpine", "running", "healthy"},
		{"notas", "notas-web-1", "ghcr.io/exemplo/notas:0.3.0", "exited", "healthy"},
		{"agenda", "agenda-web-1", "ghcr.io/exemplo/agenda:2.0.1", "running", "unhealthy"},
	}
	find := func(r *http.Request) *item {
		for _, i := range items {
			if i.name == r.PathValue("id") {
				return i
			}
		}
		return &item{}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprint(w, "[")
		for n, i := range items {
			if n > 0 {
				fmt.Fprint(w, ",")
			}
			status := "Up 3 days (" + i.health + ")"
			if i.state != "running" {
				status = "Exited (0) 2 hours ago"
			}
			fmt.Fprintf(w, `{"Id":%q,"Names":[%q],"Image":%q,"State":%q,"Status":%q,"Labels":{"com.docker.compose.project":%q}}`,
				i.name, "/"+i.name, i.image, i.state, status, i.project)
		}
		fmt.Fprint(w, "]")
	})
	mux.HandleFunc("GET /containers/{id}/stats", func(w http.ResponseWriter, r *http.Request) {
		n := uint64(len(r.PathValue("id")))
		fmt.Fprintf(w, `{"cpu_stats":{"cpu_usage":{"total_usage":%d}},"memory_stats":{"usage":%d}}`,
			uint64(time.Now().UnixNano())/1000*n*2, n*n*900_000)
	})
	mux.HandleFunc("GET /containers/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"Config":{"Tty":true}}`)
	})
	mux.HandleFunc("GET /containers/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().UTC()
		for n := range 40 {
			level, msg := "INFO", fmt.Sprintf("requisição atendida em %d ms", 10+n*3)
			switch n % 17 {
			case 9:
				level, msg = "WARN", "resposta lenta do banco"
			case 14:
				level, msg = "ERROR", "conexão recusada, tentando de novo"
			}
			fmt.Fprintf(w, "%s %s %s\n", now.Add(time.Duration(n-40)*time.Second).Format(time.RFC3339Nano), level, msg)
		}
	})
	mux.HandleFunc("POST /containers/{id}/{act}", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(400 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		find(r).state = map[string]string{"stop": "exited"}[r.PathValue("act")]
		if r.PathValue("act") != "stop" {
			find(r).state = "running"
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}
