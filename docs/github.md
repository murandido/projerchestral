# Trazer projetos do GitHub

O botão **Novo projeto** lê um repositório, sobe os containers e já deixa o deploy automático ligado.

```text
push -> GitHub monta a imagem -> o painel vê a versão nova -> baixa, sobe e confere
```

A VPS não compila nada e o código não vai para ela.

## Passo a passo

1. Informe o repositório, como `voce/app`, e clique em **Ler**.
2. Confira o arquivo. O painel procura arquivos do Compose e Dockerfiles, e sugere o que mais parece ser o de produção. Se o compose usa perfis, escolha o perfil.
3. Escolha os containers. Os que não podem rodar aparecem desmarcados, com o motivo.
4. Se a imagem ainda não existe, clique em **Abrir no GitHub**. O arquivo `.github/workflows/projerchestral.yml` já vai preenchido: confirme em **Commit changes**. O painel percebe o arquivo e espera a imagem ficar pronta. Sem token, ele pode levar dois minutos para perceber.
5. Escolha quem acessa, qual container responde e em que porta. Em projeto só com Dockerfile, a pasta de dados vem do `VOLUME`, quando há um.
6. Preencha as variáveis. Dá para colar um `.env` inteiro: as que o projeto não usa são descartadas, e aspas em volta do valor são retiradas.

Se algo falhar, o painel remove o que criou e deixa o formulário preenchido em **Corrigir**.

## Acesso ao GitHub

Repositórios e imagens públicos não precisam de nada. Para os privados, o link **Acesso ao GitHub** guarda até dois tokens, porque o GitHub separa as permissões:

| Token | Para quê | Permissão |
|---|---|---|
| Fine-grained (`github_pat_`) | Ler repositórios privados e sugerir nomes | Contents: Read-only, só nos repositórios que você escolher |
| Clássico (`ghp_`) | Baixar imagens privadas | Só `read:packages`. Com qualquer outra, o painel recusa |

As imagens que o GitHub monta costumam nascer privadas, mesmo em repositório público. Se o token tiver validade, ela aparece em **Acesso ao GitHub**, e a tela principal avisa 14 dias antes. O painel pergunta a data ao próprio GitHub, no máximo a cada 6 horas. Para trocar, basta guardar outro.

## Deploy automático

O GitHub não alcança o painel, que é privado. Por isso é o painel que consulta as versões, uma vez por minuto. Cada projeto tem uma chave para ligar ou desligar.

- **A cada push** gera versões como `build-42-a8dc60b`: o número da execução e o commit.
- **Quando eu criar uma tag** usa a própria tag, como `v1.2.0`.
- Se o repositório já monta as imagens por conta própria, o painel usa as versões que encontrar.
- Se a versão nova não ficar no ar, a anterior volta. A que falhou não é tentada de novo.
- Voltar uma versão à mão vale: o painel só publica quando surgir outra mais nova.
- Um projeto parado continua parado.
- O painel espera todas as imagens do projeto terem a versão antes de trocar.

Com ele ligado, quem consegue dar push no repositório consegue rodar código na VPS.

## Quando o compose muda

O deploy automático troca só as imagens. Se o arquivo do projeto mudar no repositório, o painel avisa e mostra **Atualizar do GitHub**. Ele refaz o `compose.yaml`, inclui containers novos do mesmo perfil, sobe e volta atrás se falhar. Variáveis novas precisam ser adicionadas antes, em **Variáveis**.

## O que muda em relação ao seu compose

- **Portas não são abertas.** Só o container que responde ganha endereço, pelo Tailscale ou pelo Caddy da VPS.
- `container_name` vira um apelido de rede, para os outros containers continuarem achando.
- Entram limite de log, `no-new-privileges` e limite de memória, quando não há um.
- Todos os containers do projeto ficam na mesma rede.
- `build` vira a imagem montada pelo GitHub.

## O que não é aceito

Um container fica de fora se:

- monta uma pasta ou arquivo do repositório, como um `Caddyfile`. Copie o arquivo para dentro da imagem;
- monta uma pasta da máquina ou o socket do Docker;
- pede poderes sobre a máquina, como `privileged`, `cap_add`, `devices` ou `network_mode`;
- usa `secrets`, `configs` ou um volume externo;
- tem `build` que depende de variável ou de arquivo fora do repositório.

`include` no compose também não é aceito. Nesses casos dá para escrever o `compose.yaml` à mão, como em [Publicar versões](publicar.md).
