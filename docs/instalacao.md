# Instalação

## Antes de começar

1. Conecte a VPS e o seu aparelho ao Tailscale, na mesma conta.
2. No [painel do Tailscale](https://login.tailscale.com/admin/dns), ligue **MagicDNS** e **HTTPS Certificates**. O nome da máquina e o da tailnet passam a constar nos registros públicos de certificados.
3. Confira a arquitetura da VPS com `uname -m`. Use `arm64` para `aarch64` e `amd64` para `x86_64`.

## Instalar

Compile, ou baixe o binário e o `SHA256SUMS` de uma [release](https://github.com/murandido/projerchestral/releases):

```bash
make build-arm64
```

Na VPS, dentro da pasta do projeto:

```bash
sudo deploy/install.sh dist/projerchestral-linux-arm64
```

O script:

1. cria o usuário de sistema `projerchestral`, com acesso ao Docker;
2. instala o binário em `/usr/local/bin/projerchestral`;
3. cria `/etc/projerchestral.env` com o endereço da máquina e o dono dela no Tailscale, se o arquivo ainda não existir, e acrescenta o IP do Tailscale se faltar;
4. liga o serviço no systemd e confere se ele recusa um pedido sem identificação;
5. cria `/srv/apps`, a pasta dos projetos que o painel pode [publicar](publicar.md);
6. liga `net.ipv4.ip_nonlocal_bind`, para os projetos privados subirem no boot mesmo se o Docker ligar antes do Tailscale;
7. publica o painel só na tailnet com `tailscale serve`.

No fim ele mostra o endereço do painel. O primeiro acesso pode demorar alguns segundos, enquanto o certificado é emitido.

## Configuração

Fica em `/etc/projerchestral.env`. Reinicie o serviço depois de mudar.

| Variável | Padrão | Para que serve |
|---|---|---|
| `PROJERCHESTRAL_HOST` | obrigatória | Endereço da máquina na tailnet, sem `https://` |
| `PROJERCHESTRAL_USERS` | obrigatória | Usuários do Tailscale com acesso, separados por vírgula |
| `PROJERCHESTRAL_ADDR` | `127.0.0.1:8088` | Endereço local. Só aceita loopback |
| `PROJERCHESTRAL_APPS` | `/srv/apps` | Pasta dos projetos que podem ser publicados. Para usar outra, ajuste também `ReadWritePaths` no serviço |
| `PROJERCHESTRAL_TAILSCALE_IP` | preenchida pelo `install.sh` | IPv4 da máquina no Tailscale, onde abrem os projetos privados |
| `PROJERCHESTRAL_SITES` | `/srv/sites` | Pasta de sites do Caddy. Se existir, libera [projetos públicos](cadastrar.md#ligar-projetos-públicos) |
| `PROJERCHESTRAL_CADDY` | `caddy-caddy-1` | Container do Caddy |
| `PROJERCHESTRAL_PROXY_NETWORK` | `web` | Rede do Docker em que o Caddy está |
| `PROJERCHESTRAL_DOCKER_SOCKET` | `/var/run/docker.sock` | Socket do Docker |

## Atualizar

Rode o `install.sh` de novo com o binário novo. A configuração é mantida, e a versão anterior fica em `/usr/local/bin/projerchestral.anterior`.

## Voltar para a versão anterior

```bash
sudo install -m 755 /usr/local/bin/projerchestral.anterior /usr/local/bin/projerchestral
```

```bash
sudo systemctl restart projerchestral
```

## Remover

`tailscale serve reset` apaga todas as publicações do Serve nesta máquina, não só a do painel.

```bash
sudo tailscale serve reset
```

```bash
sudo systemctl disable --now projerchestral
```

```bash
sudo rm /etc/systemd/system/projerchestral.service /etc/projerchestral.env /usr/local/bin/projerchestral /usr/local/bin/projerchestral.anterior
```

## Problemas comuns

| Mensagem | O que conferir |
|---|---|
| Sem conexão com a VPS | O Tailscale está ligado no seu aparelho? |
| Este usuário do Tailscale não tem acesso | O login está em `PROJERCHESTRAL_USERS`? Aparelhos com tag não têm usuário e são recusados. |
| Endereço não permitido | O endereço aberto é igual ao de `PROJERCHESTRAL_HOST`? |
| O Docker não respondeu | `systemctl status docker` |

Os registros do painel, incluindo quem parou ou reiniciou cada projeto:

```bash
sudo journalctl -u projerchestral -n 50
```
