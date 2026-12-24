// Package server serve a tela e a API do painel.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/murandido/projerchestral/internal/deploy"
	"github.com/murandido/projerchestral/internal/docker"
	"github.com/murandido/projerchestral/internal/monitor"
)

//go:embed static
var static embed.FS

func assets() fs.FS {
	sub, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	return sub
}

type server struct {
	cfg Config
	dk  *docker.Client
	col *monitor.Collector
	dep *deploy.Deployer
	act chan struct{} // uma ação por vez
}

// Panel é o painel já protegido pelas regras de acesso.
type Panel struct {
	http.Handler
	s *server
}

// New monta o painel.
func New(cfg Config) *Panel {
	d := docker.New(cfg.Socket)
	s := &server{cfg: cfg, dk: d, col: monitor.New(d), dep: deploy.New(cfg.Deploy, d), act: make(chan struct{}, 1)}
	return &Panel{s.guard(s.routes()), s}
}

// Watch publica sozinho as versões novas dos projetos com deploy automático.
// O GitHub não alcança o painel, então é o painel que pergunta.
func (p *Panel) Watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, project := range p.s.dep.AutoProjects() {
			p.s.auto(ctx, project)
		}
	}
}

func (s *server) auto(ctx context.Context, project string) {
	select {
	case s.act <- struct{}{}:
		defer func() { <-s.act }()
	default:
		return // alguém está mexendo; fica para a próxima
	}
	check, cancel := context.WithTimeout(ctx, 20*time.Second)
	plan, err := s.dep.PrepareAuto(check, project)
	cancel()
	if err != nil || plan == nil {
		return
	}
	log.Printf("ação=publicar projeto=%q usuário=automático", project)
	s.dep.Begin(plan)
	// Desligar o painel no meio não pode deixar o projeto pela metade.
	s.dep.Publish(context.WithoutCancel(ctx), plan)
	s.col.Expire()
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(assets()))
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/projects/{project}/logs/{container}", s.logs)
	mux.HandleFunc("GET /api/projects/{project}/versions", s.versions)
	mux.HandleFunc("GET /api/options", func(w http.ResponseWriter, r *http.Request) { reply(w, http.StatusOK, s.dep.Options()) })
	mux.HandleFunc("GET /api/tags", s.tags)
	mux.HandleFunc("POST /api/projects", s.create)
	mux.HandleFunc("GET /api/job", func(w http.ResponseWriter, r *http.Request) { reply(w, http.StatusOK, s.dep.Job()) })
	mux.HandleFunc("POST /api/projects/{project}/publish", s.publish)
	mux.HandleFunc("POST /api/projects/{project}/env", s.env)
	mux.HandleFunc("POST /api/projects/{project}/remove", s.remove)
	mux.HandleFunc("POST /api/projects/{project}/sync", s.sync)
	mux.HandleFunc("POST /api/projects/{project}/auto", s.setAuto)
	mux.HandleFunc("GET /api/github", s.repos)
	mux.HandleFunc("GET /api/github/tokens", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, s.dep.GitHub().Tokens(r.Context()))
	})
	mux.HandleFunc("POST /api/github/token", s.token)
	mux.HandleFunc("GET /api/github/source", s.source)
	mux.HandleFunc("POST /api/github/setup", s.setup)
	mux.HandleFunc("POST /api/import", s.imports)
	mux.HandleFunc("POST /api/projects/{project}/{action}", s.action)
	return mux
}

func (s *server) state(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	st, err := s.col.Get(ctx)
	if err != nil {
		log.Printf("estado: %v", err)
		fail(w, http.StatusBadGateway, "o Docker não respondeu")
		return
	}
	reply(w, http.StatusOK, st)
}

func (s *server) logs(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	list, err := s.dk.Project(ctx, r.PathValue("project"))
	if err != nil {
		fail(w, http.StatusBadGateway, "o Docker não respondeu")
		return
	}
	for _, c := range list {
		if c.Name() == r.PathValue("container") {
			out, err := s.dk.Logs(ctx, c.ID)
			if err != nil {
				log.Printf("logs %s: %v", c.Name(), err)
				fail(w, http.StatusBadGateway, "não consegui ler os logs")
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write(out)
			return
		}
	}
	fail(w, http.StatusNotFound, "container não encontrado")
}

func (s *server) action(w http.ResponseWriter, r *http.Request) {
	project, action := r.PathValue("project"), r.PathValue("action")
	if action != "start" && action != "stop" && action != "restart" {
		fail(w, http.StatusNotFound, "ação desconhecida")
		return
	}
	select {
	case s.act <- struct{}{}:
		defer func() { <-s.act }()
	default:
		fail(w, http.StatusConflict, "outra ação está em andamento")
		return
	}
	// Fechar a aba não pode deixar um projeto pela metade.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
	defer cancel()
	list, err := s.dk.Project(ctx, project)
	if err != nil {
		fail(w, http.StatusBadGateway, "o Docker não respondeu")
		return
	}
	if len(list) == 0 {
		fail(w, http.StatusNotFound, "projeto não encontrado")
		return
	}
	log.Printf("ação=%s projeto=%q usuário=%q", action, project, r.Header.Get("Tailscale-User-Login"))
	var failed []string
	for _, c := range list {
		if err := s.dk.Act(ctx, c.ID, action); err != nil {
			log.Printf("ação=%s container=%s erro=%v", action, c.Name(), err)
			failed = append(failed, c.Name())
		}
	}
	s.col.Expire()
	if len(failed) > 0 {
		fail(w, http.StatusBadGateway, "falhou em: "+strings.Join(failed, ", "))
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) versions(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	reply(w, http.StatusOK, s.dep.Info(ctx, r.PathValue("project")))
}

// publish responde logo e segue em segundo plano. A tela acompanha por /api/job.
func (s *server) publish(w http.ResponseWriter, r *http.Request) {
	var in struct{ Owner, From, To string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "pedido inválido")
		return
	}
	select {
	case s.act <- struct{}{}:
	default:
		fail(w, http.StatusConflict, "outra ação está em andamento")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	check, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	plan, err := s.dep.Prepare(check, r.PathValue("project"), in.Owner, in.From, in.To)
	if err != nil {
		<-s.act
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	log.Printf("ação=publicar projeto=%q imagem=%q de=%q para=%q usuário=%q", r.PathValue("project"), in.Owner, in.From, in.To, r.Header.Get("Tailscale-User-Login"))
	started := s.dep.Begin(plan)
	go func() {
		defer func() { s.col.Expire(); <-s.act }()
		s.dep.Publish(ctx, plan)
	}()
	reply(w, http.StatusAccepted, started)
}

// task confere o pedido, responde e segue trabalhando mesmo se a aba fechar.
func (s *server) task(w http.ResponseWriter, r *http.Request, what string, in any, prepare func(ctx context.Context) (*deploy.Task, error)) {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(in); err != nil {
		fail(w, http.StatusBadRequest, "pedido inválido")
		return
	}
	select {
	case s.act <- struct{}{}:
	default:
		fail(w, http.StatusConflict, "outra ação está em andamento")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	check, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	t, err := prepare(check)
	if err != nil {
		<-s.act
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	log.Printf("ação=%s projeto=%q usuário=%q", what, r.PathValue("project"), r.Header.Get("Tailscale-User-Login"))
	started := s.dep.BeginTask(t)
	go func() {
		defer func() { s.col.Expire(); <-s.act }()
		s.dep.Do(ctx, t)
	}()
	reply(w, http.StatusAccepted, started)
}

func (s *server) env(w http.ResponseWriter, r *http.Request) {
	var in struct{ Env string }
	s.task(w, r, "variáveis", &in, func(ctx context.Context) (*deploy.Task, error) {
		return s.dep.PrepareEnv(ctx, r.PathValue("project"), in.Env)
	})
}

func (s *server) remove(w http.ResponseWriter, r *http.Request) {
	var in struct{ Data bool }
	s.task(w, r, "remover", &in, func(ctx context.Context) (*deploy.Task, error) {
		return s.dep.PrepareRemove(ctx, r.PathValue("project"), in.Data)
	})
}

func (s *server) tags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.dep.Tags(r.Context(), r.FormValue("image"))
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	reply(w, http.StatusOK, tags)
}

// create cadastra um projeto. As variáveis podem ter segredos e nunca vão para o log.
func (s *server) create(w http.ResponseWriter, r *http.Request) {
	var in deploy.NewProject
	s.creation(w, r, &in, func(ctx context.Context) (*deploy.Creation, error) {
		log.Printf("ação=cadastrar projeto=%q imagem=%q versão=%q acesso=%q usuário=%q", in.Name, in.Image, in.Tag, in.Access, r.Header.Get("Tailscale-User-Login"))
		return s.dep.PrepareCreate(ctx, in)
	})
}

// imports cadastra um projeto a partir de um repositório.
func (s *server) imports(w http.ResponseWriter, r *http.Request) {
	var in deploy.Import
	s.creation(w, r, &in, func(ctx context.Context) (*deploy.Creation, error) {
		log.Printf("ação=importar projeto=%q repositório=%q versão=%q acesso=%q usuário=%q", in.Name, in.Repo, in.Tag, in.Access, r.Header.Get("Tailscale-User-Login"))
		return s.dep.PrepareImport(ctx, in)
	})
}

func (s *server) creation(w http.ResponseWriter, r *http.Request, in any, prepare func(context.Context) (*deploy.Creation, error)) {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(in); err != nil {
		fail(w, http.StatusBadRequest, "pedido inválido")
		return
	}
	select {
	case s.act <- struct{}{}:
	default:
		fail(w, http.StatusConflict, "outra ação está em andamento")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	check, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	c, err := prepare(check)
	if err != nil {
		<-s.act
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	started := s.dep.BeginCreate(c)
	go func() {
		defer func() { s.col.Expire(); <-s.act }()
		s.dep.Create(ctx, c)
	}()
	reply(w, http.StatusAccepted, started)
}

func (s *server) sync(w http.ResponseWriter, r *http.Request) {
	s.task(w, r, "atualizar", &struct{}{}, func(ctx context.Context) (*deploy.Task, error) {
		return s.dep.PrepareSync(ctx, r.PathValue("project"))
	})
}

func (s *server) setAuto(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On   bool
		Repo string
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "pedido inválido")
		return
	}
	select {
	case s.act <- struct{}{}:
		defer func() { <-s.act }()
	default:
		fail(w, http.StatusConflict, "outra ação está em andamento")
		return
	}
	log.Printf("ação=automático ligado=%v projeto=%q usuário=%q", in.On, r.PathValue("project"), r.Header.Get("Tailscale-User-Login"))
	if err := s.dep.SetAuto(r.Context(), r.PathValue("project"), in.On, in.Repo); err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) repos(w http.ResponseWriter, r *http.Request) {
	gh := s.dep.GitHub()
	list, err := gh.Repos(r.Context())
	out := map[string]any{"access": gh.Access(), "tokens": gh.Tokens(r.Context()), "repos": list}
	if err != nil {
		out["error"] = err.Error()
	}
	reply(w, http.StatusOK, out)
}

// token guarda um token de leitura. Ele nunca volta para a tela nem vai para o log.
func (s *server) token(w http.ResponseWriter, r *http.Request) {
	var in struct{ Token string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "pedido inválido")
		return
	}
	a, err := s.dep.GitHub().Save(r.Context(), in.Token)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	log.Printf("ação=token do GitHub usuário=%q", r.Header.Get("Tailscale-User-Login"))
	reply(w, http.StatusOK, a)
}

func (s *server) source(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	src, err := s.dep.ReadSource(ctx, r.FormValue("repo"), r.FormValue("file"))
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	reply(w, http.StatusOK, src)
}

func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Repo, File string
		Services   []string
		Releases   bool
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "pedido inválido")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	out, err := s.dep.Setup(ctx, in.Repo, in.File, in.Services, in.Releases)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	reply(w, http.StatusOK, out)
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}
