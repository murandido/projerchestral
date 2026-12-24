package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/murandido/projerchestral/internal/docker"
	"github.com/murandido/projerchestral/internal/github"
)

const historyFile = ".versoes.json"

// Config diz onde ficam os projetos e o login do registro.
type Config struct {
	Dir       string // uma pasta por projeto; vazio desliga a publicação
	Socket    string
	ConfigDir string // DOCKER_CONFIG

	Host         string // endereço da máquina na tailnet
	TailscaleIP  string // onde abrir as portas dos projetos privados
	Sites        string // pasta que o Caddy importa, um arquivo por projeto público
	Caddy        string // container do Caddy
	ProxyNetwork string // rede em que o Caddy alcança os projetos públicos

	// Trocados nos testes e no demo.
	RegistryURL string
	GitHubURL   string
	Run         func(ctx context.Context, dir, project string, args ...string) (string, error)
	Settle      time.Duration // quanto observar depois de subir
	Dial        func(ctx context.Context, container string, port int) error
	Lookup      func(ctx context.Context, domain string) error
}

// Deployer publica uma versão por vez. Quem chama garante isso.
type Deployer struct {
	cfg Config
	dk  *docker.Client
	reg *registry

	mu    sync.Mutex
	job   Job
	cache map[string]cached

	gh      *github.Client
	src     *Source             // o último repositório lido
	checks  map[string]check    // última consulta do deploy automático
	drifted map[string]driftedT // o arquivo do repositório mudou desde o cadastro?
}

type driftedT struct {
	yes bool
	at  time.Time
}

type containerT = docker.Container

type cached struct {
	tags []string
	at   time.Time
}

// Job é a última publicação, em andamento ou terminada.
type Job struct {
	ID      int    `json:"id"`
	Kind    string `json:"kind"` // publish, create, env, sync ou remove
	Project string `json:"project"`
	To      string `json:"to"`
	State   string `json:"state"` // running, ok ou failed
	Message string `json:"message"`
	Output  string `json:"output"`
	URL     string `json:"url,omitempty"`
}

// Version é uma troca que deu certo.
type Version struct {
	Owner string    `json:"owner"`
	From  string    `json:"from"`
	To    string    `json:"to"`
	At    time.Time `json:"at"`
}

// GroupInfo é o que a tela mostra de cada grupo de imagens.
type GroupInfo struct {
	Group
	Tags     []string `json:"tags"`
	Newer    string   `json:"newer"`
	Previous string   `json:"previous"`
	Error    string   `json:"error,omitempty"`
}

// Info descreve o que dá para publicar em um projeto.
type Info struct {
	Managed bool        `json:"managed"`
	Reason  string      `json:"reason,omitempty"`
	URL     string      `json:"url,omitempty"`
	Created bool        `json:"created"` // nasceu no painel, que pode editar e remover
	Env     []string    `json:"env"`     // nomes das variáveis; null se não dá para editar
	Data    bool        `json:"data"`
	Groups  []GroupInfo `json:"groups"`
	Auto    AutoInfo    `json:"auto"`
	Source  string      `json:"source,omitempty"` // dono/repo de onde veio
	Drifted bool        `json:"drifted"`          // o compose mudou lá
}

// New cria um Deployer.
func New(cfg Config, dk *docker.Client) *Deployer {
	if cfg.Settle == 0 {
		cfg.Settle = 5 * time.Second
	}
	if cfg.RegistryURL == "" {
		cfg.RegistryURL = "https://" + Registry
	}
	d := &Deployer{cfg: cfg, dk: dk, cache: map[string]cached{}, checks: map[string]check{}, drifted: map[string]driftedT{},
		gh:  github.New(cfg.GitHubURL, cfg.ConfigDir),
		reg: &registry{http: &http.Client{Timeout: 10 * time.Second}, base: cfg.RegistryURL, configDir: cfg.ConfigDir}}
	if d.cfg.Run == nil {
		d.cfg.Run = d.compose
	}
	if d.cfg.Dial == nil {
		d.cfg.Dial = d.dial
	}
	if d.cfg.Lookup == nil {
		d.cfg.Lookup = lookup
	}
	return d
}

// open confere se o projeto é gerenciado e lê o que ele usa hoje.
func (d *Deployer) open(ctx context.Context, project string) (dir, path string, body []byte, err error) {
	dir, ok := d.dir(project)
	if !ok {
		return "", "", nil, errors.New("ele fica fora da pasta do painel")
	}
	list, err := d.dk.Project(ctx, project)
	if err != nil {
		return "", "", nil, errors.New("o Docker não respondeu")
	}
	// Um projeto de mesmo nome em outra pasta seria substituído sem querer.
	for _, c := range list {
		if w := c.Labels["com.docker.compose.project.working_dir"]; w != "" && filepath.Clean(w) != dir {
			return "", "", nil, errors.New("o que está no ar veio de outra pasta")
		}
	}
	path, body, err = readCompose(dir)
	if errors.Is(err, os.ErrPermission) {
		err = errors.New("o painel não tem permissão para ler o compose.yaml")
	}
	return dir, path, body, err
}

// Info lista as versões disponíveis. A consulta ao GitHub vale por 2 minutos.
func (d *Deployer) Info(ctx context.Context, project string) Info {
	dir, _, body, err := d.open(ctx, project)
	if err != nil {
		return Info{Reason: err.Error(), Groups: []GroupInfo{}}
	}
	created, m := exists(filepath.Join(dir, metaFile)), readMeta(dir)
	var env []string
	if created && (usesEnv(body) || m.Import != nil) {
		env = envNames(dir)
	}
	out := Info{Managed: true, URL: m.URL, Auto: d.autoInfo(project, dir), Created: created, Env: env, Data: strings.Contains(string(body), "\nvolumes:\n"), Groups: []GroupInfo{}}
	if m.Import != nil {
		out.Source, out.Drifted = m.Import.Repo, d.drift(ctx, m.Import)
	}
	hist := readHistory(dir)
	for _, g := range groups(body) {
		gi := GroupInfo{Group: g, Previous: previous(hist, g), Tags: []string{}}
		if tags, err := d.tags(ctx, g.Repos); err != nil {
			gi.Error = err.Error()
		} else {
			gi.Tags, gi.Newer = tags, newer(tags, g.Tag)
		}
		out.Groups = append(out.Groups, gi)
	}
	if len(out.Groups) == 0 {
		out.Reason = "nenhuma imagem do ghcr.io com versão escrita no compose.yaml"
	}
	return out
}

func (d *Deployer) tags(ctx context.Context, repos []string) ([]string, error) {
	key := strings.Join(repos, " ")
	d.mu.Lock()
	c, ok := d.cache[key]
	d.mu.Unlock()
	if ok && time.Since(c.at) < 2*time.Minute {
		return c.tags, nil
	}
	tags, err := d.reg.tags(ctx, repos)
	if err != nil {
		return nil, err
	}
	if tags == nil {
		tags = []string{}
	}
	d.remember(repos, tags)
	return tags, nil
}

func (d *Deployer) remember(repos, tags []string) {
	d.mu.Lock()
	d.cache[strings.Join(repos, " ")] = cached{tags, time.Now()}
	d.mu.Unlock()
}

// drift compara o arquivo do cadastro com o que está no GitHub. Vale por 5 minutos.
func (d *Deployer) drift(ctx context.Context, in *Import) bool {
	key := in.Repo + " " + in.File + " " + in.SHA
	d.mu.Lock()
	c, ok := d.drifted[key]
	d.mu.Unlock()
	if ok && time.Since(c.at) < 5*time.Minute {
		return c.yes
	}
	c = driftedT{at: time.Now()}
	if _, sha, err := d.gh.File(ctx, in.Repo, "HEAD", in.File); err == nil {
		c.yes = sha != in.SHA
	}
	d.mu.Lock()
	d.drifted[key] = c
	d.mu.Unlock()
	return c.yes
}

// GitHub dá acesso à lista de repositórios e aos tokens.
func (d *Deployer) GitHub() *github.Client { return d.gh }

// Job devolve uma cópia da última publicação.
func (d *Deployer) Job() Job { d.mu.Lock(); defer d.mu.Unlock(); return d.job }

func (d *Deployer) set(f func(*Job)) { d.mu.Lock(); f(&d.job); d.mu.Unlock() }

// Plan é uma publicação já conferida.
type Plan struct {
	project, dir, path string
	old, new           []byte
	group              Group
	to                 string
}

// Prepare confere o pedido antes de mexer em qualquer coisa.
func (d *Deployer) Prepare(ctx context.Context, project, owner, from, to string) (*Plan, error) {
	dir, path, body, err := d.open(ctx, project)
	if err != nil {
		return nil, err
	}
	if !tagRE.MatchString(to) {
		return nil, errors.New("versão inválida")
	}
	i := slices.IndexFunc(groups(body), func(g Group) bool { return g.Owner == owner && g.Tag == from })
	if i < 0 {
		return nil, errors.New("a versão atual mudou; recarregue a página")
	}
	if from == to {
		return nil, errors.New("essa versão já está em uso")
	}
	g := groups(body)[i]
	return &Plan{project, dir, path, body, retag(body, g, to), g, to}, nil
}

// Begin registra a publicação antes de ela rodar, para a tela já poder acompanhar.
func (d *Deployer) Begin(p *Plan) Job {
	d.set(func(j *Job) {
		*j = Job{ID: j.ID + 1, Kind: "publish", Project: p.project, To: p.to, State: "running", Message: "Baixando " + p.to}
	})
	return d.Job()
}

// Publish baixa a versão, sobe e confere. Se ela não subir, volta para a anterior.
func (d *Deployer) Publish(ctx context.Context, p *Plan) {
	msg, out, err := d.publish(ctx, p)
	state := "ok"
	if err != nil {
		state = "failed"
		log.Printf("publicação projeto=%q versão=%q falhou: %v", p.project, p.to, err)
	}
	d.noteAuto(ctx, p, err == nil, msg)
	d.set(func(j *Job) { j.State, j.Message, j.Output = state, msg, lastLines(out, 25) })
}

func (d *Deployer) publish(ctx context.Context, p *Plan) (msg, out string, err error) {
	// Pega erro no arquivo ou .env sem permissão enquanto nada mudou ainda.
	c, cancel := context.WithTimeout(ctx, time.Minute)
	out, err = d.cfg.Run(c, p.dir, p.project, "compose", "config", "--quiet")
	cancel()
	if err != nil {
		return "O Compose não aceitou os arquivos do projeto. Nada mudou.", out, err
	}
	// Baixa antes de tocar no arquivo: se falhar, nada mudou.
	for _, repo := range p.group.Repos {
		c, cancel := context.WithTimeout(ctx, 15*time.Minute)
		o, err := d.cfg.Run(c, p.dir, p.project, "pull", repo+":"+p.to)
		cancel()
		if err != nil {
			return fmt.Sprintf("Não consegui baixar a %s. Nada mudou.", p.to), o, err
		}
	}
	if err := os.WriteFile(p.path, p.new, 0o640); err != nil {
		os.WriteFile(p.path, p.old, 0o640)
		return "Sem permissão para gravar o compose.yaml. Nada mudou.", "", err
	}
	d.set(func(j *Job) { j.Message = "Subindo " + p.to })
	before, _ := d.fallen(ctx, p.project)
	up := []string{"compose", "up", "-d", "--wait", "--wait-timeout", "120"}
	c, cancel = context.WithTimeout(ctx, 4*time.Minute)
	out, err = d.cfg.Run(c, p.dir, p.project, up...)
	cancel()
	if err == nil {
		err = d.stays(ctx, p.project, before)
	}
	if err != nil {
		out += "\n" + d.failedLogs(ctx, p.project)
		d.set(func(j *Job) { j.Message = "A " + p.to + " não subiu. Voltando para a " + p.group.Tag })
		if werr := os.WriteFile(p.path, p.old, 0o640); werr != nil {
			return "A " + p.to + " não subiu e não consegui restaurar o compose.yaml.", out, errors.Join(err, werr)
		}
		c, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		if o, rerr := d.cfg.Run(c, p.dir, p.project, up...); rerr != nil {
			return fmt.Sprintf("A %s não subiu, e a %s também não voltou.", p.to, p.group.Tag), out + "\n" + o, errors.Join(err, rerr)
		}
		return fmt.Sprintf("A %s não subiu. A %s voltou ao ar.", p.to, p.group.Tag), out, err
	}
	addHistory(p.dir, Version{p.group.Owner, p.group.Tag, p.to, time.Now().UTC().Truncate(time.Second)})
	d.set(func(j *Job) { j.Message = "Apagando versões antigas" })
	n, freed := d.prune(ctx, p)
	msg = fmt.Sprintf("%s publicada.", p.to)
	if n > 0 {
		msg += fmt.Sprintf(" %d imagens antigas apagadas, até %d MB liberados.", n, freed/1_000_000)
		if n == 1 {
			msg = fmt.Sprintf("%s publicada. 1 imagem antiga apagada, até %d MB liberados.", p.to, freed/1_000_000)
		}
	}
	return msg, "", nil
}

// failedLogs traz o fim do log de quem não ficou saudável, que explica a falha.
var errFell = errors.New("um container caiu depois de ligar")

// fallen lista os containers do projeto que caíram.
func (d *Deployer) fallen(ctx context.Context, project string) (ids []string, err error) {
	list, err := d.dk.List(ctx)
	for _, ct := range list {
		bad := ct.State == "restarting" || ct.State == "exited" && !strings.HasPrefix(ct.Status, "Exited (0)")
		if bad && ct.Labels["com.docker.compose.project"] == project {
			ids = append(ids, ct.ID)
		}
	}
	return ids, err
}

// stays observa o projeto por alguns segundos. Sem healthcheck, o Compose dá
// por pronto um programa que cai logo depois de ligar. O que já estava caído
// antes não conta.
func (d *Deployer) stays(ctx context.Context, project string, before []string) error {
	for end := time.Now().Add(d.cfg.Settle); ; time.Sleep(500 * time.Millisecond) {
		ids, err := d.fallen(ctx, project)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if !slices.Contains(before, id) {
				return errFell
			}
		}
		if !time.Now().Before(end) {
			return nil
		}
	}
}

func (d *Deployer) failedLogs(ctx context.Context, project string) string {
	return d.lastLogs(ctx, project, true)
}

func (d *Deployer) lastLogs(ctx context.Context, project string, onlyBad bool) string {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var b strings.Builder
	list, _ := d.dk.Project(c, project)
	for _, ct := range list {
		if onlyBad && ct.State == "running" && !strings.Contains(ct.Status, "unhealthy") && !strings.Contains(ct.Status, "starting") {
			continue
		}
		if l, err := d.dk.Logs(c, ct.ID); err == nil && len(l) > 0 {
			fmt.Fprintf(&b, "Log de %s:\n%s\n", ct.Name(), lastLines(string(l), 10))
		}
	}
	return b.String()
}

// prune apaga as versões antigas das imagens trocadas. Ficam a atual, a anterior e as que estão em uso.
func (d *Deployer) prune(ctx context.Context, p *Plan) (n int, freed int64) {
	c, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for _, repo := range p.group.Repos {
		list, err := d.dk.Images(c, repo)
		if err != nil {
			log.Printf("limpeza %s: %v", repo, err)
			continue
		}
		for _, im := range list {
			keep := slices.ContainsFunc(im.RepoTags, func(t string) bool {
				return t == repo+":"+p.to || t == repo+":"+p.group.Tag || !strings.HasPrefix(t, repo+":")
			})
			if keep {
				continue
			}
			names := im.RepoTags
			if len(names) == 0 {
				names = []string{im.ID}
			}
			gone := true
			for _, name := range names {
				// Sem força: o Docker recusa apagar imagem usada por algum container.
				if err := d.dk.RemoveImage(c, name); err != nil {
					gone = false
				}
			}
			if gone {
				n++
				freed += im.Size
			}
		}
	}
	return n, freed
}

func readHistory(dir string) (h []Version) {
	if b, err := os.ReadFile(filepath.Join(dir, historyFile)); err == nil {
		json.Unmarshal(b, &h)
	}
	return h
}

func addHistory(dir string, v Version) {
	h := append(readHistory(dir), v)
	b, _ := json.MarshalIndent(h[max(0, len(h)-20):], "", "  ")
	if err := os.WriteFile(filepath.Join(dir, historyFile), append(b, '\n'), 0o640); err != nil {
		log.Printf("histórico: %v", err)
	}
}

func previous(h []Version, g Group) string {
	for _, v := range slices.Backward(h) {
		if v.Owner == g.Owner && v.To == g.Tag {
			return v.From
		}
	}
	return ""
}

// compose roda o Docker sem passar por um shell e sem repassar as variáveis do painel.
func (d *Deployer) compose(ctx context.Context, dir, project string, args ...string) (string, error) {
	switch args[0] {
	case "compose":
		args = append([]string{"compose", "--ansi", "never", "--progress", "plain", "-p", project}, args[1:]...)
	case "pull":
		args = append([]string{"pull", "--quiet"}, args[1:]...)
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + d.cfg.ConfigDir, "DOCKER_CONFIG=" + d.cfg.ConfigDir, "DOCKER_HOST=unix://" + d.cfg.Socket}
	cmd.WaitDelay = 5 * time.Second
	var b bytes.Buffer
	cmd.Stdout, cmd.Stderr = &b, &b
	err := cmd.Run()
	return b.String(), err
}
