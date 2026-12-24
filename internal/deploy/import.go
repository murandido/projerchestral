package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// dotEnv alimenta as variáveis do compose.yaml. Ele é refeito a partir do app.env.
const dotEnv = ".env"

var (
	plainRE   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	yamlWords = []string{"y", "n", "yes", "no", "on", "off", "true", "false", "null"}
)

// Import é o formulário de quem traz um projeto do GitHub. Sem as variáveis,
// ele fica guardado para atualizar o projeto depois.
type Import struct {
	Repo     string   `json:"repo"`
	File     string   `json:"file"`
	Services []string `json:"services"`
	Known    []string `json:"known"` // tudo o que havia para escolher no cadastro
	Profile  string   `json:"profile"`
	Service  string   `json:"service"` // quem recebe o endereço
	Access   string   `json:"access"`
	Port     int      `json:"port"`
	Memory   int      `json:"memory"`
	Data     string   `json:"data"`
	SHA      string   `json:"sha"`

	Name   string `json:"name,omitempty"`
	Tag    string `json:"tag,omitempty"`
	Domain string `json:"domain,omitempty"`
	Env    string `json:"env,omitempty"`
	Auto   bool   `json:"auto,omitempty"`
}

// chosen confere a escolha de containers.
func (s *Source) chosen(names []string) (out []*Service, err error) {
	for i := range s.Services {
		v := &s.Services[i]
		if !slices.Contains(names, v.Name) {
			continue
		}
		if v.Blocked != "" {
			return nil, fmt.Errorf("%s não pode rodar aqui: %s", v.Name, v.Blocked)
		}
		out = append(out, v)
	}
	if len(out) == 0 || len(out) != len(names) {
		return nil, errors.New("escolha os containers do projeto")
	}
	return out, nil
}

func ownImages(list []*Service) (out []string) {
	for _, v := range list {
		if v.Follows && !slices.Contains(out, v.Image) {
			out = append(out, v.Image)
		}
	}
	return out
}

// Setup diz o que falta no GitHub para o projeto poder subir.
type Setup struct {
	Images    []string `json:"images"`
	Tags      []string `json:"tags"`
	Error     string   `json:"error,omitempty"`
	Workflow  string   `json:"workflow,omitempty"`
	URL       string   `json:"url,omitempty"`
	Installed bool     `json:"installed"` // o arquivo do painel já está no repositório
}

// Setup procura as imagens e, se for preciso, escreve o workflow.
func (d *Deployer) Setup(ctx context.Context, repo, file string, services []string, releases bool) (*Setup, error) {
	s, err := d.source(ctx, repo, file)
	if err != nil {
		return nil, err
	}
	list, err := s.chosen(services)
	if err != nil {
		return nil, err
	}
	out := &Setup{Images: []string{}, Tags: []string{}, Installed: true}
	if own := ownImages(list); len(own) > 0 {
		out.Images = own
		if tags, err := d.reg.tags(ctx, own); err != nil {
			out.Error = err.Error()
		} else if tags != nil {
			out.Tags = tags
		}
	}
	if out.Workflow = s.Workflow(services, releases, runtime.GOARCH); out.Workflow != "" {
		out.Installed = d.hasWorkflow(ctx, s, len(out.Tags) == 0)
		out.URL = "https://github.com/" + s.Repo + "/new/" + url.PathEscape(s.Branch) + "?filename=" + url.QueryEscape(workflowPath) + "&value=" + url.QueryEscape(out.Workflow)
	}
	return out, nil
}

// hasWorkflow procura de novo o arquivo que a pessoa acabou de criar no GitHub.
// Sem token o limite é de 60 consultas por hora, então espera mais entre elas.
func (d *Deployer) hasWorkflow(ctx context.Context, s *Source, look bool) bool {
	wait := time.Duration(0)
	if !d.gh.Access().Repos {
		wait = 2 * time.Minute
	}
	d.mu.Lock()
	found := s.workflow
	look = look && !found && time.Since(s.looked) >= wait
	if look {
		s.looked = time.Now()
	}
	d.mu.Unlock()
	if !look {
		return found
	}
	if _, _, err := d.gh.File(ctx, s.Repo, s.Branch, workflowPath); err != nil {
		return false
	}
	d.mu.Lock()
	s.workflow = true
	d.mu.Unlock()
	return true
}

// PrepareImport confere o formulário e monta os arquivos, sem gravar nada.
func (d *Deployer) PrepareImport(ctx context.Context, in Import) (*Creation, error) {
	s, err := d.source(ctx, in.Repo, in.File)
	if err != nil {
		return nil, err
	}
	list, err := s.chosen(in.Services)
	if err != nil {
		return nil, err
	}
	np := NewProject{Name: in.Name, Tag: in.Tag, Access: in.Access, Domain: in.Domain, Port: in.Port, Data: in.Data, Memory: in.Memory}
	if err := d.validate(&np); err != nil {
		return nil, err
	}
	own := ownImages(list)
	if len(own) > 0 && !tagRE.MatchString(in.Tag) {
		return nil, errors.New("escolha a versão")
	}
	if in.Access != Hidden && !slices.Contains(in.Services, in.Service) {
		return nil, errors.New("escolha qual container responde no endereço")
	}
	env, err := cleanEnv(unquoteEnv(in.Env))
	if err != nil {
		return nil, err
	}
	if in.Env, err = keepUsed(env, list); err != nil {
		return nil, err
	}
	c := &Creation{in: np, target: in.Name + "-" + in.Service + "-1"}
	port, err := d.reserve(ctx, c, s.volumeNames(list, in.Data))
	if err != nil {
		return nil, err
	}
	body := d.importFile(s, list, in, port)
	for _, v := range list {
		if v.Follows {
			c.images = append(c.images, v.Image+":"+in.Tag)
		} else if !strings.Contains(v.Image, "$") {
			c.images = append(c.images, v.Image)
		}
	}
	slices.Sort(c.images)
	c.images = slices.Compact(c.images)
	c.files = map[string]string{"compose.yaml": body, envFile: in.Env, dotEnv: dotEnvFile(in.Env), metaFile: importMeta(c.url, s, in)}
	if in.Auto && len(own) > 0 {
		// O que já existe hoje foi visto por quem está cadastrando.
		c.files[autoFile] = Auto{Repo: own[0], Seen: d.newest(ctx, own, in.Tag)}.text()
	}
	return c, nil
}

func importMeta(url string, s *Source, in Import) string {
	in.Name, in.Tag, in.Domain, in.Env, in.Auto = "", "", "", "", false
	in.SHA, in.Known = s.sha, []string{}
	for _, v := range s.Services {
		in.Known = append(in.Known, v.Name)
	}
	b, _ := json.Marshal(meta{url, &in})
	return string(b) + "\n"
}

// unquoteEnv tira as aspas em volta do valor, como nos arquivos .env.
func unquoteEnv(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range lines {
		k, v, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(l), "export "), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		v = strings.TrimSpace(v)
		if n := len(v); n > 1 && (v[0] == '"' || v[0] == '\'') && v[n-1] == v[0] {
			v = v[1 : n-1]
		}
		lines[i] = k + "=" + v
	}
	return strings.Join(lines, "\n")
}

func usedVars(list []*Service) (used map[string]bool, all bool) {
	used = map[string]bool{}
	for _, v := range list {
		all = all || v.raw["env_file"] != nil
		for _, x := range v.Vars {
			used[x.Name] = used[x.Name] || !x.Optional && !x.Sample
		}
	}
	return used, all
}

// keepUsed guarda só o que o projeto usa. Assim dá para colar um .env inteiro
// sem espalhar os segredos de desenvolvimento.
func keepUsed(env string, list []*Service) (string, error) {
	used, all := usedVars(list)
	values := map[string]string{}
	var order []string
	for _, l := range strings.Split(strings.TrimSuffix(env, "\n"), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if _, use := used[k]; !ok || !use && !all {
			continue
		}
		if _, again := values[k]; !again {
			order = append(order, k)
		}
		values[k] = v // a última vale, como no Compose
	}
	var missing []string
	for _, k := range slices.Sorted(maps.Keys(used)) {
		if _, ok := values[k]; used[k] && !ok {
			missing = append(missing, k)
		}
	}
	if n := len(missing); n > 0 {
		names := strings.Join(missing[:min(5, n)], ", ")
		if n > 5 {
			names += fmt.Sprintf(" e mais %d", n-5)
		}
		return "", errors.New("falta nas variáveis: " + names + "; se for para ficar vazia, deixe só o nome e o =")
	}
	var b strings.Builder
	for _, k := range order {
		b.WriteString(k + "=" + values[k] + "\n")
	}
	return b.String(), nil
}

var dotEscape = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`)

// dotEnvFile escapa os valores para o Compose ler exatamente o que foi escrito.
func dotEnvFile(env string) string {
	var b strings.Builder
	b.WriteString("# Refeito pelo painel a partir do " + envFile + ".\n")
	for _, l := range strings.Split(env, "\n") {
		k, v, ok := strings.Cut(l, "=")
		// COMPOSE_* e DOCKER_* mudariam o próprio Compose.
		if ok && !strings.HasPrefix(k, "COMPOSE_") && !strings.HasPrefix(k, "DOCKER_") {
			b.WriteString(k + `="` + dotEscape.Replace(v) + "\"\n")
		}
	}
	return b.String()
}

func (s *Source) volumeNames(list []*Service, data string) (out []string) {
	for _, v := range list {
		vols, _ := v.raw["volumes"].([]any)
		for _, x := range vols {
			m, _ := x.(map[string]any)
			if n, _ := m["source"].(string); n != "" && m["type"] == "volume" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	if data != "" && !isCompose(s.File) {
		out = append(out, "dados")
	}
	return out
}

// importFile monta o compose.yaml do projeto só com as chaves aceitas.
func (d *Deployer) importFile(s *Source, list []*Service, in Import, port int) string {
	once := map[string]bool{} // tarefas que rodam e terminam, como migrações
	for _, v := range list {
		deps, _ := v.raw["depends_on"].(map[string]any)
		for name, x := range deps {
			if m, _ := x.(map[string]any); m["condition"] == "service_completed_successfully" {
				once[name] = true
			}
		}
	}
	services := map[string]any{}
	for _, v := range list {
		c := v.clean()
		c["image"] = v.Image
		if v.Follows {
			c["image"] = v.Image + ":" + in.Tag
		}
		if c["restart"] == nil && !once[v.Name] {
			c["restart"] = "unless-stopped"
		}
		if c["mem_limit"] == nil && c["deploy"] == nil {
			c["mem_limit"] = strconv.Itoa(in.Memory) + "m"
		}
		c["security_opt"] = []any{"no-new-privileges:true"}
		c["logging"] = map[string]any{"driver": "json-file", "options": map[string]any{"max-size": "10m", "max-file": "3"}}
		if c["env_file"] != nil {
			c["env_file"] = []any{map[string]any{"path": envFile, "format": "raw"}}
		}
		if deps, ok := c["depends_on"].(map[string]any); ok {
			deps = maps.Clone(deps)
			maps.DeleteFunc(deps, func(name string, _ any) bool {
				return !slices.ContainsFunc(list, func(o *Service) bool { return o.Name == name })
			})
			if c["depends_on"] = deps; len(deps) == 0 {
				delete(c, "depends_on")
			}
		}
		// Os outros containers podem chamar este pelo nome antigo.
		net := map[string]any{}
		if a := v.aliases(); len(a) > 0 {
			net["aliases"] = a
		}
		nets := map[string]any{"default": net}
		if v.Name == in.Service && in.Access == Public {
			nets["proxy"] = map[string]any{}
		}
		c["networks"] = nets
		if v.Name == in.Service && in.Access == Private {
			c["ports"] = []any{fmt.Sprintf("%s:%d:%d", d.cfg.TailscaleIP, port, in.Port)}
		}
		if in.Data != "" && !isCompose(s.File) {
			c["volumes"] = []any{"dados:" + in.Data}
		}
		services[v.Name] = c
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Criado pelo painel a partir de %s, em github.com/%s.\n# O painel refaz este arquivo ao atualizar do GitHub.\n", s.File, s.Repo)
	b.WriteString("services:\n")
	writeYAML(&b, services, "  ")
	if vols := s.volumeNames(list, in.Data); len(vols) > 0 {
		b.WriteString("volumes:\n")
		for _, v := range vols {
			b.WriteString("  " + yamlKey(v) + ":\n")
		}
	}
	if in.Access == Public {
		fmt.Fprintf(&b, "networks:\n  proxy:\n    name: %s\n    external: true\n", d.cfg.ProxyNetwork)
	}
	return b.String()
}

func (v *Service) aliases() (out []any) {
	add := func(s string) {
		if s != "" && s != v.Name && !strings.Contains(s, "$") && !slices.Contains(out, any(s)) {
			out = append(out, s)
		}
	}
	name, _ := v.raw["container_name"].(string)
	add(name)
	nets, _ := v.raw["networks"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(nets)) {
		m, _ := nets[k].(map[string]any)
		for _, a := range strs(m["aliases"]) {
			add(a)
		}
	}
	return out
}

func yamlKey(k string) string {
	if plainRE.MatchString(k) && !slices.Contains(yamlWords, strings.ToLower(k)) {
		return k
	}
	return quote(k)
}

// writeYAML cobre só o que sai do Compose: mapas, listas e valores simples.
func writeYAML(b *strings.Builder, m map[string]any, pad string) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		b.WriteString(pad + yamlKey(k) + ":")
		switch v := m[k].(type) {
		case map[string]any:
			if len(v) == 0 {
				b.WriteString(" {}\n")
				continue
			}
			b.WriteString("\n")
			writeYAML(b, v, pad+"  ")
		case []any:
			if len(v) == 0 {
				b.WriteString(" []\n")
				continue
			}
			b.WriteString("\n")
			for _, x := range v {
				b.WriteString(pad + "  - " + quote(x) + "\n")
			}
		default:
			b.WriteString(" " + quote(v) + "\n")
		}
	}
}

// PrepareSync refaz o compose.yaml com o que está no GitHub agora.
func (d *Deployer) PrepareSync(ctx context.Context, project string) (*Task, error) {
	dir, body, err := d.openCreated(ctx, project)
	if err != nil {
		return nil, err
	}
	m := readMeta(dir)
	if m.Import == nil {
		return nil, errors.New("este projeto não veio de um repositório")
	}
	in := *m.Import
	s, err := d.ReadSource(ctx, in.Repo, in.File)
	if err == nil && s.Error != "" {
		err = errors.New(s.Error)
	}
	if err != nil {
		return nil, err
	}
	// Ficam os escolhidos que ainda existem, mais os que surgiram depois.
	var names []string
	for _, v := range s.Services {
		old := slices.Contains(in.Known, v.Name)
		if slices.Contains(in.Services, v.Name) || !old && (len(v.Profiles) == 0 || slices.Contains(v.Profiles, in.Profile)) {
			names = append(names, v.Name)
		}
	}
	in.Services = names
	list, err := s.chosen(names)
	if err != nil {
		return nil, err
	}
	if in.Access != Hidden && !slices.Contains(names, in.Service) {
		return nil, fmt.Errorf("o container %s, que responde no endereço, saiu do repositório", in.Service)
	}
	env, err := os.ReadFile(filepath.Join(dir, envFile))
	if err != nil {
		return nil, errors.New("não consegui ler as variáveis atuais")
	}
	if _, err := keepUsed(string(env), list); err != nil {
		return nil, fmt.Errorf("%w. Adicione antes em Variáveis", err)
	}
	own := ownImages(list)
	for _, g := range groups(body) {
		if slices.ContainsFunc(g.Repos, func(r string) bool { return slices.Contains(own, r) }) {
			in.Tag = g.Tag
		}
	}
	if in.Tag == "" && len(own) > 0 {
		if in.Tag = d.newest(ctx, own, ""); in.Tag == "" {
			return nil, errors.New("as imagens do projeto ainda não estão no GitHub")
		}
	}
	port := 0
	if u, err := url.Parse(m.URL); err == nil && in.Access == Private {
		port, _ = strconv.Atoi(u.Port())
	}
	next := map[string]string{"compose.yaml": d.importFile(s, list, in, port), dotEnv: dotEnvFile(string(env)), metaFile: importMeta(m.URL, s, in)}
	return &Task{"sync", project, "Aplicando o que mudou no GitHub", func(ctx context.Context) (string, string, error) {
		return d.swap(ctx, dir, project, next, "O projeto foi atualizado com o que está no GitHub.", "o arquivo anterior")
	}}, nil
}

// swap troca arquivos do projeto, sobe, e volta aos anteriores se ele não ficar no ar.
func (d *Deployer) swap(ctx context.Context, dir, project string, next map[string]string, done, what string) (msg, out string, err error) {
	old := map[string][]byte{}
	for f := range next {
		if old[f], err = os.ReadFile(filepath.Join(dir, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "Não consegui ler os arquivos do projeto. Nada mudou.", "", err
		}
	}
	restore := func() (err error) {
		for f, b := range old {
			p := filepath.Join(dir, f)
			if b == nil {
				err = errors.Join(err, os.Remove(p))
			} else {
				err = errors.Join(err, os.WriteFile(p, b, 0o660))
			}
		}
		return err
	}
	up := func() (string, error) {
		c, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		return d.cfg.Run(c, dir, project, "compose", "up", "-d", "--remove-orphans", "--wait", "--wait-timeout", "120")
	}
	for f, b := range next {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(b), 0o660); err != nil {
			restore()
			return "Não consegui gravar os arquivos do projeto. Nada mudou.", "", err
		}
	}
	c, cancel := context.WithTimeout(ctx, time.Minute)
	out, err = d.cfg.Run(c, dir, project, "compose", "config", "--quiet")
	cancel()
	if err != nil {
		if werr := restore(); werr != nil {
			return "O Compose não aceitou a mudança e não consegui restaurar os arquivos.", out, errors.Join(err, werr)
		}
		return "O Compose não aceitou a mudança. Nada mudou.", out, err
	}
	before, _ := d.fallen(ctx, project)
	if out, err = up(); err == nil {
		err = d.stays(ctx, project, before)
	}
	if err == nil {
		return done, "", nil
	}
	out += "\n" + d.failedLogs(ctx, project)
	d.set(func(j *Job) { j.Message = "O projeto não subiu. Voltando " + what })
	if werr := restore(); werr != nil {
		return "O projeto não subiu e não consegui restaurar os arquivos.", out, errors.Join(err, werr)
	}
	if o, rerr := up(); rerr != nil {
		return "O projeto não subiu, nem com " + what + ".", out + "\n" + o, errors.Join(err, rerr)
	}
	return "O projeto não subiu, então voltei " + what + ".", out, err
}
