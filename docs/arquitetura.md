# Arquitetura

## Pastas

```text
cmd/projerchestral        programa principal
cmd/demo              painel com projetos de mentira, para desenvolvimento
internal/server       configuração, regras de acesso, API e tela
internal/monitor      consumo da máquina e dos projetos
internal/deploy       cadastro, importação, publicação, deploy automático e limpeza
internal/github       leitura de repositórios e guarda dos tokens
internal/docker       cliente da API do Docker
internal/fakedocker   Docker de mentira usado no demo
deploy                instalador, serviço do systemd e exemplo de configuração
docs                  documentação
```

## API

Todas as rotas passam pelas verificações de [seguranca.md](seguranca.md).

| Rota | Resposta |
|---|---|
| `GET /api/state` | Consumo da máquina e lista de projetos |
| `GET /api/projects/{projeto}/logs/{container}` | Últimas 300 linhas, em texto |
| `POST /api/projects/{projeto}/start` | Inicia todos os containers do projeto |
| `POST /api/projects/{projeto}/stop` | Para todos |
| `POST /api/projects/{projeto}/restart` | Reinicia todos |
| `GET /api/projects/{projeto}/versions` | Versão atual, anterior e as disponíveis |
| `POST /api/projects/{projeto}/publish` | Publica. Recebe `{"owner","from","to"}` e responde antes de terminar |
| `GET /api/options` | O que o cadastro permite nesta máquina |
| `GET /api/tags?image=` | Versões de uma imagem do GitHub |
| `POST /api/projects` | Cadastra e sobe um projeto. Responde antes de terminar |
| `POST /api/projects/{projeto}/env` | Troca as variáveis. Recebe `{"env"}` e responde antes de terminar |
| `POST /api/projects/{projeto}/remove` | Remove. Recebe `{"data": true}` para apagar também os dados |
| `POST /api/projects/{projeto}/auto` | Liga ou desliga o deploy automático. Recebe `{"on","repo"}` |
| `POST /api/projects/{projeto}/sync` | Refaz o `compose.yaml` a partir do repositório. Responde antes de terminar |
| `GET /api/github` | Repositórios liberados e quais tokens existem |
| `GET /api/github/tokens` | Validade de cada token, sem o valor |
| `POST /api/github/token` | Guarda um token. Recebe `{"token"}` |
| `GET /api/github/source?repo=&file=` | Lê um repositório e descreve os containers |
| `POST /api/github/setup` | Versões prontas e o workflow que falta |
| `POST /api/import` | Cadastra a partir de um repositório. Responde antes de terminar |
| `GET /api/job` | Andamento ou resultado da última mudança |

Erros vêm como `{"error": "mensagem"}`.

## Decisões

- **Sem banco.** Os projetos são os containers com o rótulo `com.docker.compose.project`. Containers criados fora do Compose são só contados.
- **Sem framework.** A tela é HTML, CSS e JavaScript puros, embutidos no binário junto com as fontes. Nada é baixado de outros sites. Não há etapa de build para ela.
- **Fora do Docker.** O painel roda no systemd, para não depender do que ele controla.
- **Consulta sob demanda.** A tela pergunta a cada 5 segundos, só com a aba visível, e a cada 3 segundos nos logs abertos. A leitura vale por 2 segundos, então várias abas custam quase o mesmo que uma.
- **Compose de verdade para publicar.** O painel chama `docker compose`, sem shell. O `compose.yaml` continua sendo a fonte da verdade e funciona igual pelo terminal.
- **Consulta em vez de webhook.** O painel é privado, então o GitHub não consegue avisá-lo. Ele consulta as versões quando você abre o projeto e, com o deploy automático, uma vez por minuto.
- **O Compose interpreta o arquivo do repositório.** O painel usa `docker compose config` e copia só os recursos que conhece para um `compose.yaml` novo.
- **Imagens montadas no GitHub.** A VPS é pequena, e um build disputaria os núcleos com o que está no ar.
- **CPU em relação à máquina toda.** 100% significa todos os núcleos ocupados. O valor aparece a partir da segunda leitura.
- **Uma ação por vez.** Uma ação iniciada continua mesmo se a aba for fechada.
- **Ordem de início.** Os containers são iniciados pela API do Docker, um a um, sem seguir o `depends_on` do Compose.
