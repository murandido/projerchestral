# Cadastrar projetos

Para trazer um projeto de um repositório, com um ou vários containers, veja [Trazer do GitHub](github.md).

Esta página trata de quem já tem a imagem pronta. Em **Novo projeto**, clique em **Usar uma imagem pronta**. O painel cria a pasta, baixa a imagem, sobe o container e, se for público, liga o domínio.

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

1. estar na rede do Docker indicada em `PROJERCHESTRAL_PROXY_NETWORK` (`web`, se nada for dito). Se outros programas já usam essa rede, crie uma só para os projetos do painel, para uns não alcançarem os outros;
2. ter `import /etc/caddy/sites/*.caddy` no Caddyfile;
3. montar `/srv/sites` em `/etc/caddy/sites`.

Se o Caddy já tiver sites em outra pasta, copie os arquivos antes de trocar a montagem. Crie a pasta com:

```bash
sudo install -d -m 2770 -o "$USER" -g projerchestral /srv/sites
```

Confira o nome do container do Caddy em `PROJERCHESTRAL_CADDY`. Só crie a pasta quando o Caddy for usá-la, porque é ela que libera a opção no painel. Depois de criar, reinicie o painel.

## Mudar as variáveis

O botão **Variáveis** mostra só os nomes. Cada valor guardado aparece como `••••••`: deixe assim para manter, escreva outro para trocar, ou apague a linha para tirar a variável. O projeto reinicia, e um projeto parado é ligado. Se ele não subir, as variáveis anteriores voltam.

## Remover

O botão **Remover** desliga o domínio e apaga o container, as imagens e a pasta do projeto. Os dados ficam nos volumes do projeto, como `NOME_dados`, e um projeto novo com o mesmo nome volta a usá-los. Para apagar os dados junto, marque a opção e digite o nome do projeto. Isso não tem volta.

Se você colocou outros arquivos na pasta, eles ficam. O registro do domínio no provedor também fica, e é bom apagá-lo por lá.

Os dois botões só aparecem em projetos criados pelo painel.

## Projeto de teste

A pasta [`exemplo`](../exemplo) gera a imagem `ghcr.io/murandido/projerchestral-exemplo`, para experimentar o painel. Ela usa a porta `8000`, a pasta de dados `/data` e a variável `MENSAGEM`. Tem as versões `1.0.0`, `1.1.0` e `2.0.0-quebrada`, que cai de propósito.
