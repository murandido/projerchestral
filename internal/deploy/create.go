package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	metaFile  = ".projeto.json"
	envFile   = "app.env"
	firstPort = 9001
	lastPort  = 9999
)

var (
	imageNameRE = regexp.MustCompile(`^ghcr\.io(/[a-z0-9][a-z0-9._-]*){2,4}$`)
	domainRE    = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	dataRE      = regexp.MustCompile(`^(/[A-Za-z0-9_][A-Za-z0-9._-]*)+$`)
	envKeyRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	portRE      = regexp.MustCompile(`:(\d+):\d+"`)
)

// Exposição do projeto.
const (
	Public  = "public"  // domínio, pelo Caddy
	Private = "private" // só na tailnet
	Hidden  = "none"    // sem endereço
)

// NewProject é o formulário de cadastro.
type NewProject struct {
	Name   string `json:"name"`
	Image  string `json:"image"` // ghcr.io/dono/app, sem versão
	Tag    string `json:"tag"`
	Access string `json:"access"`
	Domain string `json:"domain"`
	Port   int    `json:"port"` // porta do programa dentro do container
	Data   string `json:"data"` // pasta do container que deve ser guardada
	Memory int    `json:"memory"`
	Env    string `json:"env"`
}

type meta struct {
	URL    string  `json:"url"`
	Import *Import `json:"import,omitempty"` // só em projetos trazidos do GitHub
}

// Options diz à tela o que esta instalação permite.
type Options struct {
	Create  bool `json:"create"`
	Public  bool `json:"public"`
	Private bool `json:"private"`
}

// Options confere as pastas na hora, para valer sem reiniciar o painel.
func (d *Deployer) Options() Options {
	isDir := func(p string) bool { i, err := os.Stat(p); return p != "" && err == nil && i.IsDir() }
	return Options{isDir(d.cfg.Dir), isDir(d.cfg.Sites), d.cfg.TailscaleIP != ""}
}

// Tags lista as versões de uma imagem ainda não cadastrada.
func (d *Deployer) Tags(ctx context.Context, image string) ([]string, error) {
	if !imageNameRE.MatchString(image) {
		return nil, errors.New("use o nome completo da imagem, como ghcr.io/voce/app")
	}
	return d.tags(ctx, []string{image})
}

// Creation é um cadastro já conferido.
type Creation struct {
	in     NewProject
	dir    string
	files  map[string]string
	images []string // o que baixar antes de subir
	site   string   // conteúdo do arquivo do Caddy
	url    string
	target string // container do programa
	reused bool   // o volume de dados já existia
}

// validate confere o que vale para todo projeto novo.
func (d *Deployer) validate(in *NewProject) error {
	opt := d.Options()
	in.Domain = strings.ToLower(strings.TrimSpace(in.Domain))
	exposed := in.Access == Public || in.Access == Private
	switch {
	case !opt.Create:
		return errors.New("a pasta de projetos não existe nesta máquina")
	case !nameRE.MatchString(in.Name) || len(in.Name) > 40:
		return errors.New("o nome aceita letras minúsculas, números, - e _, até 40 caracteres")
	case !exposed && in.Access != Hidden:
		return errors.New("escolha quem acessa o projeto")
	case exposed && (in.Port < 1 || in.Port > 65535):
		return errors.New("informe a porta que o programa usa dentro do container")
	case in.Memory < 32 || in.Memory > 8192:
		return errors.New("o limite de memória vai de 32 a 8192 MB")
	case in.Data != "" && !dataRE.MatchString(in.Data):
		return errors.New("a pasta de dados precisa ser um caminho completo, como /data")
	case in.Access == Public && !opt.Public:
		return errors.New("projetos públicos ainda não foram ligados nesta máquina")
	case in.Access == Private && !opt.Private:
		return errors.New("falta o endereço do Tailscale na configuração do painel")
	case in.Access == Public && !domainRE.MatchString(in.Domain):
		return errors.New("informe o domínio completo, como app.seudominio.com")
	}
	return nil
}

// PrepareCreate confere o formulário e monta os arquivos, sem gravar nada.
func (d *Deployer) PrepareCreate(ctx context.Context, in NewProject) (*Creation, error) {
	if err := d.validate(&in); err != nil {
		return nil, err
	}
	switch {
	case !imageNameRE.MatchString(in.Image):
		return nil, errors.New("use o nome completo da imagem, como ghcr.io/voce/app")
	case !tagRE.MatchString(in.Tag):
		return nil, errors.New("escolha a versão da imagem")
	}
	env, err := cleanEnv(in.Env)
	if err != nil {
		return nil, err
	}
	var volumes []string
	if in.Data != "" {
		volumes = []string{"dados"}
	}
	c := &Creation{in: in, target: in.Name + "-app-1", images: []string{in.Image + ":" + in.Tag}}
	port, err := d.reserve(ctx, c, volumes)
	if err != nil {
		return nil, err
	}
	m, _ := json.Marshal(meta{URL: c.url})
	c.files = map[string]string{"compose.yaml": d.composeFile(in, port), metaFile: string(m) + "\n", envFile: env}
	return c, nil
}

// reserve confere se o nome está livre e escolhe o endereço.
func (d *Deployer) reserve(ctx context.Context, c *Creation, volumes []string) (port int, err error) {
	in := c.in
	c.dir = filepath.Join(d.cfg.Dir, in.Name)
	if _, err := os.Lstat(c.dir); !errors.Is(err, os.ErrNotExist) {
		return 0, errors.New("já existe uma pasta com esse nome")
	}
	list, err := d.dk.List(ctx)
	if err != nil {
		return 0, errors.New("o Docker não respondeu")
	}
	for _, ct := range list {
		if ct.Labels["com.docker.compose.project"] == in.Name || ct.Name() == c.target {
			return 0, errors.New("já existe um projeto com esse nome")
		}
	}
	for _, v := range volumes {
		has, err := d.dk.HasVolume(ctx, in.Name+"_"+v)
		if err != nil {
			return 0, errors.New("o Docker não respondeu")
		}
		c.reused = c.reused || has
	}
	switch in.Access {
	case Public:
		if _, err := os.Lstat(d.sitePath(in.Name)); !errors.Is(err, os.ErrNotExist) {
			return 0, errors.New("já existe um site com esse nome")
		}
		look, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := d.cfg.Lookup(look, in.Domain); err != nil {
			return 0, fmt.Errorf("%s ainda não aponta para lugar nenhum; crie o registro no seu provedor de domínio e tente de novo", in.Domain)
		}
		c.url = "https://" + in.Domain
		c.site = fmt.Sprintf(siteHeader(in.Name)+"%s {\n\tencode zstd gzip\n\treverse_proxy %s:%d\n}\n", in.Domain, c.target, in.Port)
	case Private:
		if port, err = d.freePort(); err != nil {
			return 0, err
		}
		c.url = fmt.Sprintf("http://%s:%d", d.cfg.Host, port)
	}
	return port, nil
}

func siteHeader(name string) string { return "# Criado pelo painel para o projeto " + name + ".\n" }

func (d *Deployer) sitePath(name string) string {
	return filepath.Join(d.cfg.Sites, name+".caddy")
}

// cleanEnv aceita linhas CHAVE=valor. O valor vale como foi escrito.
func cleanEnv(s string) (string, error) {
	var b strings.Builder
	for i, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(l); t == "" || t[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if k = strings.TrimSpace(k); !ok || !envKeyRE.MatchString(k) || strings.ContainsAny(v, "\x00\r") {
			// Sem repetir a linha: ela pode ter um segredo.
			return "", fmt.Errorf("a linha %d das variáveis não está no formato CHAVE=valor", i+1)
		}
		b.WriteString(k + "=" + v + "\n")
	}
	return b.String(), nil
}

// composeFile só recebe valores já conferidos por PrepareCreate.
func (d *Deployer) composeFile(in NewProject, port int) string {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	p("# Criado pelo painel. Pode editar à mão; o painel só troca a versão da imagem.")
	p("services:\n  app:\n    image: %s:%s", in.Image, in.Tag)
	p("    restart: unless-stopped\n    mem_limit: %dm\n    security_opt: [\"no-new-privileges:true\"]", in.Memory)
	p("    logging:\n      driver: json-file\n      options: { max-size: 10m, max-file: \"3\" }")
	p("    env_file:\n      - path: %s\n        format: raw", envFile)
	if in.Data != "" {
		p("    volumes:\n      - \"dados:%s\"", in.Data)
	}
	if port > 0 {
		p("    ports:\n      - \"%s:%d:%d\"", d.cfg.TailscaleIP, port, in.Port)
	}
	if in.Access == Public {
		p("    networks: [default, proxy]")
	}
	if in.Data != "" {
		p("volumes:\n  dados:")
	}
	if in.Access == Public {
		p("networks:\n  proxy:\n    name: %s\n    external: true", d.cfg.ProxyNetwork)
	}
	return b.String()
}

// freePort olha os projetos cadastrados, inclusive os parados.
func (d *Deployer) freePort() (int, error) {
	var used []int
	dirs, _ := os.ReadDir(d.cfg.Dir)
	for _, e := range dirs {
		if _, body, err := readCompose(filepath.Join(d.cfg.Dir, e.Name())); err == nil {
			for _, m := range portRE.FindAllSubmatch(body, -1) {
				n, _ := strconv.Atoi(string(m[1]))
				used = append(used, n)
			}
		}
	}
	for p := firstPort; p <= lastPort; p++ {
		if !slices.Contains(used, p) {
			return p, nil
		}
	}
	return 0, errors.New("não há porta livre")
}

// BeginCreate registra o cadastro antes de ele rodar.
func (d *Deployer) BeginCreate(c *Creation) Job {
	d.set(func(j *Job) {
		*j = Job{ID: j.ID + 1, Kind: "create", Project: c.in.Name, To: c.in.Tag, State: "running", Message: "Baixando " + c.in.Name}
	})
	return d.Job()
}

// Create sobe o projeto. Se algo falhar, desfaz tudo o que criou.
func (d *Deployer) Create(ctx context.Context, c *Creation) {
	msg, out, err := d.create(ctx, c)
	state, url := "ok", c.url
	if err != nil {
		state, url = "failed", ""
		log.Printf("cadastro projeto=%q falhou: %v", c.in.Name, err)
	}
	d.set(func(j *Job) { j.State, j.Message, j.Output, j.URL = state, msg, lastLines(out, 25), url })
}

func (d *Deployer) create(ctx context.Context, c *Creation) (msg, out string, err error) {
	run := func(limit time.Duration, args ...string) (string, error) {
		r, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		return d.cfg.Run(r, c.dir, c.in.Name, args...)
	}
	if err := os.Mkdir(c.dir, 0o770); err != nil {
		return "Não consegui criar a pasta do projeto.", "", err
	}
	started, sited := false, false
	defer func() {
		if err == nil {
			return
		}
		if sited {
			os.Remove(d.sitePath(c.in.Name))
			if _, e := d.caddy(ctx, "reload"); e != nil {
				log.Printf("cadastro projeto=%q: o Caddy não recarregou ao desfazer: %v", c.in.Name, e)
			}
		}
		if started {
			down := []string{"compose", "down"}
			if !c.reused { // volume que nasceu agora não tem nada a perder
				down = append(down, "--volumes")
			}
			if o, e := run(2*time.Minute, down...); e != nil {
				msg += " Também não consegui remover os containers; confira " + c.dir + "."
				out += "\n" + o
				return
			}
		}
		for f := range c.files {
			os.Remove(filepath.Join(c.dir, f))
		}
		os.Remove(c.dir)
		msg += " Nada ficou para trás."
	}()
	for f, body := range c.files {
		if err := os.WriteFile(filepath.Join(c.dir, f), []byte(body), 0o660); err != nil {
			return "Não consegui gravar os arquivos do projeto.", "", err
		}
	}
	if out, err = run(time.Minute, "compose", "config", "--quiet"); err != nil {
		return "O Compose não aceitou o projeto.", out, err
	}
	for _, image := range c.images {
		d.set(func(j *Job) { j.Message = "Baixando " + path.Base(image) })
		if out, err = run(15*time.Minute, "pull", image); err != nil {
			return "Não consegui baixar " + image + ".", out, err
		}
	}
	d.set(func(j *Job) { j.Message = "Subindo " + c.in.Name })
	started = true
	if out, err = run(4*time.Minute, "compose", "up", "-d", "--wait", "--wait-timeout", "120"); err != nil {
		return "O projeto não subiu.", out + "\n" + d.failedLogs(ctx, c.in.Name), err
	}
	if err := d.stays(ctx, c.in.Name, nil); err != nil {
		return "O programa não ficou ligado.", d.lastLogs(ctx, c.in.Name, false), err
	}
	if c.in.Access != Hidden {
		if err := d.cfg.Dial(ctx, c.target, c.in.Port); err != nil {
			return fmt.Sprintf("O programa ligou, mas não responde na porta %d.", c.in.Port), d.lastLogs(ctx, c.in.Name, false), err
		}
	}
	if c.site != "" {
		d.set(func(j *Job) { j.Message = "Ligando " + c.in.Domain })
		sited = true
		if err := os.WriteFile(d.sitePath(c.in.Name), []byte(c.site), 0o644); err != nil {
			return "Não consegui gravar o site do Caddy.", "", err
		}
		// Valida antes: um arquivo ruim não pode derrubar os outros sites.
		if out, err = d.caddy(ctx, "validate"); err != nil {
			return "O Caddy não aceitou o domínio. Os outros sites não foram afetados.", out, err
		}
		if out, err = d.caddy(ctx, "reload"); err != nil {
			return "O Caddy não aplicou o domínio.", out, err
		}
	}
	return c.in.Name + " está no ar.", "", nil
}

func (d *Deployer) caddy(ctx context.Context, action string) (string, error) {
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return d.cfg.Run(c, "", "", "exec", d.cfg.Caddy, "caddy", action, "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile")
}

// dial espera o programa aceitar conexão, o que pega porta errada no cadastro.
func (d *Deployer) dial(ctx context.Context, container string, port int) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		ips, err := d.dk.IPs(ctx, container)
		for _, ip := range ips {
			var conn net.Conn
			nd := net.Dialer{Timeout: 2 * time.Second}
			if conn, err = nd.DialContext(ctx, "tcp4", net.JoinHostPort(ip, strconv.Itoa(port))); err == nil {
				return conn.Close()
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s não respondeu na porta %d: %v", container, port, err)
		case <-time.After(time.Second):
		}
	}
}

func lookup(ctx context.Context, domain string) error {
	_, err := net.DefaultResolver.LookupHost(ctx, domain)
	return err
}

func readMeta(dir string) (m meta) {
	if b, err := os.ReadFile(filepath.Join(dir, metaFile)); err == nil {
		json.Unmarshal(b, &m)
	}
	return m
}
