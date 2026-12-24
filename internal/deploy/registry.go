package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var semverRE = regexp.MustCompile(`^v?(\d{1,9})\.(\d{1,9})\.(\d{1,9})$`)

// Versão que o workflow do painel escreve: número da execução e commit.
var buildRE = regexp.MustCompile(`^build-(\d{1,9})-[0-9a-f]{7}$`)

var errNoImage = errors.New("a imagem ainda não existe no GitHub")

// registry lê a lista de versões publicadas no GitHub.
type registry struct {
	http      *http.Client
	base      string // https://ghcr.io
	configDir string // pasta do config.json do docker login
}

func (r *registry) getJSON(ctx context.Context, u string, auth string, v any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	res, err := r.http.Do(req)
	if err != nil {
		return nil, errors.New("o GitHub não respondeu")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == 404:
		return nil, errNoImage
	case res.StatusCode == 401 || res.StatusCode == 403:
		return nil, errors.New("sem acesso à imagem no GitHub; ela ainda não existe ou é privada e falta liberar a leitura")
	case res.StatusCode != 200:
		return nil, fmt.Errorf("o GitHub respondeu %d", res.StatusCode)
	}
	return res.Header, json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(v)
}

// login devolve a credencial gravada pelo docker login, ou nada para imagem pública.
func (r *registry) login() string {
	b, err := os.ReadFile(filepath.Join(r.configDir, "config.json"))
	if err != nil {
		return ""
	}
	var c struct {
		Auths map[string]struct{ Auth string }
	}
	if json.Unmarshal(b, &c) != nil || c.Auths[Registry].Auth == "" {
		return ""
	}
	return "Basic " + c.Auths[Registry].Auth
}

// raw devolve as versões na ordem em que foram criadas.
func (r *registry) raw(ctx context.Context, repo string) (out []string, err error) {
	path := strings.TrimPrefix(repo, Registry+"/")
	var t struct{ Token string }
	q := url.Values{"service": {Registry}, "scope": {"repository:" + path + ":pull"}}
	if _, err := r.getJSON(ctx, r.base+"/token?"+q.Encode(), r.login(), &t); err != nil {
		return nil, err
	}
	last := ""
	for range 20 {
		var page struct{ Tags []string }
		u := r.base + "/v2/" + path + "/tags/list?n=1000"
		if last != "" {
			u += "&last=" + url.QueryEscape(last)
		}
		h, err := r.getJSON(ctx, u, "Bearer "+t.Token, &page)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Tags...)
		if len(page.Tags) == 0 || !strings.Contains(h.Get("Link"), `rel="next"`) {
			break
		}
		last = page.Tags[len(page.Tags)-1]
	}
	return out, nil
}

// tags devolve as versões que existem em todas as imagens do grupo, da mais nova para a mais velha.
func (r *registry) tags(ctx context.Context, repos []string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var common []string
	for i, repo := range repos {
		t, err := r.raw(ctx, repo)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			common = t
			continue
		}
		common = slices.DeleteFunc(common, func(s string) bool { return !slices.Contains(t, s) })
	}
	return arrange(common), nil
}

// arrange põe na frente as versões numeradas. As outras só aparecem se não houver nenhuma delas.
func arrange(tags []string) []string {
	var sem, build, other []string
	for _, t := range tags {
		switch {
		case semverRE.MatchString(t):
			sem = append(sem, t)
		case buildRE.MatchString(t):
			build = append(build, t)
		case t != "latest" && !strings.HasPrefix(t, "sha256-") && !strings.Contains(t, "cache") && tagRE.MatchString(t):
			other = append(other, t)
		}
	}
	if len(sem)+len(build) == 0 {
		slices.Reverse(other)
		return other[:min(20, len(other))]
	}
	desc := func(a, b string) int { return compare(b, a) }
	slices.SortStableFunc(sem, desc)
	slices.SortStableFunc(build, desc)
	return append(sem[:min(15, len(sem))], build[:min(15, len(build))]...)
}

// kind separa as versões que podem ser comparadas entre si.
func kind(t string) *regexp.Regexp {
	for _, re := range []*regexp.Regexp{semverRE, buildRE} {
		if re.MatchString(t) {
			return re
		}
	}
	return nil
}

// compare só vale para duas versões do mesmo tipo.
func compare(a, b string) int {
	x, y := kind(a).FindStringSubmatch(a), kind(b).FindStringSubmatch(b)
	for i := 1; i < len(x); i++ {
		n, _ := strconv.Atoi(x[i])
		m, _ := strconv.Atoi(y[i])
		if n != m {
			return n - m
		}
	}
	return 0
}

// newer devolve a versão mais nova que a atual, do mesmo tipo que ela.
func newer(tags []string, current string) string {
	k := kind(current)
	if k == nil {
		if len(tags) == 0 || tags[0] == current {
			return ""
		}
		return tags[0]
	}
	for _, t := range tags {
		if kind(t) == k {
			if compare(t, current) > 0 {
				return t
			}
			return ""
		}
	}
	return ""
}
