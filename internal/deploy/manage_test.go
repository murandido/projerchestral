package deploy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (e *env) do(t *testing.T, task *Task, err error) Job {
	if err != nil {
		t.Fatal(err)
	}
	e.BeginTask(task)
	e.Do(context.Background(), task)
	return e.Job()
}

func TestMergeEnv(t *testing.T) {
	old := "A=1=x\nB=dois\n"
	if got, err := mergeEnv(old, "A="+Kept+"\nC=3\n"); err != nil || got != "A=1=x\nC=3\n" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := mergeEnv(old, ""); err != nil || got != "" {
		t.Fatalf("%q %v", got, err)
	}
	// Um marcador perdido viraria a senha do projeto.
	for _, bad := range []string{"NOVA=" + Kept, "A=" + Kept + "x", "A=•••", "solto"} {
		if got, err := mergeEnv(old, bad); err == nil {
			t.Errorf("%q aceitou: %q", bad, got)
		}
	}
}

func TestSetEnv(t *testing.T) {
	e := creator(t)
	e.create(t, form())
	ctx, file := context.Background(), filepath.Join(e.dir, "notas", envFile)
	if n := envNames(filepath.Dir(file)); len(n) != 1 || n[0] != "SENHA" {
		t.Fatal(n)
	}
	task, err := e.PrepareEnv(ctx, "notas", "SENHA="+Kept+"\nX=1")
	if j := e.do(t, task, err); j.State != "ok" || read(t, file) != "SENHA=a$b'c d#e\nX=1\n" {
		t.Fatalf("%+v %q", j, read(t, file))
	}
	if _, err := e.PrepareEnv(ctx, "notas", "SENHA="+Kept+"\nX="+Kept); err == nil {
		t.Fatal("aceitou sem mudança")
	}
	e.crash, e.calls = "notas", nil
	task, err = e.PrepareEnv(ctx, "notas", "X=2")
	if j := e.do(t, task, err); j.State != "failed" || !strings.Contains(j.Message, "voltei as variáveis anteriores") || read(t, file) != "SENHA=a$b'c d#e\nX=1\n" {
		t.Fatalf("%+v", j)
	}
	if _, err := e.PrepareEnv(ctx, "loja", "X=2"); err == nil {
		t.Fatal("aceitou projeto feito à mão")
	}
}

func TestRemove(t *testing.T) {
	ctx := context.Background()
	for _, data := range []bool{false, true} {
		e := creator(t)
		e.create(t, form())
		e.calls = nil
		task, err := e.PrepareRemove(ctx, "notas", data)
		if j := e.do(t, task, err); j.State != "ok" || strings.Contains(j.Message, "continuam guardados") == data {
			t.Fatalf("%+v", j)
		}
		left, _ := os.ReadDir(e.cfg.Sites)
		if exists(filepath.Join(e.dir, "notas")) || len(left) > 0 {
			t.Fatal("deixou arquivo")
		}
		if all := strings.Join(e.calls, "\n"); strings.Contains(all, "--volumes") != data || !strings.Contains(all, "caddy reload") {
			t.Fatal(all)
		}
	}
}

func TestRemoveKeepsWhatIsNotOurs(t *testing.T) {
	ctx := context.Background()
	e := creator(t)
	in := form()
	in.Access, in.Domain = Private, ""
	e.create(t, in)
	// Site feito à mão, com o mesmo nome, e um arquivo do usuário na pasta.
	site, mine := filepath.Join(e.cfg.Sites, "notas.caddy"), filepath.Join(e.dir, "notas", "meu.txt")
	os.WriteFile(site, []byte("outro.com {\n}\n"), 0o644)
	os.WriteFile(mine, nil, 0o644)
	task, err := e.PrepareRemove(ctx, "notas", false)
	if j := e.do(t, task, err); j.State != "ok" || !exists(site) || !exists(mine) {
		t.Fatalf("%+v", j)
	}
	if _, err := e.PrepareRemove(ctx, "loja", false); err == nil {
		t.Fatal("aceitou projeto feito à mão")
	}
}

func TestRemoveFailureRestoresSite(t *testing.T) {
	for _, step := range []string{"reload", "down"} {
		e := creator(t)
		e.create(t, form())
		e.fail = func(c string) bool { return strings.Contains(c, step) }
		task, err := e.PrepareRemove(context.Background(), "notas", true)
		if j := e.do(t, task, err); j.State != "failed" || !exists(filepath.Join(e.cfg.Sites, "notas.caddy")) || !exists(filepath.Join(e.dir, "notas", "compose.yaml")) {
			t.Fatalf("%s: %+v", step, j)
		}
	}
}
