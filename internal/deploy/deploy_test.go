package deploy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/murandido/projerchestral/internal/docker"
)

const sample = `services:
  api:
    image: ghcr.io/eu/loja-api:1.4.2 # principal
  web:
    image: "ghcr.io/eu/loja-web:1.4.2"
  outro:
    image: ghcr.io/eu/loja-fila:0.9.0
  db:
    image: postgres:16-alpine
  var:
    image: ghcr.io/eu/x:${TAG}
  fixo:
    image: ghcr.io/eu/y@sha256:abc
  # image: ghcr.io/eu/comentado:1.4.2
`

func TestRetag(t *testing.T) {
	g := groups([]byte(sample))
	want := []Group{{"ghcr.io/eu", "1.4.2", []string{"ghcr.io/eu/loja-api", "ghcr.io/eu/loja-web"}}, {"ghcr.io/eu", "0.9.0", []string{"ghcr.io/eu/loja-fila"}}}
	if !reflect.DeepEqual(g, want) {
		t.Fatalf("%+v", g)
	}
	exp := strings.NewReplacer("loja-api:1.4.2", "loja-api:1.5.0", "loja-web:1.4.2", "loja-web:1.5.0").Replace(sample)
	if got := string(retag([]byte(sample), g[0], "1.5.0")); got != exp {
		t.Fatalf("mudou além da versão:\n%s", got)
	}
}

func TestArrange(t *testing.T) {
	if got := arrange([]string{"1.9.0", "latest", "1.10.0", "1.10", "1.2.0", "sha256-abc", "1.10.0-amd64"}); !reflect.DeepEqual(got, []string{"1.10.0", "1.9.0", "1.2.0"}) {
		t.Fatal(got)
	}
	if got := arrange([]string{"a1b2c3", "buildcache", "d4e5f6", "latest"}); !reflect.DeepEqual(got, []string{"d4e5f6", "a1b2c3"}) {
		t.Fatal(got)
	}
	if newer([]string{"1.4.0"}, "1.5.0") != "" || newer([]string{"1.6.0"}, "1.5.0") != "1.6.0" || newer(nil, "1") != "" {
		t.Fatal("newer")
	}
}

type env struct {
	*Deployer
	dir     string
	calls   []string
	fail    func(call string) bool
	removed []string
	crash   string // projeto que cai depois de subir
}

func setup(t *testing.T, workdir string) *env {
	e := &env{dir: t.TempDir()}
	app := filepath.Join(e.dir, "loja")
	os.Mkdir(app, 0o755)
	os.WriteFile(filepath.Join(app, "compose.yaml"), []byte(sample), 0o644)
	if workdir == "" {
		workdir = app
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, r *http.Request) {
		if e.crash != "" && strings.Contains(strings.Join(e.calls, "\n"), "up ") {
			fmt.Fprintf(w, `[{"Id":"novo","Names":["/x"],"State":"restarting","Status":"Restarting (1)","Labels":{"com.docker.compose.project":%q}}]`, e.crash)
			return
		}
		fmt.Fprintf(w, `[{"Id":"a","Names":["/loja-api-1"],"State":"running","Status":"Up","Labels":{"com.docker.compose.project":"loja","com.docker.compose.project.working_dir":%q}}]`, workdir)
	})
	mux.HandleFunc("GET /images/json", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "loja-api") {
			fmt.Fprint(w, "[]")
			return
		}
		fmt.Fprint(w, `[{"Id":"i5","RepoTags":["ghcr.io/eu/loja-api:1.5.0"],"Size":9},{"Id":"i4","RepoTags":["ghcr.io/eu/loja-api:1.4.2"],"Size":9},
{"Id":"i3","RepoTags":["ghcr.io/eu/loja-api:1.3.0"],"Size":5000000},{"Id":"i2","RepoTags":[],"Size":3000000},{"Id":"i1","RepoTags":["ghcr.io/eu/loja-api:1.1.0","outra:1"],"Size":9}]`)
	})
	mux.HandleFunc("GET /volumes", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"Volumes":[{"Name":"antigo_dados"}]}`) })
	mux.HandleFunc("DELETE /images/{name...}", func(w http.ResponseWriter, r *http.Request) {
		e.removed = append(e.removed, r.PathValue("name"))
		fmt.Fprint(w, "[]")
	})
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: mux}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })

	e.Deployer = New(Config{Dir: e.dir, Settle: time.Nanosecond, Run: func(_ context.Context, dir, project string, a ...string) (string, error) {
		body, _ := os.ReadFile(filepath.Join(dir, "compose.yaml"))
		c := a[0]
		if c == "compose" {
			c = "up " + groups(body)[0].Tag
			if a[1] == "config" {
				c = "config"
			}
		} else {
			c = "pull " + a[1]
		}
		e.calls = append(e.calls, c)
		if e.fail != nil && e.fail(c) {
			return "deu ruim", errors.New("exit 1")
		}
		return "", nil
	}}, docker.New(sock))
	return e
}

func (e *env) publish(t *testing.T, from, to string) Job {
	p, err := e.Prepare(context.Background(), "loja", "ghcr.io/eu", from, to)
	if err != nil {
		t.Fatal(err)
	}
	e.Begin(p)
	e.Publish(context.Background(), p)
	return e.Job()
}

func (e *env) current() string {
	b, _ := os.ReadFile(filepath.Join(e.dir, "loja", "compose.yaml"))
	return string(b)
}

func TestPublish(t *testing.T) {
	e := setup(t, "")
	if j := e.publish(t, "1.4.2", "1.5.0"); j.State != "ok" || !strings.Contains(j.Message, "2 imagens antigas apagadas, até 8 MB") {
		t.Fatalf("%+v", j)
	}
	if got := strings.Join(e.calls, ","); got != "config,pull ghcr.io/eu/loja-api:1.5.0,pull ghcr.io/eu/loja-web:1.5.0,up 1.5.0" {
		t.Fatal(got)
	}
	// Ficam a atual, a anterior e a que tem outro nome.
	if got := strings.Join(e.removed, ","); got != "ghcr.io/eu/loja-api:1.3.0,i2" {
		t.Fatal(got)
	}
	h := readHistory(filepath.Join(e.dir, "loja"))
	if p := previous(h, Group{Owner: "ghcr.io/eu", Tag: "1.5.0"}); p != "1.4.2" {
		t.Fatalf("anterior: %q", p)
	}
}

func TestPullFailureChangesNothing(t *testing.T) {
	e := setup(t, "")
	e.fail = func(c string) bool { return strings.Contains(c, "loja-web") }
	if j := e.publish(t, "1.4.2", "1.5.0"); j.State != "failed" || !strings.Contains(j.Message, "Nada mudou") {
		t.Fatalf("%+v", j)
	}
	if e.current() != sample || strings.Contains(strings.Join(e.calls, ","), "up") {
		t.Fatal("mexeu no projeto sem ter a imagem")
	}
}

func TestInvalidFilesChangeNothing(t *testing.T) {
	e := setup(t, "")
	e.fail = func(c string) bool { return c == "config" }
	if j := e.publish(t, "1.4.2", "1.5.0"); j.State != "failed" || len(e.calls) != 1 || e.current() != sample {
		t.Fatalf("%+v %v", j, e.calls)
	}
}

func TestBadVersionRollsBack(t *testing.T) {
	e := setup(t, "")
	e.fail = func(c string) bool { return c == "up 1.5.0" }
	if j := e.publish(t, "1.4.2", "1.5.0"); j.State != "failed" || !strings.Contains(j.Message, "A 1.4.2 voltou ao ar") {
		t.Fatalf("%+v", j)
	}
	if e.current() != sample || e.calls[len(e.calls)-1] != "up 1.4.2" {
		t.Fatalf("não voltou: %v", e.calls)
	}
	if len(e.removed) != 0 || len(readHistory(filepath.Join(e.dir, "loja"))) != 0 {
		t.Fatal("falha não pode apagar imagem nem entrar no histórico")
	}
}

func TestCrashAfterStartRollsBack(t *testing.T) {
	e := setup(t, "")
	e.crash = "loja"
	if j := e.publish(t, "1.4.2", "1.5.0"); j.State != "failed" || !strings.Contains(j.Message, "voltou ao ar") {
		t.Fatalf("%+v", j)
	}
	if b, _ := os.ReadFile(filepath.Join(e.dir, "loja", "compose.yaml")); string(b) != sample {
		t.Fatal("não restaurou o arquivo")
	}
}

func TestPrepareRefuses(t *testing.T) {
	e := setup(t, "")
	os.Symlink("/", filepath.Join(e.dir, "atalho"))
	for name, a := range map[string][4]string{
		"fora da pasta":    {"../loja", "ghcr.io/eu", "1.4.2", "1.5.0"},
		"não gerenciado":   {"caddy", "ghcr.io/eu", "1.4.2", "1.5.0"},
		"atalho":           {"atalho", "ghcr.io/eu", "1.4.2", "1.5.0"},
		"versão com opção": {"loja", "ghcr.io/eu", "1.4.2", "--all"},
		"quebra de linha":  {"loja", "ghcr.io/eu", "1.4.2", "1\nprivileged: true"},
		"outro dono":       {"loja", "ghcr.io/mau", "1.4.2", "1.5.0"},
		"tela antiga":      {"loja", "ghcr.io/eu", "1.4.1", "1.5.0"},
		"mesma versão":     {"loja", "ghcr.io/eu", "1.4.2", "1.4.2"},
	} {
		if _, err := e.Prepare(context.Background(), a[0], a[1], a[2], a[3]); err == nil {
			t.Errorf("%s: aceitou", name)
		}
	}
	if _, err := setup(t, "/outro/loja").Prepare(context.Background(), "loja", "ghcr.io/eu", "1.4.2", "1.5.0"); err == nil {
		t.Error("aceitou projeto que veio de outra pasta")
	}
}

func TestRegistry(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token" && r.Header.Get("Authorization") == "Basic c2VncmVkbw==" && r.FormValue("scope") == "repository:eu/app:pull":
			fmt.Fprint(w, `{"token":"t"}`)
		case r.URL.Path == "/v2/eu/app/tags/list" && r.Header.Get("Authorization") == "Bearer t":
			if r.FormValue("last") == "" {
				w.Header().Set("Link", `</v2/eu/app/tags/list?last=1.0.0&n=1>; rel="next"`)
				fmt.Fprint(w, `{"tags":["1.0.0"]}`)
				return
			}
			fmt.Fprint(w, `{"tags":["1.1.0"]}`)
		default:
			w.WriteHeader(403)
		}
	}))
	defer s.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"auths":{"ghcr.io":{"auth":"c2VncmVkbw=="}}}`), 0o600)
	r := &registry{http: s.Client(), base: s.URL, configDir: dir}
	if got, err := r.tags(context.Background(), []string{"ghcr.io/eu/app"}); err != nil || !reflect.DeepEqual(got, []string{"1.1.0", "1.0.0"}) {
		t.Fatal(got, err)
	}
	if _, err := r.tags(context.Background(), []string{"ghcr.io/eu/privada"}); err == nil {
		t.Fatal("escondeu a falta de acesso")
	}
}
