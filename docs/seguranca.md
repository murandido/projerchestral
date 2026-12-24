# Segurança

O painel tem acesso ao Docker, o que equivale a ser root na máquina. Ele não tem senha, então a proteção depende das camadas abaixo.

## O caminho de um pedido

```text
seu aparelho -> Tailscale -> tailscale serve (HTTPS) -> 127.0.0.1:8088 -> Docker
```

## O que é verificado

| Verificação | O que impede |
|---|---|
| Escuta só em loopback, e o programa se recusa a subir em outro endereço | Acesso direto pela internet |
| `Tailscale-User-Login` precisa estar em `PROJERCHESTRAL_USERS` | Outras pessoas da tailnet. O Serve descarta valores forjados pelo cliente |
| `Host` precisa ser igual a `PROJERCHESTRAL_HOST` | Ataque de DNS rebinding |
| `Origin` igual ao do painel e cabeçalho `X-Projerchestral` em toda ação | Outro site aberto no navegador mandando comandos |
| Recusa de pedidos do Tailscale Funnel | Publicação na internet por engano |
| Política de conteúdo sem script externo ou embutido | Script injetado na página |
| Ações só em containers de um projeto Compose, com lista fixa de comandos | Uso da API do Docker para outros fins |
| Cadastro só com imagens do `ghcr.io`, campos conferidos um a um, sem privilégios extras nem pastas da máquina | Usar o formulário para tomar a máquina |
| Projetos privados só abrem porta em um IP do Tailscale (`100.64.0.0/10`) | Projeto privado aparecer na internet |
| O Caddy valida a configuração antes de aplicar | Um site novo derrubar os outros |
| Compose de repositório passa por uma lista fechada de recursos. Pastas da máquina, socket do Docker e privilégios são recusados | Um repositório tomar a máquina |
| O painel só lê o GitHub, e recusa token clássico com mais do que `read:packages` | Quem invadir o painel escrever nos seus repositórios |
| Publicação só em `/srv/apps`, só trocando a versão de uma imagem que já está no `compose.yaml` | Subir outra imagem ou mudar permissões de um container pelo painel |

O serviço roda com usuário próprio e com as restrições do systemd em `deploy/projerchestral.service`. Isso é reforço: o grupo `docker` ainda dá controle da máquina.

## O que não é coberto

- **Aparelho desbloqueado nas mãos de outra pessoa.** Quem usa seu aparelho usa o painel. Revogue aparelhos perdidos no painel do Tailscale.
- **Conta do Tailscale invadida.** Use verificação em duas etapas no provedor de login.
- **Programas locais na VPS.** Um processo na própria máquina, ou um container com `network_mode: host`, alcança o loopback e pode forjar o cabeçalho de usuário.
- **Imagem adulterada.** O painel publica o que estiver no registro com aquela versão. Com o deploy automático, quem dá push no repositório roda código na VPS. Proteja a conta do GitHub.
- **Permissões do token de repositórios.** O GitHub não informa ao painel o que um token fine-grained pode fazer. Confira se ele é só de leitura.
- **Tokens do GitHub.** Ficam em texto puro em `/var/lib/projerchestral`, legíveis só pelo painel e pelo root.
- **Variáveis dos projetos.** Ficam em texto puro em `/srv/apps/NOME/app.env` e, nos projetos do GitHub, também no `.env`, legível pelo dono da pasta, pelo painel e pelo root. O painel não as mostra de volta nem as registra em log.
- **Projetos públicos dividem uma rede entre si** e com o Caddy. Um projeto invadido alcança as portas dos outros dessa rede.
- **Projetos privados não têm login.** Qualquer aparelho da tailnet abre a porta deles, inclusive de alguém com quem você compartilhe a máquina.
- **Segredos nos logs.** O painel mostra o log como o programa escreveu.
