// Package github lê repositórios. Ele nunca escreve nada no GitHub.
package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const tokenFile = "github-token"

var repoRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)

// ErrMissing é devolvido para repositório ou arquivo que não existe ou não está liberado.
var ErrMissing = errors.New("não encontrei no GitHub; se o repositório for privado, libere a leitura em Acesso ao GitHub")

var errToken = errors.New("o token do GitHub não vale mais; crie outro em Acesso ao GitHub")

// Client fala com a API do GitHub.
type Client struct {
	http *http.Client
	base string
	dir  string // onde ficam o token e o config.json do Docker

	mu   sync.Mutex
	seen [2]seen // validade dos tokens: repositórios e imagens
}

// New cria um cliente. Sem token ele só enxerga repositórios públicos.
func New(base, dir string) *Client {
	if base == "" {
		base = "https://api.github.com"
	}
	return &Client{http: &http.Client{Timeout: 10 * time.Second}, base: base, dir: dir}
}

// Repo é um repositório.
type Repo struct {
	Name    string `json:"full_name"`
	Private bool   `json:"private"`
	Branch  string `json:"default_branch"`
}

// Access diz quais tokens estão guardados. Os valores não saem da máquina.
type Access struct {
	Repos  bool `json:"repos"`
	Images bool `json:"images"`
}

// ParseName aceita dono/repo ou o endereço da página.
func ParseName(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "github.com/")
	if p := strings.SplitN(s, "/", 3); len(p) > 2 {
		s = p[0] + "/" + p[1]
	}
	s = strings.TrimSuffix(s, ".git")
	if !repoRE.MatchString(s) || strings.HasSuffix(s, "/.") || strings.HasSuffix(s, "/..") {
		return "", errors.New("informe o repositório como dono/nome")
	}
	return s, nil
}

func (c *Client) token() string {
	b, _ := os.ReadFile(filepath.Join(c.dir, tokenFile))
	return strings.TrimSpace(string(b))
}

func (c *Client) get(ctx context.Context, path, token string, v any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "projerchestral")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, errors.New("o GitHub não respondeu")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
	case 401:
		return nil, errToken
	case 404, 409: // 409 é repositório vazio
		return nil, ErrMissing
	case 403, 429:
		if res.Header.Get("X-Ratelimit-Remaining") == "0" || res.StatusCode == 429 {
			return nil, errors.New("o GitHub limitou as consultas por alguns minutos; com um token o limite é bem maior")
		}
		return nil, errors.New("o token do GitHub não tem permissão para ler isso")
	default:
		return nil, fmt.Errorf("o GitHub respondeu %d", res.StatusCode)
	}
	return res.Header, json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(v)
}

// Repos lista os repositórios liberados no token, do mais recente para o mais antigo.
func (c *Client) Repos(ctx context.Context) ([]Repo, error) {
	out := []Repo{}
	if c.token() == "" {
		return out, nil
	}
	_, err := c.get(ctx, "/user/repos?per_page=100&sort=pushed", c.token(), &out)
	return out, err
}

// Repo lê os dados de um repositório.
func (c *Client) Repo(ctx context.Context, name string) (r Repo, err error) {
	_, err = c.get(ctx, "/repos/"+name, c.token(), &r)
	return r, err
}

// Files lista os caminhos de todos os arquivos.
func (c *Client) Files(ctx context.Context, repo, ref string) ([]string, error) {
	var t struct{ Tree []struct{ Path, Type string } }
	if _, err := c.get(ctx, "/repos/"+repo+"/git/trees/"+url.PathEscape(ref)+"?recursive=1", c.token(), &t); err != nil {
		return nil, err
	}
	var out []string
	for _, f := range t.Tree {
		if f.Type == "blob" {
			out = append(out, f.Path)
		}
	}
	return out, nil
}

// File lê um arquivo. O sha muda sempre que o conteúdo muda.
func (c *Client) File(ctx context.Context, repo, ref, path string) (body []byte, sha string, err error) {
	var f struct{ Content, SHA string }
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	if _, err := c.get(ctx, "/repos/"+repo+"/contents/"+strings.Join(parts, "/")+"?ref="+url.QueryEscape(ref), c.token(), &f); err != nil {
		return nil, "", err
	}
	body, err = base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	return body, f.SHA, err
}

// Access diz o que já está liberado.
func (c *Client) Access() Access {
	auths, _ := c.dockerConfig()["auths"].(map[string]any)
	_, images := auths["ghcr.io"]
	return Access{c.token() != "", images}
}

func (c *Client) dockerConfig() map[string]any {
	m := map[string]any{}
	if b, err := os.ReadFile(filepath.Join(c.dir, "config.json")); err == nil {
		json.Unmarshal(b, &m)
	}
	return m
}

// Save confere o token no GitHub e guarda. O começo dele diz para que serve:
// o fine-grained lê repositórios, e o clássico é o único que baixa imagens.
func (c *Client) Save(ctx context.Context, token string) (Access, error) {
	token = strings.TrimSpace(token)
	fine := strings.HasPrefix(token, "github_pat_")
	if !fine && !strings.HasPrefix(token, "ghp_") || strings.ContainsAny(token, " \r\n\t") {
		return c.Access(), errors.New("isso não parece um token do GitHub; ele começa com github_pat_ ou ghp_")
	}
	var u struct{ Login string }
	h, err := c.get(ctx, "/user", token, &u)
	if err != nil {
		return c.Access(), errors.New("o GitHub não aceitou esse token")
	}
	if fine {
		if err := write(filepath.Join(c.dir, tokenFile), []byte(token+"\n")); err != nil {
			return c.Access(), errors.New("não consegui guardar o token")
		}
		return c.Access(), nil
	}
	// Quem invade o painel leva o token junto. Por isso só entra o que lê imagens.
	if s := strings.TrimSpace(h.Get("X-Oauth-Scopes")); s != "read:packages" {
		return c.Access(), errors.New("esse token precisa ter só a permissão read:packages, e nenhuma outra")
	}
	cfg := c.dockerConfig()
	auths, _ := cfg["auths"].(map[string]any)
	if auths == nil {
		auths = map[string]any{}
	}
	auths["ghcr.io"] = map[string]string{"auth": base64.StdEncoding.EncodeToString([]byte(u.Login + ":" + token))}
	cfg["auths"] = auths
	b, _ := json.MarshalIndent(cfg, "", "\t")
	if err := write(filepath.Join(c.dir, "config.json"), b); err != nil {
		return c.Access(), errors.New("não consegui guardar o token")
	}
	return c.Access(), nil
}

// write troca o arquivo de uma vez, legível só pelo painel.
func write(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b) // CreateTemp já usa 0600
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
