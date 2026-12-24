package deploy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/murandido/projerchestral/internal/fakedocker"
	"github.com/murandido/projerchestral/internal/github"
)

const bigCompose = `
services:
  db-dev:
    image: postgres:16-alpine
    ports: ["5432:5432"]
    profiles: [dev]
  db:
    image: postgres:16-alpine
    container_name: loja-db
    environment: { POSTGRES_PASSWORD: $DB_PASSWORD }
    volumes: ["db_data:/var/lib/postgresql/data"]
    healthcheck: { test: ["CMD-SHELL", "pg_isready -U postgres"], interval: 5s }
    profiles: [prod]
  migrate:
    image: ghcr.io/eu/loja:${IMAGE_TAG:-latest}
    command: ["migrate"]
    profiles: [prod]
  api:
    image: ghcr.io/eu/loja:${IMAGE_TAG:-latest}
    container_name: http-server
    environment: ["DB_PASSWORD=$DB_PASSWORD", "OPCIONAL=${OPCIONAL:-x}", SOLTA]
    ports: ["8080:3000"]
    mem_limit: 700m
    depends_on:
      db: { condition: service_healthy }
      migrate: { condition: service_completed_successfully }
      proxy: { condition: service_started }
    profiles: [prod]
  worker:
    build: { context: .., dockerfile: back/Dockerfile, target: worker, args: { NOME: worker } }
    env_file: .env
    profiles: [prod]
  proxy:
    image: caddy:2
    ports: ["80:80"]
    volumes: ["./Caddyfile:/etc/caddy/Caddyfile"]
    profiles: [prod]
  raiz:
    image: alpine
    privileged: true
  espia:
    image: alpine
    volumes: ["/var/run/docker.sock:/s"]
volumes:
  db_data:
`

type importEnv struct {
	*env
	hub  *fakedocker.GitHub
	fake func(context.Context, string, string, ...string) (string, error)
}

func importer(t *testing.T) *importEnv {
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("precisa do docker compose")
	}
	e := &importEnv{env: creator(t), hub: &fakedocker.GitHub{Repos: map[string]map[string]string{
		"eu/loja": {"back/docker-compose.yml": bigCompose, "back/Dockerfile": "FROM x\nEXPOSE 9000", "back/.env.example": "EXEMPLO=1\n#NAO=1"},
		"eu/site": {"Dockerfile": "FROM a\nEXPOSE 1\nFROM b\nexpose 8080/tcp\nVOLUME [\"/dados\"]\n", ".gitmodules": "", "docs/x.md": ""},
		"eu/nada": {"README.md": ""},
	}}}
	s := httptest.NewServer(e.hub)
	t.Cleanup(s.Close)
	e.gh = github.New(s.URL, t.TempDir())
	e.fake = e.cfg.Run
	e.cfg.Run = func(ctx context.Context, dir, project string, a ...string) (string, error) {
		if slices.Contains(a, "config") {
			cmd := exec.CommandContext(ctx, "docker", append([]string{"compose", "-p", project}, a[1:]...)...)
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			return string(out), err
		}
		return e.fake(ctx, dir, project, a...)
	}
	return e
}

func bigForm() Import {
	return Import{Repo: "eu/loja", File: "back/docker-compose.yml", Services: []string{"db", "migrate", "api", "worker"}, Profile: "prod", Service: "api",
		Name: "vendas", Tag: "1.4.0", Access: Public, Domain: "loja.exemplo.com", Port: 3000, Memory: 256,
		Env: "export DB_PASSWORD='a$b\"c\\ #d'\nSOLTA=\nDB_PASSWORD_DEV=nao\n"}
}

func (e *importEnv) load(t *testing.T, in Import) Job {
	c, err := e.PrepareImport(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	e.BeginCreate(c)
	e.Create(context.Background(), c)
	return e.Job()
}

func TestReadSource(t *testing.T) {
	e, ctx := importer(t), context.Background()
	s, err := e.ReadSource(ctx, "https://github.com/eu/loja", "")
	if err != nil || s.Error != "" {
		t.Fatal(err, s)
	}
	by := map[string]Service{}
	for _, v := range s.Services {
		by[v.Name] = v
	}
	for _, n := range []string{"proxy", "raiz", "espia"} {
		if by[n].Blocked == "" {
			t.Errorf("%s deveria ser recusado", n)
		}
	}
	if a := by["api"]; !a.Follows || a.Build || a.Image != "ghcr.io/eu/loja" || a.Port != 3000 || len(a.Vars) != 3 || a.Blocked != "" {
		t.Errorf("%+v", a)
	}
	if w := by["worker"]; !w.Build || w.Image != "ghcr.io/eu/loja" || w.Port != 9000 || len(w.Vars) != 1 || w.Blocked != "" {
		t.Errorf("%+v", w)
	}
	if db := by["db"]; db.Follows || db.Image != "postgres:16-alpine" {
		t.Errorf("%+v", db)
	}
	if !slices.Equal(s.Profiles, []string{"dev", "prod"}) {
		t.Error(s.Profiles)
	}
	if s, err = e.ReadSource(ctx, "eu/site", ""); err != nil || len(s.Services) != 1 || s.Services[0].Port != 8080 || s.Services[0].Data != "/dados" || s.Services[0].Image != "ghcr.io/eu/site" {
		t.Errorf("%+v %v", s, err)
	}
	w := s.Workflow([]string{"app"}, false, "arm64")
	for _, want := range []string{"ubuntu-24.04-arm", `branches: ["main"]`, `context: "."`, "submodules: recursive", "build-$GITHUB_RUN_NUMBER"} {
		if !strings.Contains(w, want) {
			t.Errorf("falta %q em\n%s", want, w)
		}
	}
	for _, bad := range []string{"eu/nada", "eu/sumiu", "eu"} {
		if _, err := e.ReadSource(ctx, bad, ""); err == nil {
			t.Error(bad)
		}
	}
	e.hub.Set("eu/site", "compose.yaml", "include: [x.yaml]\n")
	if s, err = e.ReadSource(ctx, "eu/site", ""); err != nil || !strings.Contains(s.Error, "include") {
		t.Errorf("%+v %v", s, err)
	}
}

// O arquivo criado depois da leitura precisa ser percebido, senão a tela continua pedindo por ele.
func TestSetupSeesNewWorkflow(t *testing.T) {
	e, ctx := importer(t), context.Background()
	look := func() bool {
		s, err := e.Setup(ctx, "eu/site", "Dockerfile", []string{"app"}, false)
		if err != nil {
			t.Fatal(err)
		}
		return s.Installed
	}
	if look() {
		t.Error("ainda não existe")
	}
	e.hub.Set("eu/site", workflowPath, "x")
	if look() {
		t.Error("sem token, a segunda consulta deveria esperar")
	}
	e.src.looked = time.Time{}
	if !look() || !look() {
		t.Error("não percebeu o arquivo novo")
	}
}

func TestImport(t *testing.T) {
	e := importer(t)
	in := bigForm()
	in.Env = "SOLTA=1"
	if _, err := e.PrepareImport(context.Background(), in); err == nil || !strings.Contains(err.Error(), "DB_PASSWORD") {
		t.Fatal(err)
	}
	in = bigForm()
	in.Services = append(in.Services, "espia")
	if _, err := e.PrepareImport(context.Background(), in); err == nil {
		t.Fatal("aceitou container que controla a máquina")
	}
	if j := e.load(t, bigForm()); j.State != "ok" {
		t.Fatalf("%+v", j)
	}
	dir := filepath.Join(e.dir, "vendas")
	body := read(t, dir, "compose.yaml")
	for _, no := range []string{"proxy:\n        condition", "8080", "container_name", "profiles", "build:", "IMAGE_TAG", "caddy"} {
		if strings.Contains(body, no) {
			t.Errorf("sobrou %q em\n%s", no, body)
		}
	}
	if g := groups([]byte(body)); len(g) != 1 || g[0].Tag != "1.4.0" {
		t.Errorf("%+v", g)
	}
	// O Compose precisa ler de volta exatamente a senha digitada.
	out, err := e.cfg.Run(context.Background(), dir, "vendas", "compose", "config", "--format", "json")
	var c struct {
		Services map[string]struct {
			Environment map[string]string
			Restart     string
			Ports       []any
			MemLimit    string `json:"mem_limit"`
			Networks    map[string]struct{ Aliases []string }
		}
	}
	if err != nil || json.Unmarshal([]byte(out), &c) != nil {
		t.Fatal(err, out, body)
	}
	api := c.Services["api"]
	if got := strings.ReplaceAll(api.Environment["DB_PASSWORD"], "$$", "$"); got != `a$b"c\ #d` {
		t.Errorf("%q", got)
	}
	if api.Restart != "unless-stopped" || c.Services["migrate"].Restart != "" || len(api.Ports) != 0 || !slices.Contains(api.Networks["default"].Aliases, "http-server") {
		t.Errorf("%+v", c.Services)
	}
	if _, ok := api.Networks["proxy"]; !ok || len(c.Services["db"].Networks) != 1 {
		t.Error("só quem responde no endereço entra na rede do Caddy")
	}
	if env := read(t, dir, envFile); !strings.Contains(env, "DB_PASSWORD_DEV") {
		t.Error("com env_file, todas as variáveis valem") // o worker recebe o arquivo inteiro
	}
	if site := read(t, e.cfg.Sites, "vendas.caddy"); !strings.Contains(site, "vendas-api-1:3000") {
		t.Error(site)
	}
}

func TestImportKeepsOnlyUsedVars(t *testing.T) {
	e := importer(t)
	in := bigForm()
	in.Services = []string{"api", "db", "migrate"}
	if j := e.load(t, in); j.State != "ok" {
		t.Fatalf("%+v", j)
	}
	for _, f := range []string{envFile, dotEnv} {
		if s := read(t, e.dir, "vendas", f); strings.Contains(s, "_DEV") || !strings.Contains(s, "SOLTA") {
			t.Errorf("%s: %q", f, s)
		}
	}
	task, err := e.PrepareEnv(context.Background(), "vendas", "DB_PASSWORD="+Kept+"\nSOLTA=\"b$c\"")
	if j := e.do(t, task, err); j.State != "ok" || !strings.Contains(read(t, e.dir, "vendas", dotEnv), `SOLTA="b\$c"`) {
		t.Fatalf("%+v %s", j, read(t, e.dir, "vendas", dotEnv))
	}
}

func TestSync(t *testing.T) {
	e, ctx := importer(t), context.Background()
	in := bigForm()
	in.Access, in.Domain = Private, ""
	if j := e.load(t, in); j.State != "ok" {
		t.Fatalf("%+v", j)
	}
	info := e.Info(ctx, "vendas")
	if info.Drifted || info.Source != "eu/loja" || info.Env == nil {
		t.Fatalf("%+v", info)
	}
	old := read(t, e.dir, "vendas", "compose.yaml")
	e.hub.Set("eu/loja", "back/docker-compose.yml", strings.Replace(bigCompose, "SOLTA]", "SOLTA, \"N=$NOVA\"]", 1))
	if _, err := e.PrepareSync(ctx, "vendas"); err == nil || !strings.Contains(err.Error(), "NOVA") {
		t.Fatal(err)
	}
	e.hub.Set("eu/loja", "back/docker-compose.yml", strings.Replace(bigCompose, "700m", "800m", 1)+"  # fim\n")
	e.crash, e.calls = "vendas", nil
	task, err := e.PrepareSync(ctx, "vendas")
	if j := e.do(t, task, err); j.State != "failed" || read(t, e.dir, "vendas", "compose.yaml") != old {
		t.Fatalf("%+v", j)
	}
	e.crash = ""
	task, err = e.PrepareSync(ctx, "vendas")
	if j := e.do(t, task, err); j.State != "ok" {
		t.Fatalf("%+v", j)
	}
	body := read(t, e.dir, "vendas", "compose.yaml")
	if !strings.Contains(body, "800m") || !strings.Contains(body, "100.64.0.1:9001:3000") || !strings.Contains(body, "loja:1.4.0") {
		t.Error(body)
	}
}

func TestAuto(t *testing.T) {
	e, ctx := setup(t, ""), context.Background()
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"token":"x","tags":["1.4.2","1.5.0"]}`))
	}))
	defer reg.Close()
	e.reg.base = reg.URL
	run := func() *Plan {
		p, err := e.PrepareAuto(ctx, "loja")
		if err != nil {
			t.Fatal(err)
		}
		if p != nil {
			e.Begin(p)
			e.Publish(ctx, p)
		}
		return p
	}
	if run() != nil {
		t.Fatal("publicou com o automático desligado")
	}
	g := e.Info(ctx, "loja").Groups[0]
	if err := e.SetAuto(ctx, "loja", true, "ghcr.io/outro/x"); err == nil {
		t.Fatal("aceitou imagem de fora")
	}
	if err := e.SetAuto(ctx, "loja", true, g.Repos[0]); err != nil {
		t.Fatal(err)
	}
	if l := e.AutoProjects(); len(l) != 1 {
		t.Fatal(l)
	}
	e.fail = func(c string) bool { return strings.HasPrefix(c, "pull") }
	if p := run(); p == nil || p.to != g.Newer {
		t.Fatalf("%+v", p)
	}
	if a := e.Info(ctx, "loja").Auto; !a.On || a.Failed != g.Newer {
		t.Fatalf("%+v", a)
	}
	e.fail = nil
	if run() != nil {
		t.Fatal("tentou de novo uma versão que falhou")
	}
	// Publicar à mão e voltar não pode ser desfeito pelo automático.
	for _, v := range [][2]string{{g.Tag, g.Newer}, {g.Newer, g.Tag}} {
		p, err := e.Prepare(ctx, "loja", g.Owner, v[0], v[1])
		if err != nil {
			t.Fatal(err)
		}
		e.Publish(ctx, p)
	}
	if run() != nil {
		t.Fatal("desfez a volta de versão")
	}
	if err := e.SetAuto(ctx, "loja", false, ""); err != nil || e.Info(ctx, "loja").Auto.On {
		t.Fatal(err)
	}
}

func TestBuildVersions(t *testing.T) {
	tags := arrange([]string{"build-9-aaaaaaa", "build-10-bbbbbbb", "latest", "v1.0.0", "v1.2.0", "main"})
	if !slices.Equal(tags, []string{"v1.2.0", "v1.0.0", "build-10-bbbbbbb", "build-9-aaaaaaa"}) {
		t.Fatal(tags)
	}
	for cur, want := range map[string]string{"build-9-aaaaaaa": "build-10-bbbbbbb", "build-10-bbbbbbb": "", "v1.0.0": "v1.2.0", "2.0.0": ""} {
		if got := newer(tags, cur); got != want {
			t.Errorf("%s: %q", cur, got)
		}
	}
}

// Arquivos grandes de verdade podem ser conferidos com COMPOSE_TESTE=arquivo.
func TestRealFile(t *testing.T) {
	file := os.Getenv("COMPOSE_TESTE")
	if file == "" {
		t.Skip()
	}
	e := importer(t)
	b, _ := os.ReadFile(file)
	e.hub.Set("eu/loja", "back/docker-compose.yml", strings.ReplaceAll(string(b), "ghcr.io/murandido", "ghcr.io/eu"))
	s, err := e.ReadSource(context.Background(), "eu/loja", "back/docker-compose.yml")
	if err != nil || s.Error != "" {
		t.Fatal(err, s)
	}
	var names []string
	for _, v := range s.Services {
		t.Log(v.Name, v.Image, v.Follows, v.Port, len(v.Vars), v.Blocked)
		if slices.Contains(v.Profiles, "prod") && v.Blocked == "" {
			names = append(names, v.Name)
		}
	}
	in := bigForm()
	in.Services, in.Service = names, "frontend-prod"
	in.Env = ""
	for _, v := range s.Services {
		for _, x := range v.Vars {
			in.Env += x.Name + "=a\n"
		}
	}
	if j := e.load(t, in); j.State != "ok" {
		t.Fatalf("%+v", j)
	}
	t.Log(read(t, e.dir, "vendas", "compose.yaml"))
}
