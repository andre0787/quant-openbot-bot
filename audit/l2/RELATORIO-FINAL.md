# Conferência da janela L2 da OKX

Foram verificados **945 de 945** arquivos compactos de dia e ativo. A janela UTC vai de 2026-09-19 a 2026-11-21, com fim exclusivo.

Os checkpoints contêm 2.720.698 cotações válidas de 30 segundos e 271.258 pontos válidos na grade de cinco minutos dos estudos. A ausência de identificadores de sequência afetou 3.212.946.509 de 3.212.946.509 eventos. A checagem de horário e integridade não prova completude de sequência.

| Ativo | Dias | Cotações 30 s | Cotações 5 min | Maior hiato entre eventos | Spread p50 (bps) | Spread p99 (bps) |
|---|---:|---:|---:|---:|---:|---:|
| AAPL | 63 | 181378 | 18082 | 5.660 s | 0.2919 | 1.1949 |
| ARB | 63 | 181384 | 18088 | 2.540 s | 0.5554 | 1.4934 |
| BTC | 63 | 181384 | 18088 | 1.043 s | 0.0123 | 0.0162 |
| ETH | 63 | 181378 | 18082 | 1.063 s | 0.0414 | 0.0575 |
| HYPE | 63 | 181377 | 18081 | 1.840 s | 0.1216 | 0.1628 |
| INJ | 63 | 181377 | 18081 | 3.550 s | 1.3132 | 3.9083 |
| LINK | 63 | 181385 | 18089 | 3.030 s | 0.8311 | 1.1413 |
| NEAR | 63 | 181378 | 18082 | 1.690 s | 2.1983 | 3.3898 |
| NVDA | 63 | 181378 | 18082 | 5.530 s | 0.4603 | 0.7008 |
| PYTH | 63 | 181378 | 18082 | 9.620 s | 3.0340 | 8.8152 |
| SOL | 63 | 181392 | 18096 | 2.098 s | 0.9600 | 1.4233 |
| SUI | 63 | 181377 | 18081 | 2.110 s | 1.0359 | 1.4584 |
| TSLA | 63 | 181377 | 18081 | 9.640 s | 0.2667 | 1.4095 |
| UNI | 63 | 181378 | 18082 | 2.580 s | 1.3772 | 2.1079 |
| XAU | 63 | 181377 | 18081 | 3.510 s | 0.2422 | 0.2802 |

## Estudos estritos

- Pontos elegíveis com cadastro datado integral e cotação observada: **0**.
- Trades no estudo nominal e sob estresse: **0 e 0**.
- Trades nominal/estresse nos três desenhos: **[[0, 0], [0, 0], [0, 0]]**.

A evidência pública não estabelece os intervalos de vigência de tick, lote e mínimo. Com zero pontos elegíveis, o estudo estrito mantém as entradas bloqueadas e não fornece métricas de desempenho. Os resultados anteriores continuam sendo do modelo com spread estimado. Os limites de execução e fontes constam no [relatório do piloto](PILOTO-L2.md).

O manifesto `CHECKPOINTS.sha256` cobre os checkpoints compactos. `coverage-final.json` contém os contadores por ativo.

## Estudo estrito com cadastro derivado do livro

- Intervalos derivados por dia e ativo: **15**, cobrindo os 945 checkpoints.
- Pontos elegíveis com cotação observada e cadastro derivado: **271258**.
- Trades nominal/estresse nos três desenhos: **[[244, 243], [254, 253], [253, 247]]**.

Sensibilidade com lote 2x: 239 e 238 trades, fator de lucro 0.983 nominal e 0.884 no estresse.

| Cenário | PnL líquido | Fator de lucro | Sharpe | Sortino | Calmar | Drawdown | Trades | Aprova |
|---|---:|---:|---:|---:|---:|---:|---:|:---:|
| nominal | 7.877 | 0.9435 | 1.186 | 2.47 | 2.924 | 0.02916 | 244 | não |
| taxas e slippage 2x | -0.8963 | 0.851 | -0.107 | -0.1973 | -0.2771 | 0.03359 | 243 | não |

Tick e lote foram derivados do próprio livro por dia, pelo máximo divisor comum dos preços e das quantidades do topo. É um limite superior verificável, não uma publicação oficial: o mínimo por ordem e o nocional mínimo não constam do arquivo. Os resultados acima não são paridade com o cadastro oficial e mantêm o G8 aberto. Ver [DERIVACAO.md](DERIVACAO.md).
