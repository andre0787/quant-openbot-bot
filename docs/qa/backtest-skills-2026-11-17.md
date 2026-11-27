# Backtest histórico — 2026-11-18T00:23:15Z

Walk-forward: parâmetros escolhidos só no in-sample (70%); out-of-sample nunca usado na escolha. Custos por lado: 0.05% de taxa + 0.02% de slippage; risco por trade 1.0% do equity; alavancagem máxima 3.0x.

Dados: 23 símbolos, 201456 candles de 1h, 0 buracos (<0,1% esperado em séries longas).

## Resultado por família

| família | params | IS ret% | IS Sharpe | OOS ret% | OOS Sharpe | OOS positivos | OOS DD mediano | OOS trades |
|---|---|---|---|---|---|---|---|---|
| ema_trend | `ema50_100_atr2` | 0.25 | 0.12 | -3.00 | -0.32 | 38% | 11.60% | 1729 |
| donchian | `donchian100_atr2` | -0.25 | -0.08 | -1.16 | -0.06 | 41% | 11.93% | 1257 |
| rsi_mean | `rsi14_35_65_atr3` | -4.22 | -0.59 | -3.56 | -1.48 | 17% | 7.31% | 3145 |
| bollinger | `boll20_3.0_atr2` | -0.77 | -0.11 | -2.74 | -0.85 | 28% | 6.63% | 1679 |
| momentum | `mom168_5_atr3` | -1.17 | -0.12 | -0.94 | -0.30 | 45% | 7.07% | 2184 |
| bullish_composite | `bullish_score_thr6.0_exit3.5_atr3` | -2.02 | -1.05 | 1.11 | 0.74 | 61% | 3.84% | 816 |
| dual_confirmation | `dual_xover_ema21_55_atr3` | -3.13 | -0.62 | -1.85 | -0.48 | 36% | 5.86% | 3995 |

## Retorno out-of-sample por símbolo

| símbolo | tf | ema_trend | donchian | rsi_mean | bollinger | momentum | bullish_composite | dual_confirmation | buy&hold |
|---|---|---|---|---|---|---|---|---|---|
| ADA | 1h | 11.6% | 14.2% | -8.7% | -8.8% | 0.3% | 7.0% | -10.6% | -7.0% |
| ADA | 4h | -1.9% | 16.8% | -3.5% | -1.5% | 0.8% | 3.2% | -0.5% | -6.0% |
| ADA | 1d | -4.8% | -11.0% | -1.9% | 0.4% | -4.2% | -2.0% | -2.5% | -9.7% |
| APT | 1h | 10.1% | -2.0% | -8.7% | -4.1% | -4.9% | 2.2% | -8.7% | -19.6% |
| APT | 4h | -8.7% | -2.7% | -3.6% | -3.6% | -3.2% | 1.1% | -2.2% | -20.0% |
| APT | 1d | -4.0% | -6.0% | -0.9% | 0.0% | -3.7% | -4.0% | -1.0% | -21.2% |
| ARB | 1h | 7.5% | 6.5% | -4.9% | -3.5% | -5.4% | 11.3% | -2.6% | 71.4% |
| ARB | 4h | 15.5% | 17.1% | -1.4% | -4.3% | 12.6% | 6.5% | 2.8% | 71.1% |
| ARB | 1d | -9.7% | -5.3% | -7.0% | -2.7% | -3.3% | 6.2% | 1.1% | 72.3% |
| ATOM | 1h | -19.9% | -24.8% | -11.7% | 0.9% | -18.3% | 4.8% | -1.9% | 0.8% |
| ATOM | 4h | -3.0% | 5.5% | -2.1% | -0.4% | -2.5% | 0.5% | -4.5% | 1.4% |
| ATOM | 1d | -6.0% | -10.0% | 4.0% | 3.4% | -5.2% | -1.4% | -3.0% | 0.9% |
| AVAX | 1h | -12.5% | 8.9% | 0.7% | -5.7% | -3.5% | 11.1% | -17.0% | 12.4% |
| AVAX | 4h | 10.2% | 13.1% | 4.1% | 2.3% | 4.4% | -1.7% | -0.3% | 12.7% |
| AVAX | 1d | -8.7% | -6.8% | -1.6% | -0.8% | -2.5% | 1.8% | 0.3% | 11.8% |
| BCH | 1h | -1.8% | -2.5% | -4.7% | -17.0% | -1.4% | 4.5% | -6.5% | -1.0% |
| BCH | 4h | -3.9% | -11.9% | -5.2% | -10.5% | -4.2% | 9.2% | -1.2% | -1.4% |
| BCH | 1d | -3.2% | -6.6% | 2.6% | 2.7% | 1.9% | -0.3% | -2.2% | -4.1% |
| BNB | 1h | 11.1% | -3.8% | -18.1% | -10.1% | -2.1% | 1.2% | -15.0% | 3.8% |
| BNB | 4h | 10.4% | 9.8% | -6.2% | -3.7% | 12.6% | 2.6% | 2.0% | 3.8% |
| BNB | 1d | -5.9% | -0.6% | -3.5% | -4.0% | -1.1% | 0.7% | 1.3% | -0.3% |
| BTC | 1h | -11.0% | 16.7% | -16.6% | -14.9% | 3.5% | 9.3% | -14.2% | 0.4% |
| BTC | 4h | 6.0% | 21.8% | -2.6% | -11.2% | 1.2% | -1.0% | 5.0% | 1.5% |
| BTC | 1d | -6.4% | -8.8% | -0.5% | -1.5% | -0.4% | -0.7% | 0.5% | 0.2% |
| DOGE | 1h | -5.9% | 12.9% | -8.8% | -3.1% | 11.4% | 11.5% | -8.6% | -16.1% |
| DOGE | 4h | 3.9% | 10.8% | -6.1% | -13.2% | 0.6% | -2.1% | 0.6% | -15.5% |
| DOGE | 1d | -6.0% | -1.2% | -1.6% | -1.4% | -1.9% | -1.4% | -1.4% | -16.0% |
| DOT | 1h | -10.2% | -1.4% | -2.8% | 4.4% | 0.1% | 12.2% | -12.6% | -5.2% |
| DOT | 4h | -1.3% | -0.0% | -5.4% | -0.3% | 1.9% | 1.9% | 1.1% | -5.0% |
| DOT | 1d | -4.8% | -9.9% | 1.2% | 3.2% | -1.0% | -2.6% | 0.7% | -6.2% |
| ETH | 1h | 1.4% | -2.1% | -11.6% | -4.0% | 3.0% | 3.6% | -12.3% | -5.0% |
| ETH | 4h | 26.5% | 27.6% | 1.4% | -6.3% | 7.4% | -2.6% | 4.1% | -4.1% |
| ETH | 1d | -6.0% | -7.2% | -2.4% | -1.3% | -1.8% | 0.6% | 1.9% | -5.4% |
| INJ | 1h | -27.7% | -22.1% | -13.4% | -3.4% | -12.5% | 13.7% | -18.0% | 49.6% |
| INJ | 4h | -0.9% | -8.6% | -0.7% | 2.6% | 0.1% | -0.8% | -2.0% | 49.4% |
| INJ | 1d | 4.5% | 4.5% | 3.6% | 0.0% | 4.2% | -3.7% | -4.5% | 35.8% |
| LINK | 1h | 11.3% | 35.0% | -10.0% | -7.6% | 10.2% | 13.8% | -4.7% | 10.4% |
| LINK | 4h | 12.6% | -0.6% | -4.2% | -1.6% | 8.4% | 5.6% | 0.9% | 10.3% |
| LINK | 1d | -6.7% | -6.7% | -1.6% | 0.0% | -1.7% | -0.6% | 3.1% | 8.0% |
| LTC | 1h | 24.8% | 20.4% | -15.9% | -6.4% | -5.4% | 9.9% | -2.6% | -0.7% |
| LTC | 4h | 19.1% | 13.0% | -7.6% | -3.4% | 8.3% | 0.1% | 5.1% | -0.8% |
| LTC | 1d | -3.9% | -6.9% | -4.1% | 0.6% | -2.3% | 1.1% | 2.3% | -2.1% |
| NEAR | 1h | -11.7% | -18.3% | 3.1% | 3.4% | 0.9% | -4.6% | -5.7% | 97.9% |
| NEAR | 4h | 19.6% | 16.1% | -5.9% | 0.2% | 12.3% | 5.9% | -2.7% | 98.0% |
| NEAR | 1d | 4.7% | 8.6% | -8.3% | -8.2% | 8.6% | 14.3% | 16.0% | 86.7% |
| OP | 1h | -7.7% | -20.3% | -10.6% | -8.4% | -5.0% | 5.9% | -8.0% | -7.2% |
| OP | 4h | -7.5% | -2.7% | -0.2% | -3.1% | 1.4% | 2.1% | -1.2% | -7.5% |
| OP | 1d | -9.3% | -10.7% | -0.4% | -0.3% | -2.8% | -6.5% | -1.9% | -9.0% |
| PEPE | 1h | -23.0% | -1.9% | -6.0% | -3.8% | -8.0% | 6.8% | 1.8% | 40.8% |
| PEPE | 4h | -9.0% | -13.7% | -2.1% | -6.9% | -9.0% | 6.6% | 4.5% | 41.0% |
| PEPE | 1d | -1.3% | -6.0% | -1.8% | 0.4% | -9.2% | -2.6% | -3.3% | 38.5% |
| SEI | 1h | 26.5% | 27.5% | -8.5% | -2.2% | 15.0% | 9.3% | -11.8% | -6.8% |
| SEI | 4h | 1.9% | 3.2% | -4.7% | 1.8% | 0.6% | 11.1% | 2.5% | -6.6% |
| SEI | 1d | -9.8% | -11.0% | -2.8% | 0.3% | 0.3% | -2.3% | 2.3% | -8.2% |
| SOL | 1h | 37.2% | 30.4% | -12.7% | -8.3% | 17.2% | 13.6% | -10.6% | -2.5% |
| SOL | 4h | 35.8% | 21.8% | -6.8% | -10.4% | 10.7% | -2.1% | 7.6% | -1.7% |
| SOL | 1d | -10.0% | -10.0% | -4.7% | -3.6% | -3.3% | -0.6% | 4.9% | -3.5% |
| SUI | 1h | 17.8% | 1.9% | -7.5% | -10.5% | 7.2% | 7.0% | -12.9% | 5.2% |
| SUI | 4h | -1.6% | 6.3% | 0.7% | 0.4% | -1.6% | 3.3% | -0.9% | 5.5% |
| SUI | 1d | -9.5% | -7.6% | -1.5% | -0.6% | -1.4% | -2.0% | 1.7% | 4.1% |
| TIA | 1h | 7.2% | -1.1% | -8.1% | 1.4% | -0.1% | 0.8% | -17.9% | 12.2% |
| TIA | 4h | 0.9% | 5.4% | -2.3% | -4.2% | 0.1% | -0.0% | -1.8% | 12.4% |
| TIA | 1d | -5.7% | -2.0% | 2.5% | 1.4% | -5.3% | 0.4% | -1.4% | 8.1% |
| TRX | 1h | -40.0% | -31.8% | -24.3% | -8.0% | -6.2% | -10.6% | -47.2% | -7.2% |
| TRX | 4h | -15.4% | -21.6% | 0.6% | 4.3% | -0.9% | -3.1% | -3.9% | -7.1% |
| TRX | 1d | -0.1% | -1.2% | 2.1% | 1.9% | -0.0% | -0.3% | -1.9% | -7.7% |
| XRP | 1h | 2.3% | 27.9% | -16.0% | -14.2% | 9.8% | 5.1% | -4.3% | -10.4% |
| XRP | 4h | -1.4% | 4.0% | -5.0% | -4.4% | -1.3% | -2.6% | 1.1% | -9.8% |
| XRP | 1d | -3.0% | -0.3% | -1.8% | -1.6% | -1.9% | -1.8% | -1.1% | -11.0% |

## Momentum cross-sectional (ranking entre moedas)

Hipótese: comprar a 1 moeda com maior retorno nos 90 dias anteriores, peso igual, rebalanceamento a cada 14 dias, sem alavancagem, só comprado. Parâmetros escolhidos pelo Sharpe in-sample. No out-of-sample a medição começa na data de corte, mas o primeiro ranking usa o histórico anterior (warmup), como um operador teria naquele dia.

| janela | retorno | CAGR | Sharpe | max DD | exposição | rebalances | benchmark equal-weight | BTC |
|---|---|---|---|---|---|---|---|---|
| in-sample | 23.23% | 34.69% | 0.80 | 39.01% | 62% | 12 | -52.24% | -32.84% |
| out-of-sample | -8.50% | -25.54% | 0.23 | 50.26% | 87% | 7 | 8.67% | 1.45% |

## Robustez (diagnóstico, não usado para escolher)

| cenário | estratégia | params | OOS ret% | OOS Sharpe | positivos | OOS trades |
|---|---|---|---|---|---|---|
| zero_cost | ema_trend | `ema50_200_atr2` | -1.01 | -0.12 | 46% | 1345 |
| zero_cost | donchian | `donchian100_atr3` | -0.03 | 0.08 | 49% | 979 |
| zero_cost | rsi_mean | `rsi7_25_75_atr2` | -2.48 | -0.92 | 26% | 4283 |
| zero_cost | bollinger | `boll20_3.0_atr2` | -0.89 | -0.28 | 36% | 1674 |
| zero_cost | momentum | `mom168_5_atr3` | 0.59 | 0.20 | 54% | 2184 |
| zero_cost | bullish_composite | `bullish_score_thr6.0_exit3.5_atr3` | 1.84 | 0.87 | 62% | 815 |
| zero_cost | dual_confirmation | `dual_xover_ema9_50_atr2` | 0.46 | 0.20 | 55% | 4511 |
| zero_cost | portfolio | — | -8.06 | 0.25 | — | 7 rebalances |
| split_50_50 | ema_trend | `ema9_200_atr2` | -0.53 | 0.01 | 49% | 2691 |
| split_50_50 | donchian | `donchian100_atr3` | -0.98 | -0.07 | 45% | 1430 |
| split_50_50 | rsi_mean | `rsi14_25_75_atr2` | -3.83 | -1.24 | 19% | 2320 |
| split_50_50 | bollinger | `boll20_3.0_atr2` | -2.52 | -0.88 | 23% | 2432 |
| split_50_50 | momentum | `mom72_5_atr3` | -1.84 | -0.21 | 43% | 4480 |
| split_50_50 | bullish_composite | `bullish_score_thr6.0_exit3.5_atr3` | -0.34 | -0.02 | 49% | 1323 |
| split_50_50 | dual_confirmation | `dual_xover_ema21_55_atr3` | -2.28 | -0.51 | 36% | 6510 |
| split_50_50 | portfolio | — | -49.18 | -0.95 | — | 12 rebalances |

## Metodologia e limitações

- Dados: 1 ano de candles horários da OKX, 23 pares perpétuos em USDT; TON ficou de fora porque a OKX não devolve histórico para ele. Símbolos que hoje existem na exchange: há viés de sobrevivência.
- Execução: decisão no fechamento do candle, entrada/saída na abertura seguinte; taxa taker e slippage em cada lado; stop intrabar preenchido no stop ou na abertura quando há gap; nenhuma entrada no mesmo candle em que o stop dispara.
- Sizing: risco fixo de 1% do equity pela distância do stop, teto de 3x de alavancagem; sem compounding intra-trade e sem posições simultâneas por moeda.
- Seleção: ~48 combinações de parâmetros por família e 60 combinações de portfólio, escolhidas pelo in-sample. Testar muitas hipóteses aumenta a chance de uma delas parecer boa por sorte; por isso o out-of-sample é a única evidência considerada.
- Não modelado: funding de perpétuos, impacto de mercado, fila/parcial de execução, empréstimo, impostos e falhas de exchange. Os números são um limite superior otimista.
- Um único corte temporal (70/30) e um único ano; o diagnóstico de 50/50 mostra o quanto o resultado depende do período.

## Conclusão honesta

Candidata entre as famílias técnicas: `bullish_composite` (bullish_score_thr6.0_exit3.5_atr3). Mediana OOS 1.11% por símbolo, 61% dos símbolos positivos, Sharpe OOS 0.74, pior drawdown 10.69%. Buy&hold mediano no mesmo período: -0.80%. O momentum cross-sectional não passou no critério (Sharpe OOS acima de 0,5 e retorno acima do benchmark). Ainda é hipótese, não garantia: próximo passo é demo com tamanho mínimo.
