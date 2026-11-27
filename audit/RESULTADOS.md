# Estudo PAPER com parâmetros congelados

**Validação reprovada no nominal e no estresse.** Os dois cenários alcançaram 100 trades e drawdown abaixo de 10%. O fator de lucro ficou abaixo de 1,25 e Sharpe abaixo de 1. O Sortino também ficou abaixo de 1,5.

A configuração congelada foi **origem**. Nenhuma variante elegível passou nos dois cenários de desenvolvimento. O motor preservou a regra de reversão da estratégia de origem.

O cenário congelado usa um único estado PAPER e US$ 1.000. A comparação com os dois estados independentes está em [REVISAO-TOPOLOGIA.md](REVISAO-TOPOLOGIA.md).

## Método e dados

- Aquecimento de 1 a 19 de setembro de 2026. Desenvolvimento de 19 de setembro a 17 de outubro UTC, com duas sub-janelas divididas em 3 de outubro. Validação final independente de 17 de outubro a 21 de novembro UTC. Limites finais exclusivos. Cada simulação começa com US$ 1.000 em caixa.
- O replay e o PAPER chamam a mesma avaliação de candles fechados e a mesma transição de carteira. Os sinais de 1h, 2h e 4h só usam barras disponíveis no horário UTC de decisão. O preço executável parte da seguinte observação pública e incorpora spread, slippage, tick e lote. A proteção e o drawdown são observados a cada cinco minutos. Uma observação depois de cruzar o stop usa o preço observado com slippage e arredondamento adverso.
- As taxas e o slippage nominais usam os parâmetros PAPER de 0,05% e 0,02% por perna. No estresse passam a 0,10% e 0,04%. A reserva de funding usa a taxa e o intervalo disponíveis na decisão. O replay aplica a taxa da última liquidação estritamente anterior como estimativa da próxima. O caixa usa as liquidações observadas e o fechamento da marca na fronteira de cada evento.
- O spread simulado por ativo usa o percentil 75 de amostras L2 de 10, 12 e 17 de setembro, com piso de 1 ponto-base. Aplica-se o dobro fora da sessão de referência do subjacente para ações e ouro. Os contratos da OKX são perpétuos com negociação contínua. Os horários da sessão regular das ações seguem Nova York. Para ouro, o modelo usa a janela semanal de futuros e a pausa diária das 17h às 18h em Nova York. Essa classificação informa o spread simulado e preserva os preços e gaps observados.
- PnL líquido inclui saídas, taxas, funding e marcação das posições abertas a um preço líquido de saída estimado. Fator de lucro agrega parciais, funding e saída final por posição, usando só posições concluídas. Sharpe e Sortino usam retornos diários UTC e anualização por 365 dias. Calmar divide o retorno anualizado pelo drawdown máximo observado na grade de cinco minutos. Nas contribuições, a referência de capital é a carteira de US$ 1.000, compartilhada.
- As estratégias de tendência só concorrem quando há regime de tendência. Squeeze e Liquidity Sweep também podem concorrer em compressão ou lateralidade. Picos de ATR bloqueiam novas entradas locais e o regime de BTC 4h controla os tetos de margem da carteira. Não se supõe liquidez a qualquer tamanho.
- A grade de execução depende de preços de abertura de candles de um minuto amostrados a cada cinco minutos. O bid/ask completo, a sequência dentro do intervalo e a evolução histórica de tick e lote continuam sem cobertura. O universo começa nos 15 nomes homologados informados hoje e exige contrato negociável na data, a partir da listagem e da presença de dados. Esse recorte valida disponibilidade dos 15 nomes e deixa em aberto o viés de seleção decorrente da homologação atual. Os cortes quantitativos são descritivos desta janela e deste modelo.
- Fontes primárias. [API e arquivos históricos OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-historical-market-data), [perpétuos de ações](https://www.okx.com/en-us/help/stock-perpetuals), [perpétuos de commodities](https://www.okx.com/en-us/help/commodity-perpetuals).

## Validação final da carteira

| Grupo | Custos | PnL líquido USD | Sharpe | Sortino | Calmar | Fator de lucro | Drawdown | Trades | Abertas | Cortes |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| Carteira | Nominal | -19,67 | -2,06 | -3,11 | -3,17 | 0,64 | 5,90% | 288 | 15 | Reprovou |
| Carteira | Estresse | -29,46 | -3,16 | -4,44 | -4,10 | 0,58 | 6,53% | 290 | 15 | Reprovou |

## Contribuições por livro

| Grupo | Custos | PnL líquido USD | Sharpe | Sortino | Calmar | Fator de lucro | Drawdown | Trades | Abertas | Cortes |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| directional | Nominal | -27,26 | -3,29 | -4,46 | -4,38 | 0,64 | 5,71% | 281 | 14 | Reprovou |
| eth | Nominal | 7,59 | 3,75 | 7,76 | 14,82 | 0,55 | 0,55% | 7 | 1 | Reprovou |
| directional | Estresse | -36,52 | -4,51 | -5,70 | -5,11 | 0,58 | 6,29% | 283 | 14 | Reprovou |
| eth | Estresse | 7,05 | 3,43 | 6,89 | 12,79 | 0,48 | 0,59% | 7 | 1 | Reprovou |

## Contribuições por ativo

| Grupo | Custos | PnL líquido USD | Sharpe | Sortino | Calmar | Fator de lucro | Drawdown | Trades | Abertas | Cortes |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| AAPL-USDT-SWAP | Nominal | -2,07 | -3,47 | -3,96 | -6,30 | 0,43 | 0,34% | 21 | 1 | Reprovou |
| ARB-USDT-SWAP | Nominal | -3,79 | -2,77 | -3,54 | -6,03 | 0,58 | 0,64% | 16 | 1 | Reprovou |
| BTC-USDT-SWAP | Nominal | 1,26 | 1,66 | 3,15 | 5,09 | 1,02 | 0,26% | 18 | 1 | Reprovou |
| ETH-USDT-SWAP | Nominal | 6,71 | 3,18 | 6,18 | 10,10 | 0,58 | 0,71% | 15 | 1 | Reprovou |
| HYPE-USDT-SWAP | Nominal | -3,24 | -3,68 | -4,39 | -7,29 | 0,51 | 0,46% | 21 | 1 | Reprovou |
| INJ-USDT-SWAP | Nominal | -8,01 | -6,07 | -6,37 | -7,53 | 0,34 | 1,07% | 23 | 1 | Reprovou |
| LINK-USDT-SWAP | Nominal | -3,76 | -3,00 | -3,91 | -4,79 | 0,39 | 0,80% | 19 | 1 | Reprovou |
| NEAR-USDT-SWAP | Nominal | 3,25 | 3,17 | 5,33 | 8,44 | 1,70 | 0,41% | 15 | 1 | Reprovou |
| NVDA-USDT-SWAP | Nominal | 3,88 | 3,31 | 6,11 | 12,05 | 1,72 | 0,34% | 18 | 1 | Reprovou |
| PYTH-USDT-SWAP | Nominal | -11,54 | -8,03 | -8,31 | -8,65 | 0,32 | 1,32% | 28 | 1 | Reprovou |
| SOL-USDT-SWAP | Nominal | 5,83 | 3,50 | 6,32 | 14,44 | 1,89 | 0,43% | 17 | 1 | Reprovou |
| SUI-USDT-SWAP | Nominal | -5,05 | -4,53 | -5,63 | -5,85 | 0,29 | 0,88% | 20 | 1 | Reprovou |
| TSLA-USDT-SWAP | Nominal | -0,89 | -0,84 | -1,27 | -2,38 | 0,71 | 0,39% | 22 | 1 | Reprovou |
| UNI-USDT-SWAP | Nominal | -3,73 | -3,36 | -4,21 | -4,09 | 0,42 | 0,94% | 18 | 1 | Reprovou |
| XAU-USDT-SWAP | Nominal | 1,49 | 3,54 | 7,17 | 16,23 | 1,73 | 0,10% | 17 | 1 | Reprovou |
| AAPL-USDT-SWAP | Estresse | -2,92 | -4,69 | -5,19 | -7,31 | 0,31 | 0,41% | 22 | 1 | Reprovou |
| ARB-USDT-SWAP | Estresse | -4,19 | -3,05 | -3,86 | -6,54 | 0,55 | 0,66% | 16 | 1 | Reprovou |
| BTC-USDT-SWAP | Estresse | 0,73 | 1,00 | 1,72 | 2,49 | 0,85 | 0,31% | 18 | 1 | Reprovou |
| ETH-USDT-SWAP | Estresse | 5,93 | 2,77 | 5,23 | 8,27 | 0,51 | 0,77% | 15 | 1 | Reprovou |
| HYPE-USDT-SWAP | Estresse | -3,73 | -4,19 | -4,88 | -7,82 | 0,47 | 0,49% | 21 | 1 | Reprovou |
| INJ-USDT-SWAP | Estresse | -8,99 | -6,84 | -7,02 | -8,07 | 0,29 | 1,11% | 23 | 1 | Reprovou |
| LINK-USDT-SWAP | Estresse | -5,57 | -4,60 | -5,61 | -6,56 | 0,28 | 0,86% | 20 | 1 | Reprovou |
| NEAR-USDT-SWAP | Estresse | 3,01 | 2,94 | 4,86 | 7,67 | 1,62 | 0,41% | 15 | 1 | Reprovou |
| NVDA-USDT-SWAP | Estresse | 3,17 | 2,70 | 4,86 | 9,81 | 1,47 | 0,34% | 18 | 1 | Reprovou |
| PYTH-USDT-SWAP | Estresse | -12,09 | -8,34 | -8,52 | -8,69 | 0,31 | 1,37% | 28 | 1 | Reprovou |
| SOL-USDT-SWAP | Estresse | 5,12 | 3,06 | 5,36 | 12,47 | 1,75 | 0,44% | 17 | 1 | Reprovou |
| SUI-USDT-SWAP | Estresse | -5,59 | -5,01 | -6,09 | -6,17 | 0,26 | 0,92% | 20 | 1 | Reprovou |
| TSLA-USDT-SWAP | Estresse | -1,34 | -1,27 | -1,90 | -3,25 | 0,66 | 0,43% | 22 | 1 | Reprovou |
| UNI-USDT-SWAP | Estresse | -4,06 | -3,64 | -4,52 | -4,32 | 0,40 | 0,96% | 18 | 1 | Reprovou |
| XAU-USDT-SWAP | Estresse | 1,07 | 2,42 | 4,38 | 9,32 | 1,46 | 0,12% | 17 | 1 | Reprovou |

## Contribuições por estratégia

| Grupo | Custos | PnL líquido USD | Sharpe | Sortino | Calmar | Fator de lucro | Drawdown | Trades | Abertas | Cortes |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| Donchian 20/10 | Nominal | -7,31 | -6,82 | -7,83 | -7,08 | 0,01 | 1,04% | 10 | 2 | Reprovou |
| Donchian 40/20 | Nominal | -1,53 | -4,16 | -4,18 | -6,59 | 0,03 | 0,24% | 3 | 0 | Reprovou |
| Donchian 40/20 + Momentum | Nominal | -0,54 | -1,50 | -1,69 | -4,89 | 0,48 | 0,11% | 2 | 0 | Reprovou |
| Donchian 55/20 ATR 3.0 | Nominal | -2,74 | -2,09 | -2,61 | -4,58 | 0,42 | 0,62% | 16 | 2 | Reprovou |
| EMA Trend 9/100 | Nominal | -0,29 | -0,23 | -0,32 | -0,69 | 0,97 | 0,43% | 28 | 0 | Reprovou |
| ETH Alavancado | Nominal | 7,59 | 3,75 | 7,76 | 14,82 | 0,55 | 0,55% | 7 | 1 | Reprovou |
| Liquidity Sweep (OpenMarket) | Nominal | -6,82 | -2,86 | -4,19 | -6,88 | 0,76 | 1,00% | 125 | 1 | Reprovou |
| Momento composto 6,5 | Nominal | 2,25 | 1,83 | 3,55 | 5,46 | 0,88 | 0,43% | 17 | 2 | Reprovou |
| SOL Especialista Breakout | Nominal | 5,86 | 3,56 | 6,52 | 14,50 | 2,08 | 0,43% | 11 | 0 | Reprovou |
| True Squeeze Fire (Ignição Precoce) | Nominal | -16,14 | -3,58 | -4,72 | -4,46 | 0,48 | 3,50% | 69 | 7 | Reprovou |
| Donchian 20/10 | Estresse | -8,25 | -8,95 | -8,68 | -7,83 | 0,00 | 1,06% | 10 | 1 | Reprovou |
| Donchian 40/20 | Estresse | -1,63 | -4,36 | -4,37 | -6,79 | 0,00 | 0,25% | 3 | 0 | Reprovou |
| Donchian 40/20 + Momentum | Estresse | -0,58 | -1,59 | -1,78 | -5,14 | 0,45 | 0,12% | 2 | 0 | Reprovou |
| Donchian 55/20 ATR 3.0 | Estresse | -3,13 | -2,39 | -2,94 | -5,05 | 0,39 | 0,64% | 16 | 2 | Reprovou |
| EMA Trend 9/100 | Estresse | -1,32 | -1,04 | -1,35 | -2,62 | 0,86 | 0,52% | 29 | 0 | Reprovou |
| ETH Alavancado | Estresse | 7,05 | 3,43 | 6,89 | 12,79 | 0,48 | 0,59% | 7 | 1 | Reprovou |
| Liquidity Sweep (OpenMarket) | Estresse | -11,51 | -4,59 | -6,05 | -9,50 | 0,62 | 1,20% | 126 | 1 | Reprovou |
| Momento composto 6,5 | Estresse | 0,58 | 0,58 | 0,89 | 1,31 | 0,82 | 0,47% | 17 | 1 | Reprovou |
| SOL Especialista Breakout | Estresse | 5,36 | 3,25 | 5,79 | 13,07 | 1,94 | 0,44% | 11 | 0 | Reprovou |
| True Squeeze Fire (Ignição Precoce) | Estresse | -16,05 | -3,41 | -4,59 | -4,31 | 0,45 | 3,60% | 69 | 9 | Reprovou |

## Comparações no desenvolvimento

| Grupo | Custos | PnL líquido USD | Sharpe | Sortino | Calmar | Fator de lucro | Drawdown | Trades | Abertas | Cortes |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| origem | Nominal | -19,11 | -3,87 | -5,04 | -7,69 | 0,75 | 2,89% | 240 | 10 | Reprovou |
| origem | Estresse | -26,73 | -5,59 | -6,70 | -8,36 | 0,66 | 3,56% | 233 | 10 | Reprovou |
| controle: reversão de qualquer estratégia | Nominal | -15,67 | -3,73 | -4,40 | -7,77 | 0,81 | 2,39% | 397 | 10 | Reprovou |
| controle: reversão de qualquer estratégia | Estresse | -25,26 | -6,05 | -6,57 | -8,90 | 0,71 | 3,19% | 393 | 10 | Reprovou |
| experimento: ETH sai no neutro | Nominal | -15,41 | -3,14 | -4,24 | -7,32 | 0,80 | 2,50% | 241 | 10 | Reprovou |
| experimento: ETH sai no neutro | Estresse | -23,02 | -4,84 | -6,00 | -8,26 | 0,70 | 3,17% | 234 | 10 | Reprovou |
| sem Liquidity Sweep | Nominal | -10,48 | -1,90 | -2,76 | -5,54 | 0,79 | 2,32% | 134 | 9 | Reprovou |
| sem Liquidity Sweep | Estresse | -13,97 | -2,56 | -3,60 | -6,43 | 0,73 | 2,60% | 133 | 9 | Reprovou |
| candle adicional | Nominal | -35,29 | -8,75 | -8,49 | -8,28 | 0,51 | 4,52% | 166 | 11 | Reprovou |
| candle adicional | Estresse | -39,49 | -9,64 | -9,06 | -8,40 | 0,47 | 4,87% | 165 | 11 | Reprovou |
| cooldown após stop 4h | Nominal | -10,44 | -2,67 | -3,59 | -6,20 | 0,81 | 2,06% | 214 | 10 | Reprovou |
| cooldown após stop 4h | Estresse | -16,27 | -4,21 | -5,21 | -7,31 | 0,75 | 2,63% | 211 | 10 | Reprovou |
| ETH teto 1x | Nominal | -17,70 | -3,83 | -4,90 | -8,28 | 0,76 | 2,51% | 240 | 10 | Reprovou |
| ETH teto 1x | Estresse | -25,15 | -5,63 | -6,61 | -8,93 | 0,67 | 3,16% | 233 | 10 | Reprovou |
| ETH teto 2x | Nominal | -18,07 | -3,85 | -4,95 | -8,12 | 0,76 | 2,61% | 240 | 10 | Reprovou |
| ETH teto 2x | Estresse | -25,56 | -5,64 | -6,65 | -8,77 | 0,66 | 3,27% | 233 | 10 | Reprovou |
| ETH teto 3x | Nominal | -18,44 | -3,87 | -4,99 | -7,97 | 0,76 | 2,70% | 240 | 10 | Reprovou |
| ETH teto 3x | Estresse | -25,98 | -5,63 | -6,68 | -8,63 | 0,66 | 3,37% | 233 | 10 | Reprovou |
| somente ETH dedicado | Nominal | -4,45 | -3,65 | -5,19 | -7,30 | 0,27 | 0,77% | 7 | 1 | Reprovou |
| somente ETH dedicado | Estresse | -4,99 | -4,02 | -5,55 | -7,82 | 0,23 | 0,81% | 7 | 1 | Reprovou |
| sem ETH dedicado | Nominal | -17,84 | -3,91 | -4,99 | -8,68 | 0,76 | 2,41% | 241 | 10 | Reprovou |
| sem ETH dedicado | Estresse | -25,31 | -5,75 | -6,71 | -9,25 | 0,67 | 3,07% | 234 | 10 | Reprovou |

## Leitura das comparações

- Contribuição marginal da Liquidity Sweep nominal de US$ -8,63. A comparação representa a carteira com a estratégia ativa menos a carteira com ela desativada. Inclui disputa por vagas e risco.
- Contribuição marginal da Liquidity Sweep sob estresse de US$ -12,76. A comparação representa a carteira com a estratégia ativa menos a carteira com ela desativada. Inclui disputa por vagas e risco.
- O controle que aceitava reversão de qualquer estratégia encerrou mais posições no desenvolvimento. O experimento de saída no neutro alterou apenas a variante dedicada de ETH. Ambos ficaram fora da seleção operacional.
- A confirmação pelo candle adicional reduziu a amostra e piorou o PnL em ambos os cenários. O cooldown de quatro horas reduziu a perda no desenvolvimento e continuou abaixo dos cortes.
- A comparação de tetos 1x, 2x, 3x e 5x usa o mesmo orçamento agregado. O menor teto reduziu a perda na janela anterior. No teste final, o livro dedicado registrou resultado marcado positivo, com apenas sete posições concluídas e fator de lucro abaixo de 1,25 nos dois cenários.
- Foram observados 12 sinais de outro livro com exposição ETH ainda aberta no desenvolvimento nominal, e 76 no teste final nominal. Um único estado PAPER aplica a restrição ao ativo. As simulações dos livros isolados partem cada uma com US$ 1.000 para medir a disputa. A soma dessas simulações duplicaria o capital de referência.

## Cobertura dos dados

| Contrato | Candles 1h | Horas ausentes | Preços de proteção | Pontos ausentes | Liquidações | Sem marca no replay | Cotações L2 | Spread p75 bps |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| BTC-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 1224 | 0,0131 |
| ETH-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 722 | 0,0414 |
| SOL-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 1737 | 1,0146 |
| SUI-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 3317 | 1,3799 |
| UNI-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 2887 | 1,6639 |
| LINK-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 4426 | 0,8682 |
| ARB-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 1142 | 0,7155 |
| HYPE-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 2212 | 0,1276 |
| XAU-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 8290 | 0,2295 |
| TSLA-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 16610 | 0,2771 |
| NVDA-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 11447 | 0,4630 |
| NEAR-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 3997 | 4,2427 |
| AAPL-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 26002 | 0,3146 |
| INJ-USDT-SWAP | 1944 | 0 | 18144 | 0 | 243 | 0 | 11335 | 1,8275 |
| PYTH-USDT-SWAP | 1944 | 0 | 18144 | 0 | 486 | 0 | 19720 | 3,9177 |

O JSON compactado inclui curvas diárias, encerramentos, funding, partições anteriores e resultados completos. O manifesto registra os hashes dos dados, das amostras L2 e dos parâmetros.
