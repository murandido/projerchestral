package server

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"

	"github.com/murandido/projerchestral/internal/deploy"
)

// Config vem só de variáveis de ambiente. Veja deploy/projerchestral.env.example.
type Config struct {
	Addr   string // só loopback
	Host   string // vps.nome-da-tailnet.ts.net
	Users  map[string]bool
	Socket string
	Deploy deploy.Config
}

var tailnet = netip.MustParsePrefix("100.64.0.0/10")

// LoadConfig lê e valida o ambiente.
func LoadConfig() (Config, error) {
	get := func(k, def string) string {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
		return def
	}
	c := Config{
		Addr:   get("PROJERCHESTRAL_ADDR", "127.0.0.1:8088"),
		Host:   strings.ToLower(get("PROJERCHESTRAL_HOST", "")),
		Socket: get("PROJERCHESTRAL_DOCKER_SOCKET", "/var/run/docker.sock"),
		Users:  map[string]bool{},
	}
	c.Deploy = deploy.Config{
		Dir:          get("PROJERCHESTRAL_APPS", "/srv/apps"),
		Socket:       c.Socket,
		ConfigDir:    get("STATE_DIRECTORY", "/var/lib/projerchestral"),
		Host:         c.Host,
		TailscaleIP:  get("PROJERCHESTRAL_TAILSCALE_IP", ""),
		Sites:        get("PROJERCHESTRAL_SITES", "/srv/sites"),
		Caddy:        get("PROJERCHESTRAL_CADDY", "caddy-caddy-1"),
		ProxyNetwork: get("PROJERCHESTRAL_PROXY_NETWORK", "web"),
	}
	for _, u := range strings.Split(get("PROJERCHESTRAL_USERS", ""), ",") {
		if u = strings.ToLower(strings.TrimSpace(u)); u != "" {
			c.Users[u] = true
		}
	}
	host, _, err := net.SplitHostPort(c.Addr)
	if err != nil {
		return c, err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return c, errors.New("PROJERCHESTRAL_ADDR precisa ser um IP de loopback: o acesso é só pelo Tailscale Serve")
	}
	if c.Host == "" || len(c.Users) == 0 {
		return c, errors.New("defina PROJERCHESTRAL_HOST e PROJERCHESTRAL_USERS")
	}
	// Um IP comum abriria os projetos privados para a internet.
	if ip := c.Deploy.TailscaleIP; ip != "" {
		if a, err := netip.ParseAddr(ip); err != nil || !tailnet.Contains(a) {
			return c, errors.New("PROJERCHESTRAL_TAILSCALE_IP precisa ser o IPv4 do Tailscale, que começa com 100")
		}
	}
	return c, nil
}
