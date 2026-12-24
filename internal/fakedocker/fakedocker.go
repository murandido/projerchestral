// Package fakedocker imita o mínimo da API do Docker, para o modo demo.
package fakedocker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type item struct{ project, name, image, state, health string }

var (
	imageRE   = regexp.MustCompile(`image: "?([^\s"]+)`)
	serviceRE = regexp.MustCompile(`(?m)^  (\S+):\n(?:    .*\n)*?    image: "([^"]+)"`)
	building  time.Time // quando alguém procurou a imagem do voce/site

	mu    sync.Mutex
	items = []*item{
		{"caddy", "caddy-1", "caddy:2-alpine", "running", "healthy"},
		{"loja", "loja-api-1", "ghcr.io/exemplo/loja-api:1.4.2", "running", "healthy"},
		{"loja", "loja-db-1", "postgres:16-alpine", "running", "healthy"},
		{"notas", "notas-web-1", "ghcr.io/exemplo/notas:0.3.0", "exited", "healthy"},
		{"agenda", "agenda-web-1", "ghcr.io/exemplo/agenda:2.0.1", "running", "unhealthy"},
	}
)

// Registry imita a lista de versões do ghcr.io.
func Registry() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /token", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"token":"demo"}`) })
	mux.HandleFunc("GET /v2/{owner}/{app}/tags/list", func(w http.ResponseWriter, r *http.Request) {
		tags := map[string]string{"loja-api": `"1.3.0","1.4.0","1.4.1","1.4.2","1.5.0"`, "agenda": `"2.0.0","2.0.1"`, "notas": `"0.3.0"`, "blog": `"1.0.0","1.1.0"`}
		tags["portal-api"], tags["portal-web"] = `"build-41-9c1d2e3","build-42-a8dc60b"`, `"build-41-9c1d2e3","build-42-a8dc60b"`
		mu.Lock()
		if r.PathValue("app") == "site" {
			if building.IsZero() {
				building = time.Now()
			} else if time.Since(building) > 8*time.Second {
				tags["site"] = `"build-1-0f3b7aa"`
			}
		}
		mu.Unlock()
		if tags[r.PathValue("app")] == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, `{"tags":[%s]}`, tags[r.PathValue("app")])
	})
	return mux
}

// Apps escreve em dir as pastas dos projetos de exemplo.
func Apps(dir string) error {
	for _, i := range items {
		if !strings.HasPrefix(i.image, "ghcr.io/") {
			continue
		}
		if err := os.MkdirAll(filepath.Join(dir, i.project), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, i.project, "compose.yaml"), []byte("services:\n  app:\n    image: "+i.image+"\n"), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Run finge o comando docker. A versão 1.4.1 nunca sobe, para mostrar a volta automática.
func Run(_ context.Context, dir, project string, args ...string) (string, error) {
	if slices.Contains(args, "--no-interpolate") { // ler um compose não mexe em nada
		cmd := exec.Command("docker", append([]string{"compose", "-p", project}, args[1:]...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	time.Sleep(1500 * time.Millisecond)
	if args[0] != "compose" || args[1] == "config" {
		return "", nil
	}
	if args[1] == "down" {
		mu.Lock()
		defer mu.Unlock()
		items = slices.DeleteFunc(items, func(i *item) bool { return i.project == project })
		return "", nil
	}
	body, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	if err != nil {
		return "", err
	}
	image := imageRE.FindStringSubmatch(string(body))[1]
	if strings.HasSuffix(image, ":1.4.1") {
		return "Container loja-api-1  Error\ncontainer loja-api-1 is unhealthy", errors.New("exit status 1")
	}
	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, i := range items {
		if i.project == project && strings.HasPrefix(i.image, "ghcr.io/") {
			i.image, i.state, i.health, found = image, "running", "healthy", true
		}
	}
	if many := serviceRE.FindAllStringSubmatch(string(body), -1); !found && len(many) > 0 {
		for _, m := range many {
			items = append(items, &item{project, project + "-" + m[1] + "-1", m[2], "running", "healthy"})
		}
		return "", nil
	}
	if !found {
		items = append(items, &item{project, project + "-app-1", image, "running", "healthy"})
	}
	return "", nil
}

// Handler devolve um Docker de mentira com projetos de exemplo.
func Handler() http.Handler {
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
	mux.HandleFunc("GET /volumes", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"Volumes":[]}`) })
	mux.HandleFunc("GET /images/json", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "[]") })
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
