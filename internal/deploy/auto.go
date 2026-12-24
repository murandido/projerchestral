package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const autoFile = ".automatico.json"

// Auto é o deploy automático de um projeto. O arquivo só existe com ele ligado.
type Auto struct {
	Repo    string `json:"repo"`              // uma das imagens que mudam juntas
	Seen    string `json:"seen"`              // última versão já tratada: ela não é tentada de novo
	Failed  string `json:"failed,omitempty"`  // versão que não subiu
	Message string `json:"message,omitempty"` // o que aconteceu com ela
}

// AutoInfo é o que a tela mostra.
type AutoInfo struct {
	On      bool      `json:"on"`
	Failed  string    `json:"failed,omitempty"`
	Message string    `json:"message,omitempty"`
	Error   string    `json:"error,omitempty"` // a última consulta falhou
	Checked time.Time `json:"checked,omitzero"`
}

type check struct {
	at  time.Time
	err string
}

func (a Auto) text() string { b, _ := json.Marshal(a); return string(b) + "\n" }

func readAuto(dir string) *Auto {
	b, err := os.ReadFile(filepath.Join(dir, autoFile))
	if err != nil {
		return nil
	}
	a := &Auto{}
	if json.Unmarshal(b, a) != nil || a.Repo == "" {
		return nil
	}
	return a
}

func (a Auto) save(dir string) error {
	return os.WriteFile(filepath.Join(dir, autoFile), []byte(a.text()), 0o660)
}

func (d *Deployer) autoInfo(project, dir string) AutoInfo {
	a := readAuto(dir)
	if a == nil {
		return AutoInfo{}
	}
	d.mu.Lock()
	c := d.checks[project]
	d.mu.Unlock()
	return AutoInfo{true, a.Failed, a.Message, c.err, c.at}
}

// SetAuto liga ou desliga o deploy automático.
func (d *Deployer) SetAuto(ctx context.Context, project string, on bool, repo string) error {
	dir, _, body, err := d.open(ctx, project)
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(filepath.Join(dir, autoFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("não consegui desligar o deploy automático")
		}
		return nil
	}
	if !slices.ContainsFunc(groups(body), func(g Group) bool { return slices.Contains(g.Repos, repo) }) {
		return errors.New("essa imagem não faz parte do projeto")
	}
	if (Auto{Repo: repo}).save(dir) != nil {
		return errors.New("não consegui gravar na pasta do projeto")
	}
	return nil
}

// newest devolve a versão mais nova que current, ou o próprio current.
func (d *Deployer) newest(ctx context.Context, repos []string, current string) string {
	tags, err := d.tags(ctx, repos)
	if err != nil {
		return current
	}
	if n := newer(tags, current); n != "" {
		return n
	}
	return current
}

// AutoProjects lista os projetos com o deploy automático ligado.
func (d *Deployer) AutoProjects() (out []string) {
	list, _ := os.ReadDir(d.cfg.Dir)
	for _, e := range list {
		if dir, ok := d.dir(e.Name()); ok && readAuto(dir) != nil {
			out = append(out, e.Name())
		}
	}
	return out
}

// PrepareAuto devolve a publicação a fazer, ou nil se não há nada novo.
// Quem chama garante que nenhuma outra ação está em andamento.
func (d *Deployer) PrepareAuto(ctx context.Context, project string) (*Plan, error) {
	p, err := d.prepareAuto(ctx, project)
	c := check{at: time.Now().UTC().Truncate(time.Second)}
	if err != nil {
		c.err = err.Error()
	}
	d.mu.Lock()
	if d.checks[project].err != c.err && c.err != "" {
		log.Printf("deploy automático projeto=%q: %s", project, c.err)
	}
	d.checks[project] = c
	d.mu.Unlock()
	return p, err
}

func (d *Deployer) prepareAuto(ctx context.Context, project string) (*Plan, error) {
	dir, _, body, err := d.open(ctx, project)
	if err != nil {
		return nil, err
	}
	a := readAuto(dir)
	if a == nil {
		return nil, nil
	}
	all := groups(body)
	i := slices.IndexFunc(all, func(g Group) bool { return slices.Contains(g.Repos, a.Repo) })
	if i < 0 {
		return nil, errors.New("a imagem saiu do compose.yaml")
	}
	g := all[i]
	// Quem parou o projeto não espera que ele ligue sozinho.
	list, err := d.dk.Project(ctx, project)
	if err != nil {
		return nil, errors.New("o Docker não respondeu")
	}
	if !slices.ContainsFunc(list, func(c containerT) bool { return c.State == "running" || c.State == "restarting" }) {
		return nil, nil
	}
	tags, err := d.reg.tags(ctx, g.Repos)
	if err != nil {
		return nil, err
	}
	d.remember(g.Repos, tags)
	n := newer(tags, g.Tag)
	if n == "" || n == a.Seen {
		if n == "" && a.Seen != g.Tag {
			a.Seen = g.Tag
			return nil, a.save(dir)
		}
		return nil, nil
	}
	// Marca antes de tentar: se o painel cair no meio, ele não entra em ciclo.
	a.Seen = n
	if a.save(dir) != nil {
		return nil, errors.New("não consegui gravar na pasta do projeto")
	}
	return d.Prepare(ctx, project, g.Owner, g.Tag, n)
}

// noteAuto registra o resultado de uma publicação. Voltar uma versão à mão
// também marca a mais nova como vista, para ela não ser publicada de novo.
func (d *Deployer) noteAuto(ctx context.Context, p *Plan, ok bool, msg string) {
	a := readAuto(p.dir)
	if a == nil || !slices.Contains(p.group.Repos, a.Repo) {
		return
	}
	a.Seen = d.newest(ctx, p.group.Repos, p.to)
	a.Failed, a.Message = "", ""
	if !ok {
		a.Failed, a.Message = p.to, msg
	}
	if err := a.save(p.dir); err != nil {
		log.Printf("deploy automático projeto=%q: %v", p.project, err)
	}
}
