![projerchestral](docs/capa.png)

# Projerchestral

Painel leve para ver e controlar os projetos Docker Compose de uma VPS. Fica acessível só pelo Tailscale, sem tela de login.

[![CI](https://github.com/murandido/projerchestral/actions/workflows/ci.yml/badge.svg)](https://github.com/murandido/projerchestral/actions/workflows/ci.yml)

![Painel com quatro projetos de exemplo](docs/painel.png)

## O que faz

- Mostra CPU, memória e disco da máquina.
- Agrupa os containers por projeto, com estado, CPU, RAM e imagem de cada um.
- Inicia, para e reinicia um projeto inteiro.
- Traz projetos de um repositório do GitHub, com um ou vários containers.
- Publica sozinho cada versão nova, se você quiser.
- Publica uma versão nova, volta sozinho se ela não subir e apaga as imagens antigas.
- Mostra as últimas 300 linhas de log de cada container, ao vivo e com filtro.
- Avisa no topo quando algum projeto precisa de atenção.
- Mostra a lista e os logs lado a lado no computador. No celular, serve para uma conferência rápida.

É um binário único em Go, sem banco. Usa só o Docker e o Compose que já estão na VPS. O estado vem direto do Docker, então nada quebra se o painel sair do ar.

## Testar no seu computador

Precisa de Go 1.24 ou mais novo. O modo demo usa projetos de mentira e não toca no seu Docker.

```bash
make demo
```

Abra <http://localhost:8090>.

## Instalar na VPS

Precisa de Linux com systemd, Docker, Python 3 e Tailscale já conectado, com HTTPS ligado na tailnet.

```bash
make build-arm64
```

```bash
sudo deploy/install.sh dist/projerchestral-linux-arm64
```

O passo a passo, com atualização e remoção, está em [docs/instalacao.md](docs/instalacao.md).

## Segurança

Quem controla o Docker controla a máquina. Por isso o painel só escuta em `127.0.0.1` e recusa pedidos que não venham do seu usuário do Tailscale. **Não o exponha com `tailscale funnel`, Caddy ou outro proxy.** Os detalhes estão em [docs/seguranca.md](docs/seguranca.md).

## Documentação

| Documento | Conteúdo |
|---|---|
| [Instalação](docs/instalacao.md) | Instalar, atualizar, voltar versão, remover e resolver problemas |
| [Trazer do GitHub](docs/github.md) | Ler um repositório, montar as imagens e ligar o deploy automático |
| [Cadastrar projetos](docs/cadastrar.md) | Usar uma imagem pronta, configurar e remover projetos pelo painel, públicos ou privados |
| [Publicar versões](docs/publicar.md) | Preparar um projeto, publicar, voltar versão e usar imagens privadas |
| [Segurança](docs/seguranca.md) | Como o acesso sem login é protegido, e o que não é coberto |
| [Arquitetura](docs/arquitetura.md) | Pastas, API e decisões do projeto |
| [Marca](docs/marca.md) | Logo, cores, letras e regras da interface |

## Próximos passos

- [ ] Cópia de segurança dos dados dos projetos

## Créditos

As fontes são a [Archivo](https://github.com/Omnibus-Type/Archivo) ([licença](internal/server/static/archivo-LICENSE.txt)) e a [Martian Mono](https://github.com/evilmartians/mono) ([licença](internal/server/static/martian-mono-LICENSE.txt)), ambas sob a SIL OFL 1.1.
