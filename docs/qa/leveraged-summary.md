# Bullish Composite alavancado — 88 pares

**Janela:** 19/11/2025 → 19/11/2026 (1 ano de candles OKX, 1h e 4h)
**Sizing:** margem isolada de $10 · até 5 posições simultâneas · alavancagem = 1/(1,5 × stop% + 0,5%), teto 20x · stop sempre antes da liquidação (perda no stop ≈ 67% da margem) · caixa $1.000
**Custos:** 0,05% de taxa + 0,02% de slippage por ponta

## Resultado

| | 4 horas | 1 hora |
|---|---|---|
| Protocolo estrito 70/30 (IS → OOS) | +$259 → **+$72 (+7,2%)** | −$41 → **−$148** |
| Walk-forward, 8 meses, sem look-ahead | **+$88**, 5/8 meses positivos | −$435, 3/8 |
| Drawdown OOS | 13,8% | 19,1% |

- **4h:** 211 trades, acerto 29,4%, profit factor 1,16, alavancagem média 8,6x, zero liquidações.
- **1h:** 877 trades no OOS e $82,56 só de custos — o giro consome o sinal. Nenhuma das 128 combinações fechou o primeiro semestre positiva.

## Configuração recomendada (4h)

`long_short_thr6.5_exit3.5_atr2.5_ema200_liqx1.5_cd6_lev20`

Entradas long e short, score ≥ 6,5, saída quando o score cai a 3,5, stop de 2,5×ATR, filtro de EMA200, folga k=1,5, cooldown de 6 barras, teto de 20x.

- 9/11 meses positivos, +$298,71 somados, pior mês −$93,10, OOS +11,2% com DD 12,9%.
- **Ressalva:** foi escolhida com todos os meses na tela; esse número é otimista. A leitura válida é o walk-forward (5/8 meses, +$88, mediana +$16, pior −$86).

## Alavancagem no mesmo sinal (OOS 4h)

| Cenário | PnL | Drawdown |
|---|---|---|
| 1x fixo | +$6 | 1,9% |
| 3x fixo | +$18 | 5,6% |
| 5x fixo | +$30 | 9,0% |
| 10x fixo | +$165 | 10,5% |
| pelo stop, k=2 | +$91 | 10,1% |
| pelo stop, k=3 | +$67 | 7,2% |
| pelo stop, k=1,5 (recomendada) | +$112 | 12,9% |

O 10x fixo rendeu mais nesta janela porque o filtro de stop-antes-da-liquidação descartou 8 entradas e mudou a amostra — não é recomendação.

## O que não está provado

- 5/8 meses positivos dá p ≈ 0,36: aproximadamente uma em cada três séries de moedas justas produziria isso.
- Só um ano de dados, um regime de mercado; funding de perpétuos fora do modelo.
- 5 posições em cripto são correlacionadas — o drawdown real pode ser pior.
- Apenas 24 dos 88 pares fecharam positivos; o resultado vem de poucas pernas (ONE +$60, PENGU +$54, BLUR +$51) e a pior foi STX −$20,50.

## Próximo passo

Paper trading de 4 a 8 semanas no 4h, $10 por operação, 5 vagas, kill-switch ligado. Se um mês cair fora da faixa −$86 a +$68 do walk-forward, parar. Não aumentar alavancagem para recuperar perdas.

Relatório completo: `docs/qa/report-leveraged.html` (dados em `docs/qa/leveraged-4h.json` e `leveraged-1h.json`).
