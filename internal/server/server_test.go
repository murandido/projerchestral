package server

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/murandido/projerchestral/internal/monitor"
)

type fake struct {
	mu    sync.Mutex
	calls []string
}

func setup(t *testing.T) (*fake, http.Handler) {
	f := &fake{}
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"Id":"a1","Names":["/web-1"],"Image":"web:1","State":"running","Status":"Up","Labels":{"com.docker.compose.project":"web"}},
{"Id":"b1","Names":["/db-1"],"Image":"db:1","State":"exited","Status":"Exited","Labels":{"com.docker.compose.project":"db"}},
{"Id":"c1","Names":["/solto"],"Image":"x","State":"running","Status":"Up","Labels":{}}]`)
	})
	mux.HandleFunc("GET /containers/{id}/stats", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"cpu_stats":{"cpu_usage":{"total_usage":100}},"memory_stats":{"usage":1000,"stats":{"inactive_file":400}}}`)
	})
	mux.HandleFunc("GET /containers/{id}/json", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"Config":{"Tty":false}}`) })
	mux.HandleFunc("GET /containers/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		for _, s := range []string{"oi\n", "tchau\n"} {
			h := make([]byte, 8)
			h[0] = 1
			binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
			w.Write(append(h, s...))
		}
	})
	mux.HandleFunc("POST /containers/{id}/{act}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls = append(f.calls, r.PathValue("id")+":"+r.PathValue("act"))
		f.mu.Unlock()
		w.WriteHeader(204)
	})
	s := &http.Server{Handler: mux}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	return f, New(Config{Host: "vps.t.ts.net", Users: map[string]bool{"eu@x.com": true}, Socket: sock})
}

func call(h http.Handler, method, path string, mod func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Host = "vps.t.ts.net"
	r.Header.Set("Tailscale-User-Login", "eu@x.com")
	r.Header.Set("Origin", "https://vps.t.ts.net")
	r.Header.Set("X-Projerchestral", "1")
	if mod != nil {
		mod(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestGuard(t *testing.T) {
	f, h := setup(t)
	const act = "/api/projects/web/restart"
	for name, mod := range map[string]func(*http.Request){
		"sem usuário":          func(r *http.Request) { r.Header.Del("Tailscale-User-Login") },
		"outro usuário":        func(r *http.Request) { r.Header.Set("Tailscale-User-Login", "ele@x.com") },
		"outro host":           func(r *http.Request) { r.Host = "mau.com" },
		"funnel":               func(r *http.Request) { r.Header.Set("Tailscale-Funnel-Request", "?1") },
		"outra origem":         func(r *http.Request) { r.Header.Set("Origin", "https://mau.com") },
		"sem origem":           func(r *http.Request) { r.Header.Del("Origin") },
		"sem X-Projerchestral": func(r *http.Request) { r.Header.Del("X-Projerchestral") },
	} {
		if w := call(h, "POST", act, mod); w.Code != 403 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	for _, p := range []string{"/", "/api/state"} {
		if w := call(h, "GET", p, func(r *http.Request) { r.Header.Del("Tailscale-User-Login") }); w.Code != 403 {
			t.Errorf("GET %s sem usuário: %d", p, w.Code)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("ação passou pelo bloqueio: %v", f.calls)
	}
}

func TestActions(t *testing.T) {
	f, h := setup(t)
	if w := call(h, "POST", "/api/projects/web/restart", nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, p := range []string{"/api/projects/nada/stop", "/api/projects/web/kill"} {
		if w := call(h, "POST", p, nil); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if w := call(h, "GET", "/api/projects/web/restart", nil); w.Code != 404 {
		t.Errorf("GET em ação: %d", w.Code)
	}
	if got := strings.Join(f.calls, ","); got != "a1:restart" {
		t.Fatalf("chamadas: %s", got)
	}
}

func TestStateAndLogs(t *testing.T) {
	_, h := setup(t)
	var s monitor.State
	if err := json.Unmarshal(call(h, "GET", "/api/state", nil).Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Projects) != 2 || s.Loose != 1 || s.Projects[1].Containers[0].Mem != 600 {
		t.Fatalf("%+v", s)
	}
	if got := call(h, "GET", "/api/projects/web/logs/web-1", nil).Body.String(); got != "oi\ntchau\n" {
		t.Fatalf("%q", got)
	}
	if w := call(h, "GET", "/api/projects/web/logs/db-1", nil); w.Code != 404 {
		t.Errorf("log de outro projeto: %d", w.Code)
	}
}

func TestOnlyLoopback(t *testing.T) {
	t.Setenv("PROJERCHESTRAL_HOST", "h")
	t.Setenv("PROJERCHESTRAL_USERS", "u")
	t.Setenv("PROJERCHESTRAL_ADDR", "0.0.0.0:8088")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("aceitou endereço público")
	}
}
