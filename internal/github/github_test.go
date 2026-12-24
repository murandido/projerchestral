package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseName(t *testing.T) {
	for in, want := range map[string]string{
		"eu/app": "eu/app", " https://github.com/eu/app.git ": "eu/app", "github.com/eu/app/tree/main/x": "eu/app",
		"eu": "", "eu/..": "", "eu/a b": "", "../x": "", "https://evil.com/eu/app?x": "",
	} {
		if got, err := ParseName(in); got != want && !(want == "" && err != nil) {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

func TestSave(t *testing.T) {
	scopes := "read:packages"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.Header.Get("Authorization"), "vencido") {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("X-OAuth-Scopes", scopes)
		w.Write([]byte(`{"login":"eu"}`))
	}))
	defer s.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"auths":{"outro.io":{"auth":"x"}}}`), 0o600)
	c, ctx := New(s.URL, dir), context.Background()
	for _, bad := range []string{"", "senha", "ghp_vencido", "ghp_a\nb"} {
		if _, err := c.Save(ctx, bad); err == nil || strings.Contains(err.Error(), "vencido") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	scopes = "read:packages, repo"
	if a, err := c.Save(ctx, "ghp_forte"); err == nil || a.Images {
		t.Error("token que escreve no repositório não pode ser guardado")
	}
	scopes = "read:packages"
	if a, err := c.Save(ctx, "ghp_ok"); err != nil || !a.Images || a.Repos {
		t.Errorf("%+v %v", a, err)
	}
	if a, err := c.Save(ctx, "github_pat_ok"); err != nil || !a.Images || !a.Repos {
		t.Errorf("%+v %v", a, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if !strings.Contains(string(b), "outro.io") {
		t.Error("apagou outro login")
	}
	for _, f := range []string{"config.json", tokenFile} {
		if i, err := os.Stat(filepath.Join(dir, f)); err != nil || i.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, i, err)
		}
	}
}

func TestTokens(t *testing.T) {
	calls, code, until := 0, 200, "2027-03-12 14:00:00 UTC"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("X-OAuth-Scopes", "read:packages")
		if until != "" {
			w.Header().Set("GitHub-Authentication-Token-Expiration", until)
		}
		w.WriteHeader(code)
		w.Write([]byte(`{"login":"eu"}`))
	}))
	defer s.Close()
	c, ctx := New(s.URL, t.TempDir()), context.Background()
	if got := c.Tokens(ctx); got != (Tokens{}) || calls != 0 {
		t.Errorf("sem token não há o que perguntar: %+v", got)
	}
	for _, v := range []string{"github_pat_a", "ghp_a"} {
		if _, err := c.Save(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	want := Token{On: true, Checked: true, Until: time.Date(2027, 3, 12, 14, 0, 0, 0, time.UTC)}
	calls = 0
	for range 2 {
		if got := c.Tokens(ctx); got != (Tokens{want, want}) {
			t.Errorf("%+v", got)
		}
	}
	if calls != 2 {
		t.Errorf("deveria guardar a resposta: %d consultas", calls)
	}
	again := func() Token { c.seen[0].next = time.Time{}; return c.Tokens(ctx).Repos }
	if code = 500; again() != want {
		t.Error("uma falha passageira apagou a data")
	}
	if code = 401; !again().Expired {
		t.Error("não percebeu o token vencido")
	}
	if code, until = 200, "2027-03-12 11:00:00 -0300"; again() != want {
		t.Error("não entendeu a data com fuso")
	}
	if until = ""; again() != (Token{On: true, Checked: true}) {
		t.Error("token sem validade")
	}
}
