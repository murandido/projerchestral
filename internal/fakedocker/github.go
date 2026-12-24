package fakedocker

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// GitHub finge a API do GitHub. As chaves são dono/repo e o caminho do arquivo.
type GitHub struct {
	mu    sync.Mutex
	Repos map[string]map[string]string
}

// Set troca um arquivo, como um push faria.
func (g *GitHub) Set(repo, path, body string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.Repos[repo][path] = body
}

func (g *GitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := func(v any) { json.NewEncoder(w).Encode(v) }
	repo := func(n string) map[string]any {
		return map[string]any{"full_name": n, "private": strings.HasSuffix(n, "loja"), "default_branch": "main"}
	}
	if r.URL.Path == "/user" {
		w.Header().Set("X-OAuth-Scopes", "read:packages")
		w.Header().Set("GitHub-Authentication-Token-Expiration", time.Now().AddDate(0, 0, 9).UTC().Format("2006-01-02 15:04:05 UTC"))
		out(map[string]string{"login": "voce"})
		return
	}
	if r.URL.Path == "/user/repos" {
		list := []any{}
		for _, n := range slices.Sorted(maps.Keys(g.Repos)) {
			list = append(list, repo(n))
		}
		out(list)
		return
	}
	p := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/repos/"), "/", 4)
	if len(p) < 2 || g.Repos[p[0]+"/"+p[1]] == nil {
		http.NotFound(w, r)
		return
	}
	name := p[0] + "/" + p[1]
	files := g.Repos[name]
	switch {
	case len(p) == 2:
		out(repo(name))
	case p[2] == "git":
		tree := []any{}
		for _, f := range slices.Sorted(maps.Keys(files)) {
			tree = append(tree, map[string]string{"path": f, "type": "blob"})
		}
		out(map[string]any{"tree": tree})
	case p[2] == "contents" && len(p) == 4:
		body, ok := files[p[3]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		out(map[string]string{"content": base64.StdEncoding.EncodeToString([]byte(body)), "sha": fmt.Sprintf("%x", sha1.Sum([]byte(body)))})
	default:
		http.NotFound(w, r)
	}
}

// Example traz um repositório com vários containers e outro só com Dockerfile.
func Example() *GitHub {
	return &GitHub{Repos: map[string]map[string]string{
		"voce/portal": {"compose.yaml": portal, "api/Dockerfile": "FROM alpine\nEXPOSE 8000\n"},
		"voce/site":   {"Dockerfile": "FROM caddy:2\nEXPOSE 8080\n", ".env.example": "TITULO=\nTOKEN=\n"},
		"voce/notas":  {"README.md": "sem nada para rodar"},
	}}
}

const portal = `services:
  web:
    image: ghcr.io/voce/portal-web:${TAG:-latest}
    environment: { API_URL: "http://api:8000", TEMA: "${TEMA:-escuro}" }
    ports: ["3000:3000"]
    depends_on: [api]
    profiles: [prod]
  api:
    image: ghcr.io/voce/portal-api:${TAG:-latest}
    environment: { DB_PASSWORD: $DB_PASSWORD, JWT_SECRET: $JWT_SECRET }
    depends_on: [db]
    profiles: [prod]
  db:
    image: postgres:16-alpine
    environment: { POSTGRES_PASSWORD: $DB_PASSWORD }
    volumes: ["dados_db:/var/lib/postgresql/data"]
    profiles: [prod]
  proxy:
    image: caddy:2-alpine
    ports: ["80:80", "443:443"]
    volumes: ["./Caddyfile:/etc/caddy/Caddyfile"]
    profiles: [prod]
  db-dev:
    image: postgres:16-alpine
    ports: ["5432:5432"]
    profiles: [dev]
volumes:
  dados_db:
`
