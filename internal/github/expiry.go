package github

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Token é o que a tela mostra de um token guardado. O valor não sai da máquina.
type Token struct {
	On      bool      `json:"on"`
	Checked bool      `json:"checked"`        // o GitHub respondeu sobre ele
	Expired bool      `json:"expired"`        // o GitHub não aceita mais
	Until   time.Time `json:"until,omitzero"` // vazio, com checked, é token sem validade
}

// Tokens são os dois que o painel guarda.
type Tokens struct {
	Repos  Token `json:"repos"`
	Images Token `json:"images"`
}

type seen struct {
	token string
	info  Token
	next  time.Time // antes disso vale a resposta guardada
}

// until lê a validade que o GitHub manda em toda resposta a um token com prazo.
func until(h http.Header) time.Time {
	v := h.Get("GitHub-Authentication-Token-Expiration")
	for _, f := range []string{"2006-01-02 15:04:05 UTC", "2006-01-02 15:04:05 -0700"} {
		if t, err := time.Parse(f, v); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func (c *Client) imageToken() string {
	auths, _ := c.dockerConfig()["auths"].(map[string]any)
	entry, _ := auths["ghcr.io"].(map[string]any)
	auth, _ := entry["auth"].(string)
	b, _ := base64.StdEncoding.DecodeString(auth)
	_, token, _ := strings.Cut(string(b), ":")
	return strings.TrimSpace(token)
}

// Tokens diz até quando vale cada token. Pergunta ao GitHub no máximo a cada 6 horas.
func (c *Client) Tokens(ctx context.Context) Tokens {
	a := c.Access()
	return Tokens{c.look(ctx, 0, a.Repos, c.token()), c.look(ctx, 1, a.Images, c.imageToken())}
}

func (c *Client) look(ctx context.Context, i int, on bool, token string) Token {
	if !on || token == "" {
		return Token{On: on}
	}
	c.mu.Lock()
	old := c.seen[i]
	c.mu.Unlock()
	if old.token == token && time.Now().Before(old.next) {
		return old.info
	}
	var u struct{ Login string }
	h, err := c.get(ctx, "/user", token, &u)
	s := seen{token, Token{On: true, Checked: true}, time.Now().Add(6 * time.Hour)}
	switch {
	case errors.Is(err, errToken):
		s.info.Expired = true
	case err != nil:
		// Uma falha passageira não apaga a data que já se sabia.
		if s.info = (Token{On: true}); old.token == token {
			s.info = old.info
		}
		s.next = time.Now().Add(5 * time.Minute)
	default:
		s.info.Until = until(h)
	}
	c.mu.Lock()
	c.seen[i] = s
	c.mu.Unlock()
	return s.info
}
