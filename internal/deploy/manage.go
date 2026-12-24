package deploy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Kept é o que a tela mostra no lugar de um valor guardado. Recebido de volta,
// significa "não mudei este".
const Kept = "••••••"

// Task é uma mudança já conferida em um projeto criado pelo painel.
type Task struct {
	kind, project, first string
	run                  func(ctx context.Context) (msg, out string, err error)
}

// BeginTask registra a mudança antes de ela rodar.
func (d *Deployer) BeginTask(t *Task) Job {
	d.set(func(j *Job) {
		*j = Job{ID: j.ID + 1, Kind: t.kind, Project: t.project, State: "running", Message: t.first}
	})
	return d.Job()
}

// Do executa a mudança.
func (d *Deployer) Do(ctx context.Context, t *Task) {
	msg, out, err := t.run(ctx)
	state := "ok"
	if err != nil {
		state = "failed"
		log.Printf("%s projeto=%q falhou: %v", t.kind, t.project, err)
	}
	d.set(func(j *Job) { j.State, j.Message, j.Output = state, msg, lastLines(out, 25) })
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func usesEnv(body []byte) bool { return strings.Contains(string(body), "- path: "+envFile+"\n") }

// openCreated só aceita projetos que nasceram no painel.
func (d *Deployer) openCreated(ctx context.Context, project string) (dir string, body []byte, err error) {
	dir, _, body, err = d.open(ctx, project)
	if err == nil && !exists(filepath.Join(dir, metaFile)) {
		err = errors.New("este projeto não foi criado pelo painel")
	}
	return dir, body, err
}

// envNames lista só os nomes. Os valores não saem da máquina.
func envNames(dir string) []string {
	names := []string{}
	b, _ := os.ReadFile(filepath.Join(dir, envFile))
	for _, l := range strings.Split(string(b), "\n") {
		if k, _, ok := strings.Cut(l, "="); ok && envKeyRE.MatchString(k) {
			names = append(names, k)
		}
	}
	return names
}

// mergeEnv troca cada valor marcado com Kept pelo que já estava guardado.
func mergeEnv(old, text string) (string, error) {
	text, err := cleanEnv(text)
	if err != nil {
		return "", err
	}
	saved := map[string]string{}
	for _, l := range strings.Split(old, "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			saved[strings.TrimSpace(k)] = v
		}
	}
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		if strings.Contains(v, "•••") {
			if v, ok = saved[k]; !ok || !strings.HasSuffix(l, "="+Kept) {
				return "", fmt.Errorf("escreva o valor de %s por extenso", k)
			}
		}
		b.WriteString(k + "=" + v + "\n")
	}
	return b.String(), nil
}

// PrepareEnv confere as variáveis novas.
func (d *Deployer) PrepareEnv(ctx context.Context, project, text string) (*Task, error) {
	dir, body, err := d.openCreated(ctx, project)
	if err != nil {
		return nil, err
	}
	if !usesEnv(body) {
		return nil, errors.New("o compose.yaml deste projeto não usa o " + envFile)
	}
	path := filepath.Join(dir, envFile)
	old, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("não consegui ler as variáveis atuais")
	}
	next, err := mergeEnv(string(old), text)
	if err != nil {
		return nil, err
	}
	if next == string(old) {
		return nil, errors.New("nada mudou nas variáveis")
	}
	return &Task{"env", project, "Aplicando as variáveis", func(ctx context.Context) (string, string, error) {
		return d.setEnv(ctx, dir, project, path, old, []byte(next))
	}}, nil
}

func (d *Deployer) setEnv(ctx context.Context, dir, project, path string, old, next []byte) (msg, out string, err error) {
	up := func() (string, error) {
		c, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		return d.cfg.Run(c, dir, project, "compose", "up", "-d", "--wait", "--wait-timeout", "120")
	}
	if err := os.WriteFile(path, next, 0o660); err != nil {
		os.WriteFile(path, old, 0o660)
		return "Não consegui gravar as variáveis. Nada mudou.", "", err
	}
	before, _ := d.fallen(ctx, project)
	if out, err = up(); err == nil {
		err = d.stays(ctx, project, before)
	}
	if err == nil {
		return "Variáveis aplicadas.", "", nil
	}
	out += "\n" + d.failedLogs(ctx, project)
	d.set(func(j *Job) { j.Message = "O projeto não subiu. Voltando as variáveis" })
	if werr := os.WriteFile(path, old, 0o660); werr != nil {
		return "O projeto não subiu e não consegui restaurar as variáveis.", out, errors.Join(err, werr)
	}
	if o, rerr := up(); rerr != nil {
		return "O projeto não subiu, nem com as variáveis anteriores.", out + "\n" + o, errors.Join(err, rerr)
	}
	return "O projeto não subiu com as variáveis novas. As anteriores voltaram.", out, err
}

// PrepareRemove confere a remoção. Com data, o volume de dados também é apagado.
func (d *Deployer) PrepareRemove(ctx context.Context, project string, data bool) (*Task, error) {
	dir, body, err := d.openCreated(ctx, project)
	if err != nil {
		return nil, err
	}
	return &Task{"remove", project, "Removendo " + project, func(ctx context.Context) (string, string, error) {
		return d.remove(ctx, dir, project, body, data)
	}}, nil
}

func (d *Deployer) remove(ctx context.Context, dir, project string, body []byte, data bool) (msg, out string, err error) {
	// Só apaga o site que o painel criou: outro arquivo pode ter o mesmo nome.
	path := d.sitePath(project)
	site, rerr := os.ReadFile(path)
	sited := rerr == nil && strings.HasPrefix(string(site), siteHeader(project))
	restore := func() {
		if sited {
			if e := os.WriteFile(path, site, 0o644); e != nil {
				log.Printf("remove projeto=%q: não restaurei o site: %v", project, e)
			} else if _, e := d.caddy(ctx, "reload"); e != nil {
				log.Printf("remove projeto=%q: o Caddy não recarregou: %v", project, e)
			}
		}
	}
	if sited {
		if err := os.Remove(path); err != nil {
			return "Não consegui desligar o domínio. Nada mudou.", "", err
		}
		if out, err = d.caddy(ctx, "reload"); err != nil {
			restore()
			return "O Caddy não desligou o domínio. Nada mudou.", out, err
		}
	}
	args := []string{"compose", "down"}
	if data {
		args = append(args, "--volumes")
	}
	c, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if out, err = d.cfg.Run(c, dir, project, args...); err != nil {
		restore()
		return "Não consegui remover os containers. Os arquivos continuam em " + dir + ".", out, err
	}
	for _, g := range groups(body) {
		for _, repo := range g.Repos {
			list, _ := d.dk.Images(c, repo)
			for _, im := range list {
				for _, t := range im.RepoTags {
					if strings.HasPrefix(t, repo+":") {
						d.dk.RemoveImage(c, t) // sem força: a que outro container usa fica
					}
				}
			}
		}
	}
	for _, f := range []string{"compose.yaml", envFile, historyFile, metaFile} {
		if e := os.Remove(filepath.Join(dir, f)); e != nil && !errors.Is(e, os.ErrNotExist) {
			return project + " saiu do ar, mas não consegui apagar os arquivos em " + dir + ".", "", e
		}
	}
	msg = project + " foi removido."
	if !data && strings.Contains(string(body), "\nvolumes:\n") {
		msg += " Os dados continuam guardados."
	}
	// Não apaga à força: pode haver arquivos seus.
	if os.Remove(dir) != nil {
		msg += " A pasta " + dir + " tem outros arquivos e ficou."
	}
	return msg, "", nil
}
