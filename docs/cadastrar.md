# Cadastrar projetos

O botão **Novo projeto** cria a pasta, baixa a imagem, sobe o container e, se for público, liga o domínio. Serve para projetos de um container. Para os maiores, escreva o `compose.yaml` à mão, como em [Publicar versões](publicar.md).

## O formulário

| Campo | O que colocar |
|---|---|
| Imagem | Nome completo no GitHub Container Registry, como `ghcr.io/voce/app`. O painel busca as versões |
| Versão | Já vem com a mais nova |
| Nome | Vira o nome da pasta em `/srv/apps` |
| Quem acessa | Veja abaixo |
| Porta do programa | A porta em que ele escuta **dentro** do container. Ele precisa escutar em `0.0.0.0`, e não só em `127.0.0.1` |
| Limite de memória | Passou disso, o container é encerrado e liga de novo |
| Pasta de dados | Caminho dentro do container que deve sobreviver às trocas de versão. O usuário do programa precisa poder escrever nele |
| Variáveis | Uma `CHAVE=valor` por linha. O valor vale exatamente como foi escrito, sem aspas em volta |

## Quem acessa

- **Só eu, pelo Tailscale.** O projeto ganha uma porta a partir da 9001, aberta só no endereço do Tailscale. O link usa `http://`, e o Tailscale criptografa o caminho. Todos os aparelhos da sua tailnet alcançam essa porta.
- **Qualquer pessoa, por um domínio.** O projeto entra na rede do Caddy, que cuida do HTTPS. O domínio precisa apontar para a VPS antes.
- **Ninguém.** Para robôs e tarefas sem página.

## Se algo der errado

O painel só dá o projeto como pronto se o container continuar ligado e, quando há endereço, se a porta aceitar conexão. Se não, ele remove o que criou, mostra o motivo e deixa o formulário preenchido em **Corrigir**. Um volume de dados que já existia com aquele nome é mantido.

O certificado HTTPS é pedido pelo Caddy depois disso, e o painel não acompanha essa parte. Se o site não abrir em um minuto, veja os logs do Caddy.

## Ligar projetos públicos

Opcional, para quem já usa o Caddy em um container. Ele precisa:

1. estar em uma rede do Docker chamada `web`;
2. ter `import /etc/caddy/sites/*.caddy` no Caddyfile;
3. montar `/srv/sites` em `/etc/caddy/sites`.

Se o Caddy já tiver sites em outra pasta, copie os arquivos antes de trocar a montagem. Crie a pasta com:

```bash
sudo install -d -m 2770 -o "$USER" -g projerchestral /srv/sites
```

Confira o nome do container do Caddy em `PROJERCHESTRAL_CADDY`. Só crie a pasta quando o Caddy for usá-la, porque é ela que libera a opção no painel. Depois de criar, reinicie o painel.

## Mudar ou remover depois

O painel ainda não edita nem remove projetos. As variáveis ficam em `/srv/apps/NOME/app.env`. Depois de editar:

```bash
cd /srv/apps/NOME && docker compose up -d
```

Para remover, se for público apague primeiro `/srv/sites/NOME.caddy` e recarregue o Caddy. Depois:

```bash
cd /srv/apps/NOME && docker compose down
```

Apague a pasta em seguida. O volume de dados `NOME_dados` continua no disco até você apagá-lo.

## Projeto de teste

A pasta [`exemplo`](../exemplo) gera a imagem `ghcr.io/murandido/projerchestral-exemplo`, para experimentar o painel. Ela usa a porta `8000`, a pasta de dados `/data` e a variável `MENSAGEM`. Tem as versões `1.0.0`, `1.1.0` e `2.0.0-quebrada`, que cai de propósito.
