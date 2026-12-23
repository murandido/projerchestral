# Marca

Regras curtas para o painel e a documentação continuarem com a mesma cara.

![Logo, paleta e letras do Projerchestral](marca.png)

## Ideia

O nome junta *project* e *orchestral*. A logo é um cargueiro que leva containers e, no lugar da carga alta, os tubos de um órgão. Em inglês, *ship* é navio e também é lançar um projeto.

## Logo

| Versão | Arquivo | Quando usar |
|---|---|---|
| Completa | [`logo.svg`](../internal/server/static/logo.svg) | 40 px de largura ou mais |
| Ícone | [`icon.svg`](../internal/server/static/icon.svg) | Aba do navegador, atalho e qualquer uso menor que 40 px |

- O nome se escreve `projerchestral`, em minúsculas, ao lado da logo. Em texto corrido, Projerchestral.
- Deixe em volta um espaço livre de pelo menos a altura de um container do desenho.
- A completa vai sobre Garrafa ou Fundo. Em fundo claro o casco some, então use o ícone.
- Não troque as cores, não incline, não ponha sombra e não use a cor Alerta nela.

## Cores

Os nomes são os mesmos das variáveis em [`style.css`](../internal/server/static/style.css).

| Cor | Código | Uso | Contraste |
|---|---|---|---|
| Garrafa | `#0c2a20` | Fundo principal | |
| Fundo | `#082018` | Área do projeto selecionado e logs | |
| Realce | `#153d2f` | Linha selecionada e mouse em cima | |
| Linha | `#28503f` | Divisórias, só decoração | |
| Borda | `#5c8a76` | Contorno de botões e campos | 3,9 |
| Marfim | `#ecf1e4` | Texto e botão principal | 13,4 |
| Névoa | `#a9c4b4` | Texto de apoio | 8,2 |
| Folha | `#a9d18e` | Medidores da VPS, foco e aba atual | 8,9 |
| Sálvia | `#6fa588` | Barras de memória | 5,4 |
| Latão | `#f0b23c` | Atenção: iniciando ou incompleto | 8,1 |
| Alerta | `#ff7a59` | Problema | 6,0 |

O contraste foi medido contra Garrafa. O mínimo aqui é 4,5 para texto e 3 para contorno de controles.

**Alerta só aparece quando algo está errado.** Não serve para enfeite nem para botão, nem mesmo o de parar. Se tudo está bem, a tela é toda verde.

## Letras

- **Archivo**, um pouco larga nos títulos: títulos, estados, botões e textos.
- **Martian Mono**: o que vem da máquina, ou seja, nomes de projeto e container, números e logs.
- Texto de leitura tem 16 px. O menor tamanho é 13 px, nos medidores do celular.

## Peças

- **Barra em blocos:** blocos de 6 px com 3 px de vão, como containers em fila. Sempre com o número ao lado, porque o bloco arredonda o valor.
- **Cantos retos:** botões, campos e janelas não têm canto arredondado nem sombra.
- **Linha com problema:** a linha inteira fica preenchida com Alerta, com `!` e o estado por escrito.
- **Um botão claro por grupo:** é a ação mais provável. Os outros têm só contorno.
- **Computador primeiro:** lista e projeto lado a lado. Até 900 px de largura, o projeto abre por cima da lista.

## Estados

| Estado | Texto | Visual |
|---|---|---|
| Funcionando | No ar há 3 dias | Texto normal |
| Em transição | Iniciando, 1 de 2 no ar | Latão |
| Problema | `!` Sem resposta, Caiu há 2 h | Linha em Alerta |
| Parado | Parado há 2 h | Nome apagado, sem números |

## Textos

Diretos, sem piada e sem exclamação de festa.

| Use | Evite |
|---|---|
| agenda está sem resposta | Ops! Algo deu errado |
| Parar loja? | Tem certeza que deseja continuar? |
| loja parou | Operação realizada com sucesso! |

O botão diz o que faz, e o aviso depois usa o mesmo verbo.

## Em que isso se apoia

Referências consultadas em resumo, não lidas por inteiro:

- Cor reservada para o que é anormal, sempre com texto ou forma junto: [ABB](https://new.abb.com/power-generation/in-control/01-2016/the-key-to-operator-effectiveness) e [ISA](https://www.isa.org/web/acom/article/the-high-performance-hmi), sobre telas de operação.
- Comprimento é comparado com mais precisão do que ângulo ou área, por isso barras e não rosquinhas: [Cleveland e McGill](https://vis.arc.vt.edu/%7Enpolys/projects/safas/science.pdf) e [Nielsen Norman Group](https://www.nngroup.com/articles/dashboards-preattentive/).
- Fundo escuro tende a cansar mais em letra pequena, por isso o texto maior e o contraste alto: [Nielsen Norman Group](https://www.nngroup.com/articles/dark-mode/).
- Telas simples e de estrutura familiar agradam mais já à primeira vista: [Tuch e outros, 2012](https://research.google/pubs/pub38315/).
- Logo que mostra o que o produto faz tende a funcionar melhor: [Luffarelli e outros, 2019](https://sussex.figshare.com/articles/journal_contribution/Let_the_logo_do_the_talking_the_influence_of_logo_descriptiveness_on_brand_equity/23483705).
