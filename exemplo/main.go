// exemplo é um projeto pequeno para testar o painel: mostra a versão, uma
// variável e um contador que sobrevive à troca de versão.
package main

import (
	"fmt"
	"html"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
)

var version = "dev"

const page = `<!doctype html><html lang="pt-BR"><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>Exemplo %[1]s</title><style>body{background:#0d2a20;color:#f0f3e6;font:18px/1.6 system-ui;margin:12vh auto;max-width:34rem;padding:0 24px}h1{font-size:44px;margin:0}</style>
<h1>Exemplo %[1]s</h1><p>%[2]s</p><p>Visitas guardadas em /data: %[3]s</p></html>
`

func main() {
	if strings.HasSuffix(version, "-quebrada") {
		log.Fatal("esta versão cai de propósito, para testar a volta automática")
	}
	msg := os.Getenv("MENSAGEM")
	if msg == "" {
		msg = "A variável MENSAGEM não foi definida."
	}
	var mu sync.Mutex
	http.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := os.ReadFile("/data/visitas")
		n, _ := strconv.Atoi(string(b))
		visits := strconv.Itoa(n + 1)
		if err := os.WriteFile("/data/visitas", []byte(visits), 0o600); err != nil {
			log.Print(err)
			visits = "não consegui gravar"
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, page, html.EscapeString(version), html.EscapeString(msg), visits)
	})
	log.Printf("exemplo %s na porta 8000", version)
	log.Fatal(http.ListenAndServe(":8000", nil))
}
