#!/usr/bin/env bash
# Instala ou atualiza o projerchestral. Uso: sudo deploy/install.sh CAMINHO_DO_BINARIO
set -euo pipefail

die() { echo "erro: $*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || die "rode com sudo"
[ $# = 1 ] && [ -f "$1" ] || die "uso: sudo deploy/install.sh CAMINHO_DO_BINARIO"
here=$(cd "$(dirname "$0")" && pwd)
bin=/usr/local/bin/projerchestral
env=/etc/projerchestral.env

for c in docker tailscale python3 curl; do command -v "$c" >/dev/null || die "falta o comando $c"; done
docker compose version >/dev/null 2>&1 || die "falta o Docker Compose v2"
getent group docker >/dev/null || die "o grupo docker não existe"
chmod +x "$1"
"$1" -version >/dev/null || die "o binário não roda nesta máquina; confira a arquitetura"

# Lê o endereço da máquina e o dono dela no Tailscale.
if [ ! -f "$env" ]; then
  settings=$(tailscale status --json | python3 -I -c '
import json, sys
s = json.load(sys.stdin)
if s.get("BackendState") != "Running":
    sys.exit("o Tailscale não está conectado")
if not s.get("CertDomains"):
    sys.exit("ligue MagicDNS e HTTPS Certificates no painel do Tailscale")
me = s["Self"]
if me.get("Tags"):
    sys.exit("esta máquina usa tags e não tem dono; crie o /etc/projerchestral.env à mão")
print("PROJERCHESTRAL_HOST=" + me["DNSName"].rstrip("."))
print("PROJERCHESTRAL_USERS=" + s["User"][str(me["UserID"])]["LoginName"])
') || die "não consegui montar a configuração"
  (umask 077; printf '%s\n' "$settings" >"$env")
  echo "configuração criada em $env"
fi

# Projetos privados abrem a porta só neste endereço.
if ! grep -q '^PROJERCHESTRAL_TAILSCALE_IP=' "$env"; then
  ip=$(tailscale ip -4 | head -n1)
  [ -n "$ip" ] || die "o Tailscale não informou o IPv4 desta máquina"
  [ -z "$(tail -c1 "$env")" ] || echo >>"$env"
  echo "PROJERCHESTRAL_TAILSCALE_IP=$ip" >>"$env"
fi
# No boot o Docker pode ligar antes do Tailscale, quando esse endereço ainda não existe.
echo 'net.ipv4.ip_nonlocal_bind = 1' >/etc/sysctl.d/90-projerchestral.conf
sysctl -q -p /etc/sysctl.d/90-projerchestral.conf

id projerchestral >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin projerchestral
# Uma pasta por projeto. O grupo do painel entra em tudo o que for criado aqui.
[ -d /srv/apps ] || install -d -m 2770 -o "${SUDO_USER:-root}" -g projerchestral /srv/apps
[ ! -f "$bin" ] || cp -p "$bin" "$bin.anterior"
install -m 755 "$1" "$bin"
install -m 644 "$here/projerchestral.service" /etc/systemd/system/projerchestral.service
systemctl daemon-reload
systemctl enable --quiet projerchestral
systemctl restart projerchestral

addr=$(sed -n 's/^PROJERCHESTRAL_ADDR=//p' "$env"); addr=${addr:-127.0.0.1:8088}
host=$(sed -n 's/^PROJERCHESTRAL_HOST=//p' "$env")

# Sem identificação do Tailscale a resposta certa é 403. Outra coisa é defeito.
code=000
for _ in 1 2 3 4 5 6 7 8 9 10; do
  code=$(curl -s -o /dev/null -m 3 -w '%{http_code}' -H "Host: $host" "http://$addr/" || true)
  [ "$code" = 000 ] || break
  sleep 0.5
done
[ "$code" = 403 ] || die "o painel respondeu $code em vez de 403; veja: journalctl -u projerchestral"

# Não mexe em outra publicação que já exista.
if tailscale serve status --json | grep -qF "http://$addr"; then
  echo "o tailscale serve já aponta para o painel"
elif [ "$(tailscale serve status --json | tr -d '[:space:]')" = '{}' ]; then
  tailscale serve --bg "http://$addr" >/dev/null
else
  die "o tailscale serve já tem outra configuração; publique à mão: tailscale serve --bg http://$addr"
fi

echo "pronto: https://$host"
