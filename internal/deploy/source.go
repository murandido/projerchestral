package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/murandido/projerchestral/internal/github"
)

const workflowPath = ".github/workflows/projerchestral.yml"

var (
	varRE       = regexp.MustCompile(`\$\$|\$([A-Za-z_][A-Za-z0-9_]*)|\$\{([A-Za-z_][A-Za-z0-9_]*)(:?[-+?])?`)
	exposeRE    = regexp.MustCompile(`(?mi)^\s*EXPOSE\s+(\d+)`)
	volumeRE    = regexp.MustCompile(`(?mi)^\s*VOLUME\s+(?:\[\s*")?(/[^\s"$,\]]+)`)
	includeRE   = regexp.MustCompile(`(?m)^["']?include["']?\s*:`)
	pathRE      = regexp.MustCompile(`^[A-Za-z0-9._@+ /()\[\]-]+$`)
	composeRE   = regexp.MustCompile(`^(docker-)?compose([._-][A-Za-z0-9._-]+)?\.ya?ml$`)
	dockerRE    = regexp.MustCompile(`^(Dockerfile([._-][A-Za-z0-9._-]+)?|[A-Za-z0-9._-]+\.Dockerfile)$`)
	sampleNames = []string{".env.example", ".env.sample", ".env.template", ".env.dist"}

	// O que um serviço pode pedir. Fora daqui está o que daria a ele o controle
	// da máquina, como privileged, devices, cap_add e rede do host.
	keepKeys = []string{"command", "cpus", "depends_on", "deploy", "entrypoint", "env_file", "environment", "expose", "healthcheck", "hostname",
		"image", "init", "mem_limit", "mem_reservation", "memswap_limit", "read_only", "restart", "shm_size", "stop_grace_period", "stop_signal",
		"stdin_open", "tmpfs", "tty", "ulimits", "user", "volumes", "working_dir", "cap_drop"}
	// Isto o painel decide sozinho.
	dropKeys  = []string{"build", "container_name", "develop", "labels", "logging", "networks", "platform", "ports", "profiles", "pull_policy", "scale", "security_opt"}
	buildKeys = []string{"args", "context", "dockerfile", "target", "cache_from", "cache_to", "labels", "platforms", "pull", "tags", "no_cache", "shm_size"}
)

// Var é uma variável que o compose usa.
type Var struct {
	Name     string `json:"name"`
	Optional bool   `json:"optional"`
	Sample   bool   `json:"sample"` // só aparece no .env de exemplo
}

// Service é um container descrito no repositório.
type Service struct {
	Name     string   `json:"name"`
	Profiles []string `json:"profiles"`
	Image    string   `json:"image"`   // o que vai rodar, sem a versão quando ela é do projeto
	Follows  bool     `json:"follows"` // a versão muda junto com o projeto
	Build    bool     `json:"build"`   // precisa do workflow
	Port     int      `json:"port"`    // palpite
	Data     string   `json:"data"`    // palpite, pelo VOLUME do Dockerfile
	Vars     []Var    `json:"vars"`
	Blocked  string   `json:"blocked,omitempty"`

	raw   map[string]any
	build *buildSpec
}

type buildSpec struct {
	image, context, file, target string
	args                         []string
}

// Source é um repositório já lido.
type Source struct {
	Repo     string    `json:"repo"`
	Private  bool      `json:"private"`
	Branch   string    `json:"branch"`
	Files    []string  `json:"files"`
	File     string    `json:"file"`
	Services []Service `json:"services"`
	Profiles []string  `json:"profiles"`
	Error    string    `json:"error,omitempty"`

	sha       string
	volumes   map[string]any
	envFile   bool // algum serviço recebe todas as variáveis
	submodule bool
	workflow  bool
	looked    time.Time // última vez que o workflow foi procurado
	at        time.Time
}

func isCompose(p string) bool { return composeRE.MatchString(path.Base(p)) }

// rank põe na frente o arquivo que mais parece ser o de produção.
func rank(p string) int {
	n := strings.Count(p, "/") * 10
	b := strings.ToLower(path.Base(p))
	switch {
	case strings.Contains(b, "prod"):
		n -= 5
	case strings.Contains(b, "dev"), strings.Contains(b, "test"), strings.Contains(b, "override"), strings.Contains(b, "local"):
		n += 200
	}
	if !isCompose(p) {
		n += 100
	}
	return n
}

// ReadSource lê o repositório e o arquivo escolhido. Sem escolha, pega o mais provável.
func (d *Deployer) ReadSource(ctx context.Context, repo, file string) (*Source, error) {
	repo, err := github.ParseName(repo)
	if err != nil {
		return nil, err
	}
	r, err := d.gh.Repo(ctx, repo)
	if err != nil {
		return nil, err
	}
	all, err := d.gh.Files(ctx, repo, r.Branch)
	if err != nil {
		return nil, err
	}
	s := &Source{Repo: r.Name, Private: r.Private, Branch: r.Branch, Files: []string{}, Services: []Service{}, Profiles: []string{}, at: time.Now()}
	s.submodule, s.workflow = slices.Contains(all, ".gitmodules"), slices.Contains(all, workflowPath)
	for _, p := range all {
		if (isCompose(p) || dockerRE.MatchString(path.Base(p))) && pathRE.MatchString(p) && !strings.Contains("/"+p, "/node_modules/") && !strings.Contains("/"+p, "/vendor/") {
			s.Files = append(s.Files, p)
		}
	}
	slices.SortStableFunc(s.Files, func(a, b string) int { return rank(a) - rank(b) })
	if len(s.Files) == 0 {
		return nil, errors.New("esse repositório não tem Dockerfile nem compose.yaml")
	}
	s.Files = s.Files[:min(30, len(s.Files))]
	if file == "" {
		file = s.Files[0]
	}
	if !slices.Contains(s.Files, file) {
		return nil, errors.New("esse arquivo não está mais no repositório")
	}
	s.File = file
	body, sha, err := d.gh.File(ctx, repo, r.Branch, file)
	if err != nil {
		return nil, err
	}
	s.sha = sha
	if isCompose(file) {
		err = d.parseCompose(ctx, s, body, all)
	} else {
		s.Services = []Service{{Name: "app", raw: map[string]any{
			"build":    map[string]any{"context": "/" + path.Dir(file), "dockerfile": path.Base(file)},
			"env_file": envFile,
		}}}
		s.describe("/", all)
		if m := volumeRE.FindAllSubmatch(body, -1); len(m) > 0 {
			s.Services[0].Data = string(m[len(m)-1][1])
		}
	}
	if err != nil {
		// Ainda dá para escolher outro arquivo.
		s.Error = err.Error()
		return s, nil
	}
	d.guessPorts(ctx, s, body)
	if s.envFile {
		d.sampleVars(ctx, s, all)
	}
	d.mu.Lock()
	d.src = s
	d.mu.Unlock()
	return s, nil
}

// source reaproveita o que a tela acabou de mostrar, para o cadastro usar exatamente aquilo.
func (d *Deployer) source(ctx context.Context, repo, file string) (*Source, error) {
	d.mu.Lock()
	s := d.src
	d.mu.Unlock()
	if s != nil && s.Repo == repo && s.File == file && time.Since(s.at) < time.Hour {
		return s, nil
	}
	s, err := d.ReadSource(ctx, repo, file)
	if err == nil && s.Error != "" {
		err = errors.New(s.Error)
	}
	return s, err
}

// parseCompose deixa o próprio Compose interpretar o arquivo, em uma pasta
// temporária, sem trocar as variáveis.
func (d *Deployer) parseCompose(ctx context.Context, s *Source, body []byte, all []string) error {
	if includeRE.Match(body) {
		return errors.New("esse compose usa include, que o painel não aceita")
	}
	root, err := os.MkdirTemp("", "projerchestral")
	if err != nil {
		return errors.New("não consegui criar uma pasta temporária")
	}
	defer os.RemoveAll(root)
	file := filepath.Join(root, filepath.FromSlash(s.File))
	if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, body, 0o600)); err != nil {
		return errors.New("não consegui gravar na pasta temporária")
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := d.cfg.Run(c, filepath.Dir(file), "x", "compose", "-f", file, "--profile", "*", "config", "--no-interpolate", "--no-env-resolution", "--format", "json")
	if err != nil {
		return errors.New("o Compose não entendeu o arquivo: " + strings.ReplaceAll(lastLines(out, 3), root+"/", ""))
	}
	var f struct {
		Services map[string]map[string]any
		Volumes  map[string]any
	}
	// Avisos do Compose podem vir antes do JSON.
	if i := strings.Index("\n"+out, "\n{"); i >= 0 {
		dec := json.NewDecoder(strings.NewReader(out[i:]))
		dec.UseNumber()
		err = dec.Decode(&f)
	}
	if err != nil || len(f.Services) == 0 {
		return errors.New("o arquivo não tem nenhum serviço")
	}
	s.volumes = f.Volumes
	for _, name := range slices.Sorted(maps.Keys(f.Services)) {
		s.Services = append(s.Services, Service{Name: name, raw: f.Services[name]})
	}
	s.describe(root, all)
	return nil
}

// describe calcula, para cada serviço, a imagem, as variáveis e se ele pode rodar.
func (s *Source) describe(root string, all []string) {
	owner, name, _ := strings.Cut(strings.ToLower(s.Repo), "/")
	base := Registry + "/" + owner + "/" + strings.Trim(name, "._-")
	builds := map[string]*buildSpec{} // builds iguais dividem a mesma imagem
	total := 0
	for i := range s.Services {
		if s.Services[i].raw["build"] != nil {
			total++
		}
	}
	for i := range s.Services {
		v := &s.Services[i]
		v.Profiles = strs(v.raw["profiles"])
		for _, p := range v.Profiles {
			if !slices.Contains(s.Profiles, p) {
				s.Profiles = append(s.Profiles, p)
			}
		}
		image, _ := v.raw["image"].(string)
		own := ownImage(image, owner)
		var err error
		if v.raw["build"] != nil {
			var b *buildSpec
			if b, err = readBuild(root, v.raw["build"], all); err == nil {
				key := fmt.Sprint(b.context, "\x00", b.file, "\x00", b.target, "\x00", b.args)
				if same := builds[key]; same != nil && own == "" {
					b = same
				} else {
					b.image = own
					if own == "" {
						b.image = base
						if total > 1 {
							b.image += "-" + strings.Trim(strings.ToLower(v.Name), "._-")
						}
					}
					builds[key] = b
				}
				v.build, v.Build, v.Follows, v.Image = b, true, true, b.image
			}
		} else if own != "" && followsProject(image) {
			v.Follows, v.Image = true, own
		} else {
			v.Image = image
		}
		if err == nil {
			err = s.check(v, root)
		}
		if err != nil {
			v.Blocked = err.Error()
		}
		if v.raw["env_file"] != nil && v.Blocked == "" {
			s.envFile = true
		}
		v.Vars = findVars(v.clean())
		v.Port = firstTarget(v.raw)
	}
	slices.Sort(s.Profiles)
}

// ownImage devolve a imagem sem a versão, se ela for do dono do repositório.
func ownImage(image, owner string) string {
	repo := image
	if i := strings.Index(image, "$"); i >= 0 {
		repo = image[:i]
	}
	repo, _, _ = strings.Cut(strings.TrimSuffix(repo, ":"), "@")
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	if !strings.HasPrefix(repo, Registry+"/"+owner+"/") || !imageNameRE.MatchString(repo) {
		return ""
	}
	if rest := image[len(repo):]; rest != "" && rest[0] != ':' { // variável no meio do nome
		return ""
	}
	return repo
}

// followsProject: versão escrita por extenso é escolha do dono e fica como está.
func followsProject(image string) bool {
	return strings.Contains(image, "$") || strings.HasSuffix(image, ":latest") || !strings.ContainsAny(image, ":@")
}

func readBuild(root string, v any, all []string) (*buildSpec, error) {
	m, _ := v.(map[string]any)
	for k := range m {
		if !slices.Contains(buildKeys, k) {
			return nil, fmt.Errorf("o build usa %s, que o painel não sabe repetir no GitHub", k)
		}
	}
	ctx, _ := m["context"].(string)
	rel, err := filepath.Rel(root, ctx)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") || strings.ContainsAny(ctx, "$\n") || strings.Contains(ctx, "://") {
		return nil, errors.New("a pasta do build fica fora do repositório ou depende de variável")
	}
	b := &buildSpec{context: filepath.ToSlash(rel)}
	file, _ := m["dockerfile"].(string)
	if file == "" {
		file = "Dockerfile"
	}
	b.target, _ = m["target"].(string)
	b.args = pairs(m["args"])
	b.file = path.Join(b.context, file)
	if path.IsAbs(file) {
		if rel, err := filepath.Rel(root, file); err == nil {
			b.file = filepath.ToSlash(rel)
		}
	}
	for _, a := range append([]string{b.target}, b.args...) {
		if strings.Contains(a, "$") || strings.ContainsAny(a, "\r\n") {
			return nil, errors.New("o build depende de variável, e o GitHub não tem o valor dela")
		}
	}
	for _, a := range b.args {
		if !strings.Contains(a, "=") {
			return nil, fmt.Errorf("o build espera o valor de %s de fora", a)
		}
	}
	if !slices.Contains(all, b.file) {
		return nil, fmt.Errorf("%s não está no repositório", b.file)
	}
	return b, nil
}

// check recusa o que daria ao container acesso à máquina ou o que não funcionaria sem o código.
func (s *Source) check(v *Service, root string) error {
	for _, k := range slices.Sorted(maps.Keys(v.raw)) {
		if !slices.Contains(keepKeys, k) && !slices.Contains(dropKeys, k) && !strings.HasPrefix(k, "x-") {
			return fmt.Errorf("usa %s, que o painel não aceita", k)
		}
	}
	if v.Image == "" {
		return errors.New("não tem imagem nem build")
	}
	vols, _ := v.raw["volumes"].([]any)
	for _, x := range vols {
		m, _ := x.(map[string]any)
		src, _ := m["source"].(string)
		dst, _ := m["target"].(string)
		switch m["type"] {
		case "tmpfs":
		case "volume":
			if !strings.HasPrefix(dst, "/") || strings.Contains(src, "$") {
				return errors.New("o painel não entendeu um dos volumes")
			}
			def, _ := s.volumes[src].(map[string]any)
			if src != "" && (def["external"] != nil || def["driver"] != nil || def["driver_opts"] != nil) {
				return fmt.Errorf("o volume %s é externo ou usa um driver próprio", src)
			}
		default:
			if rel, err := filepath.Rel(root, src); err == nil && !strings.HasPrefix(rel, "../") {
				return fmt.Errorf("monta %s do repositório, e o código não fica na VPS", rel)
			}
			return fmt.Errorf("monta %s da máquina", strings.Replace(src, root, "", 1))
		}
	}
	return nil
}

// clean devolve só as chaves aceitas.
func (v *Service) clean() map[string]any {
	out := map[string]any{}
	for k, x := range v.raw {
		if slices.Contains(keepKeys, k) {
			out[k] = x
		}
	}
	if v.Follows {
		delete(out, "image")
	}
	return out
}

func strs(v any) []string {
	out := []string{}
	l, _ := v.([]any)
	for _, x := range l {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

// pairs aceita as duas formas do Compose, lista e mapa.
func pairs(v any) (out []string) {
	if m, ok := v.(map[string]any); ok {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if m[k] == nil {
				out = append(out, k)
			} else {
				out = append(out, k+"="+fmt.Sprint(m[k]))
			}
		}
		return out
	}
	return strs(v)
}

// findVars procura as variáveis em todos os textos do serviço.
func findVars(svc map[string]any) []Var {
	found := map[string]bool{} // nome -> opcional
	add := func(name string, optional bool) {
		if old, ok := found[name]; name != "" && (!ok || old) {
			found[name] = optional
		}
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			for _, m := range varRE.FindAllStringSubmatch(v, -1) {
				add(m[1]+m[2], strings.HasSuffix(m[3], "-") || strings.HasSuffix(m[3], "+"))
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(svc)
	for _, p := range pairs(svc["environment"]) { // "- CHAVE" sem valor vem de fora
		if envKeyRE.MatchString(p) {
			add(p, false)
		}
	}
	out := []Var{}
	for _, n := range slices.Sorted(maps.Keys(found)) {
		out = append(out, Var{Name: n, Optional: found[n]})
	}
	return out
}

func firstTarget(svc map[string]any) int {
	ports, _ := svc["ports"].([]any)
	for _, p := range ports {
		switch p := p.(type) {
		case map[string]any:
			if n, _ := strconv.Atoi(fmt.Sprint(p["target"])); n > 0 {
				return n
			}
		case string:
			p, _, _ = strings.Cut(p, "/")
			if n, _ := strconv.Atoi(p[strings.LastIndex(p, ":")+1:]); n > 0 {
				return n
			}
		}
	}
	for _, p := range strs(svc["expose"]) {
		if n, _ := strconv.Atoi(p); n > 0 {
			return n
		}
	}
	return 0
}

// guessPorts olha o EXPOSE dos Dockerfiles, quando o compose não diz a porta.
func (d *Deployer) guessPorts(ctx context.Context, s *Source, main []byte) {
	seen := map[string]int{}
	for i := range s.Services {
		v := &s.Services[i]
		if v.build == nil || v.Port > 0 || v.Blocked != "" {
			continue
		}
		n, ok := seen[v.build.file]
		if !ok && len(seen) < 6 {
			body := main
			if v.build.file != s.File {
				body, _, _ = d.gh.File(ctx, s.Repo, s.Branch, v.build.file)
			}
			// O último EXPOSE costuma ser o do estágio final.
			if m := exposeRE.FindAllSubmatch(body, -1); len(m) > 0 {
				n, _ = strconv.Atoi(string(m[len(m)-1][1]))
			}
			seen[v.build.file] = n
		}
		v.Port = n
	}
}

// sampleVars pega os nomes do .env de exemplo, para quem recebe o arquivo inteiro.
func (d *Deployer) sampleVars(ctx context.Context, s *Source, all []string) {
	for _, dir := range slices.Compact([]string{path.Dir(s.File), "."}) {
		for _, n := range sampleNames {
			p := path.Join(dir, n)
			if !slices.Contains(all, p) {
				continue
			}
			body, _, err := d.gh.File(ctx, s.Repo, s.Branch, p)
			if err != nil {
				return
			}
			for i := range s.Services {
				v := &s.Services[i]
				if v.raw["env_file"] == nil {
					continue
				}
				for _, l := range strings.Split(string(body), "\n") {
					k, _, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(l), "export "), "=")
					k = strings.TrimSpace(k)
					if ok && envKeyRE.MatchString(k) && !slices.ContainsFunc(v.Vars, func(x Var) bool { return x.Name == k }) {
						v.Vars = append(v.Vars, Var{Name: k, Sample: true})
					}
				}
			}
			return
		}
	}
}

// Workflow escreve o arquivo que monta as imagens no GitHub.
func (s *Source) Workflow(services []string, releases bool, arch string) string {
	var specs []*buildSpec
	for _, v := range s.Services {
		if v.build != nil && slices.Contains(services, v.Name) && !slices.Contains(specs, v.build) {
			specs = append(specs, v.build)
		}
	}
	if len(specs) == 0 {
		return ""
	}
	runner := "ubuntu-latest"
	if arch == "arm64" {
		runner = "ubuntu-24.04-arm"
	}
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	p("# Criado pelo projerchestral. Monta as imagens, e o painel da VPS baixa e publica.")
	p("name: projerchestral\non:\n  push:")
	if releases {
		p("    tags: [\"v*\"]")
	} else {
		p("    branches: [%s]\n  workflow_dispatch:", quote(s.Branch))
	}
	p("permissions:\n  contents: read\n  packages: write")
	p("concurrency:\n  group: projerchestral\n  cancel-in-progress: false")
	p("jobs:\n  imagem:\n    runs-on: %s\n    strategy:\n      matrix:\n        include:", runner)
	for _, x := range specs {
		p("          - image: %s\n            context: %s\n            file: %s", quote(x.image), quote(x.context), quote(x.file))
		p("            target: %s\n            args: %s", quote(x.target), quote(strings.Join(x.args, "\n")))
	}
	p("    steps:\n      - uses: actions/checkout@v7")
	if s.submodule {
		p("        with:\n          submodules: recursive")
	}
	p("      - uses: docker/setup-buildx-action@v4")
	p("      - uses: docker/login-action@v4\n        with:\n          registry: ghcr.io\n          username: ${{ github.actor }}\n          password: ${{ secrets.GITHUB_TOKEN }}")
	tag := "${{ github.ref_name }}"
	if !releases {
		p("      - id: tag\n        run: echo \"tag=build-$GITHUB_RUN_NUMBER-${GITHUB_SHA::7}\" >> \"$GITHUB_OUTPUT\"")
		tag = "${{ steps.tag.outputs.tag }}"
	}
	p("      - uses: docker/build-push-action@v7\n        with:\n          push: true\n          provenance: false")
	p("          context: ${{ matrix.context }}\n          file: ${{ matrix.file }}\n          target: ${{ matrix.target }}\n          build-args: ${{ matrix.args }}")
	p("          labels: org.opencontainers.image.source=https://github.com/${{ github.repository }}")
	p("          cache-from: type=gha,scope=${{ matrix.image }}\n          cache-to: type=gha,mode=max,scope=${{ matrix.image }}")
	p("          tags: ${{ matrix.image }}:%s", tag)
	return b.String()
}

// quote escreve um texto em JSON, que também é YAML válido.
func quote(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	return strings.TrimSpace(b.String())
}
