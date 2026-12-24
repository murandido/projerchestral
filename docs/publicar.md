# Publicar versões

O painel troca a versão da imagem de um projeto, confere se ela subiu e volta sozinho para a anterior se não subiu. Ele não compila nada: a imagem já precisa estar no GitHub Container Registry (`ghcr.io`).

## Preparar um projeto

Projetos criados em **Novo projeto** já nascem prontos ([Cadastrar projetos](cadastrar.md)). Para os outros:

1. Crie uma pasta com o nome do projeto em `/srv/apps`, com um `compose.yaml` dentro.
2. Escreva a versão por extenso na linha da imagem:

```yaml
services:
  api:
    image: ghcr.io/voce/loja-api:1.4.2
    restart: unless-stopped
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://127.0.0.1:8000/saude"]
      interval: 10s
      retries: 5
  db:
    image: postgres:16-alpine
```

3. Dê ao grupo do painel leitura dos arquivos e escrita no `compose.yaml`:

```bash
sudo chown -R :projerchestral /srv/apps/loja
```

```bash
chmod 2770 /srv/apps/loja && chmod 660 /srv/apps/loja/compose.yaml
```

Se houver um `.env`, use `chmod 640` nele. Não mude o dono de pastas de dados, como a de um banco.

4. Suba uma vez pelo terminal:

```bash
cd /srv/apps/loja && docker compose up -d
```

Sem `healthcheck`, o painel só consegue ver se o container ficou ligado. Com ele, vê se o programa responde.

## O que acontece ao publicar

1. Confere os arquivos do projeto com `docker compose config`.
2. Baixa a versão nova. Até aqui, uma falha não muda nada.
3. Troca a versão no `compose.yaml` e roda `docker compose up`.
4. Espera até 2 minutos os containers ficarem prontos e observa por 5 segundos se algum cai.
5. Se não ficarem, restaura o arquivo, sobe a versão anterior e mostra o motivo.
6. Se ficarem, apaga as imagens antigas daquele projeto. Ficam a atual, a anterior e as que outro container usa.

Com o [deploy automático](github.md#deploy-automático) ligado, o painel faz isso sozinho quando surge uma versão nova.

Para voltar uma versão, escolha a que aparece marcada como **anterior**.

Imagens do mesmo dono com a mesma versão no `compose.yaml` mudam juntas. Imagens de outros registros, como `postgres:16-alpine`, não são tocadas.

## Limites

- **O banco não volta.** Se a versão nova alterou o banco, a anterior sobe com o banco já alterado.
- **O projeto reinicia.** Há alguns segundos fora do ar.
- **Containers que rodam uma vez e terminam**, como os de migração, precisam que outro dependa deles com `service_completed_successfully`. Sem isso, podem ser vistos como falha.
- **Variável ou digest na linha da imagem** (`${TAG}`, `@sha256:`) não são trocados.
- **Não reinicie nem atualize o painel no meio de uma publicação.** Ela é interrompida, e o projeto pode ficar na versão nova sem conferência.
- A lista mostra até 20 versões, e `latest` fica de fora. Qualquer outra pode ser digitada.

## Imagens privadas

Guarde um token em **Novo projeto**, **Acesso ao GitHub**, como em [Trazer do GitHub](github.md#acesso-ao-github). Ele fica em `/var/lib/projerchestral/config.json`, que só o painel e o root leem.
