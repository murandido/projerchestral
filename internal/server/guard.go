package server

import (
	"net/http"
	"strings"
)

// guard é o que substitui a tela de login. O Tailscale Serve apaga qualquer
// Tailscale-User-Login vindo de fora e coloca o do dono do aparelho.
func (s *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; img-src 'self'; font-src 'self'; manifest-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")

		// Host fixo impede DNS rebinding.
		if !strings.EqualFold(strings.TrimSuffix(r.Host, ":443"), s.cfg.Host) {
			fail(w, http.StatusForbidden, "endereço não permitido")
			return
		}
		if r.Header.Get("Tailscale-Funnel-Request") != "" {
			fail(w, http.StatusForbidden, "acesso público não permitido")
			return
		}
		if !s.cfg.Users[strings.ToLower(r.Header.Get("Tailscale-User-Login"))] {
			fail(w, http.StatusForbidden, "este usuário do Tailscale não tem acesso")
			return
		}
		// Sem login, outra página aberta no navegador poderia mandar comandos.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !strings.EqualFold(r.Header.Get("Origin"), "https://"+s.cfg.Host) || r.Header.Get("X-Projerchestral") != "1" {
				fail(w, http.StatusForbidden, "origem não permitida")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
