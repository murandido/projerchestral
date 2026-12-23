package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func creator(t *testing.T) *env {
	e := setup(t, "")
	e.cfg.Sites, e.cfg.TailscaleIP, e.cfg.Host = t.TempDir(), "100.64.0.1", "vps.t.ts.net"
	e.cfg.Caddy, e.cfg.ProxyNetwork = "caddy-1", "web"
	e.cfg.Dial = func(context.Context, string, int) error { return nil }
	e.cfg.Lookup = func(_ context.Context, d string) error {
		if strings.HasPrefix(d, "sem-dns") {
			return errors.New("não existe")
		}
		return nil
	}
	e.cfg.Run = func(_ context.Context, _, _ string, a ...string) (string, error) {
		c := strings.Join(a, " ")
		e.calls = append(e.calls, c)
		if e.fail != nil && e.fail(c) {
			return "deu ruim", errors.New("exit 1")
		}
		return "", nil
	}
	return e
}

func form() NewProject {
	return NewProject{Name: "notas", Image: "ghcr.io/eu/notas", Tag: "1.0.0", Access: Public, Domain: "notas.exemplo.com", Port: 8000, Data: "/data", Memory: 256, Env: "# nota\nSENHA=a$b'c d#e\n\n"}
}

func (e *env) create(t *testing.T, in NewProject) Job {
	c, err := e.PrepareCreate(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	e.BeginCreate(c)
	e.Create(context.Background(), c)
	return e.Job()
}

func read(t *testing.T, p ...string) string {
	b, err := os.ReadFile(filepath.Join(p...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreatePublic(t *testing.T) {
	e := creator(t)
	if j := e.create(t, form()); j.State != "ok" || j.URL != "https://notas.exemplo.com" {
		t.Fatalf("%+v", j)
	}
	body := read(t, e.dir, "notas", "compose.yaml")
	for _, want := range []string{"image: ghcr.io/eu/notas:1.0.0", "mem_limit: 256m", "networks: [default, proxy]", "name: web", `"dados:/data"`, "format: raw"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q em\n%s", want, body)
		}
	}
	if strings.Contains(body, "ports:") || strings.Contains(body, "SENHA") {
		t.Errorf("projeto público não abre porta, e segredo não vai para o compose:\n%s", body)
	}
	if got := read(t, e.dir, "notas", envFile); got != "SENHA=a$b'c d#e\n" {
		t.Errorf("%q", got)
	}
	if got := read(t, e.cfg.Sites, "notas.caddy"); !strings.Contains(got, "notas.exemplo.com {") || !strings.Contains(got, "reverse_proxy notas-app-1:8000") {
		t.Error(got)
	}
	if n := len(e.calls); !strings.Contains(e.calls[n-2], "caddy validate") || !strings.Contains(e.calls[n-1], "caddy reload") {
		t.Errorf("%v", e.calls)
	}
	if g := groups([]byte(body)); len(g) != 1 || g[0].Tag != "1.0.0" {
		t.Errorf("o projeto criado precisa poder ser publicado: %+v", g)
	}
}

func TestCreatePrivate(t *testing.T) {
	e := creator(t)
	in := form()
	in.Access, in.Domain = Private, ""
	if j := e.create(t, in); j.State != "ok" || j.URL != "http://vps.t.ts.net:9001" {
		t.Fatalf("%+v", j)
	}
	// A porta abre só no endereço do Tailscale, nunca em todos.
	if body := read(t, e.dir, "notas", "compose.yaml"); !strings.Contains(body, `"100.64.0.1:9001:8000"`) || strings.Contains(body, "proxy") {
		t.Fatal(body)
	}
	in.Name = "outro"
	if j := e.create(t, in); j.URL != "http://vps.t.ts.net:9002" {
		t.Fatalf("repetiu a porta: %+v", j)
	}
}

func TestCreateFailureLeavesNothing(t *testing.T) {
	for _, step := range []string{"config", "pull", "up", "porta", "validate", "reload"} {
		e := creator(t)
		e.fail = func(c string) bool { return strings.Contains(c, step) }
		e.cfg.Dial = func(context.Context, string, int) error {
			if step == "porta" {
				return errors.New("recusou")
			}
			return nil
		}
		if j := e.create(t, form()); j.State != "failed" || !strings.Contains(j.Message, "Nada ficou para trás") {
			t.Errorf("%s: %+v", step, j)
		}
		left, _ := os.ReadDir(e.cfg.Sites)
		if _, err := os.Stat(filepath.Join(e.dir, "notas")); err == nil || len(left) > 0 {
			t.Errorf("%s: deixou arquivo", step)
		}
		all := strings.Join(e.calls, "\n")
		if step == "validate" && strings.Count(all, "caddy validate") != 1 {
			t.Errorf("%s: %s", step, all)
		}
		if down := strings.Contains(all, "compose down --volumes"); down != (step != "config" && step != "pull") {
			t.Errorf("%s: down=%v", step, down)
		}
	}
}

func TestCreateCrashIsFailure(t *testing.T) {
	e := creator(t)
	e.crash = "notas"
	in := form()
	in.Access = Hidden
	if j := e.create(t, in); j.State != "failed" || !strings.Contains(j.Message, "não ficou ligado") || j.URL != "" {
		t.Fatalf("%+v", j)
	}
}

// Um volume que já existia pode ter dados de um projeto antigo.
func TestCreateFailureKeepsOldVolume(t *testing.T) {
	e := creator(t)
	e.fail = func(c string) bool { return strings.Contains(c, "up") }
	in := form()
	in.Name = "antigo"
	e.create(t, in)
	if all := strings.Join(e.calls, "\n"); !strings.Contains(all, "compose down") || strings.Contains(all, "--volumes") {
		t.Fatal(all)
	}
}

func TestPrepareCreateRefuses(t *testing.T) {
	e := creator(t)
	for name, mod := range map[string]func(*NewProject){
		"nome com caminho":       func(p *NewProject) { p.Name = "../x" },
		"pasta que já existe":    func(p *NewProject) { p.Name = "loja" },
		"imagem de fora":         func(p *NewProject) { p.Image = "evil.com/a/b" },
		"imagem com quebra":      func(p *NewProject) { p.Image = "ghcr.io/eu/a\nprivileged: true" },
		"versão com quebra":      func(p *NewProject) { p.Tag = "1\n" },
		"domínio injetado":       func(p *NewProject) { p.Domain = "a.com {\n respond ok\n}\nb.com" },
		"domínio sem DNS":        func(p *NewProject) { p.Domain = "sem-dns.exemplo.com" },
		"dados na raiz":          func(p *NewProject) { p.Data = "/" },
		"dados com volta":        func(p *NewProject) { p.Data = "/data/../etc" },
		"dados com opção":        func(p *NewProject) { p.Data = "/data:ro" },
		"porta zero":             func(p *NewProject) { p.Port = 0 },
		"memória sem limite":     func(p *NewProject) { p.Memory = 0 },
		"acesso desconhecido":    func(p *NewProject) { p.Access = "x" },
		"variável fora do molde": func(p *NewProject) { p.Env = "segredo-solto" },
	} {
		in := form()
		mod(&in)
		if _, err := e.PrepareCreate(context.Background(), in); err == nil {
			t.Errorf("%s: aceitou", name)
		} else if strings.Contains(err.Error(), "segredo") {
			t.Errorf("%s: repetiu o valor", name)
		}
	}
}
