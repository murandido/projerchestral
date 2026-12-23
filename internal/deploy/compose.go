// Package deploy troca a versão das imagens de um projeto e volta atrás se a nova não subir.
package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Registry é o único registro em que o painel publica versões.
const Registry = "ghcr.io"

var (
	nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	tagRE  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	// Linha "image:" com versão escrita por extenso. Digest e variável ficam de fora.
	imageRE = regexp.MustCompile(`(?m)^(\s*(?:-\s+)?image:\s*["']?)(ghcr\.io/[a-z0-9._-]+)((?:/[a-z0-9._-]+)+):([A-Za-z0-9_][A-Za-z0-9_.-]*)(["']?[ \t]*(?:#.*)?\r?)$`)
	files   = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}
)

// Group são as imagens do mesmo dono com a mesma versão. Elas mudam juntas.
type Group struct {
	Owner string   `json:"owner"` // ghcr.io/dono
	Tag   string   `json:"tag"`
	Repos []string `json:"repos"` // ghcr.io/dono/app
}

// dir devolve a pasta do projeto, só se ele for gerenciado pelo painel.
func (d *Deployer) dir(project string) (string, bool) {
	if d.cfg.Dir == "" || !nameRE.MatchString(project) {
		return "", false
	}
	p := filepath.Join(d.cfg.Dir, project)
	info, err := os.Lstat(p)
	return p, err == nil && info.IsDir()
}

func readCompose(dir string) (path string, body []byte, err error) {
	for _, f := range files {
		path = filepath.Join(dir, f)
		if body, err = os.ReadFile(path); !errors.Is(err, os.ErrNotExist) {
			return path, body, err
		}
	}
	return "", nil, errors.New("a pasta do projeto não tem compose.yaml")
}

func groups(body []byte) (out []Group) {
	for _, m := range imageRE.FindAllSubmatch(body, -1) {
		owner, repo, tag := string(m[2]), string(m[2])+string(m[3]), string(m[4])
		i := slices.IndexFunc(out, func(g Group) bool { return g.Owner == owner && g.Tag == tag })
		if i < 0 {
			out = append(out, Group{Owner: owner, Tag: tag})
			i = len(out) - 1
		}
		if !slices.Contains(out[i].Repos, repo) {
			out[i].Repos = append(out[i].Repos, repo)
		}
	}
	return out
}

// retag troca só a versão, e preserva comentários e o resto do arquivo.
func retag(body []byte, g Group, to string) []byte {
	return imageRE.ReplaceAllFunc(body, func(line []byte) []byte {
		m := imageRE.FindSubmatch(line)
		if string(m[2]) != g.Owner || string(m[4]) != g.Tag {
			return line
		}
		return []byte(string(m[1]) + string(m[2]) + string(m[3]) + ":" + to + string(m[5]))
	})
}

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(l[max(0, len(l)-n):], "\n")
}
