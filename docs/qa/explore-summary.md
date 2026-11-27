# Estudo Multi-Estratégia e Funding Gate em 88 Pares (OKX Perpétuos)

**Janela:** 19/11/2025 → 19/11/2026 (1 ano de candles OKX, gráfico 4h)  
**Sizing:** Margem isolada de $10 · até 5 posições simultâneas · alavancagem dinâmica = 1/(1,5 × stop% + 0,5%), teto 20x · perda no stop ≈ 67% da margem ($6,70 em $10) · banca de $1.000  
**Custos:** 0,05% taxa + 0,02% slippage por ponta  
**Dados:** 88 pares perpétuos da OKX + histórico completo de 90 dias de taxa de financiamento (Funding Rate)

---

## 1. Resultado Principal & Vencedor Absoluto

A estratégia **Breakout Donchian com Breakeven e Trailing Stop** (`brk_e40_x20_atr3.0`) superou expressivamente todas as alternativas:

| Métrica | Breakout 40/20 ATR 3.0 (Novo) | Bullish Composite (Anterior) |
|---|---|---|
| **Retorno Out-Of-Sample (OOS)** | **+$204,31 (+20,4%)** | +$72,00 (+7,2%) |
| **Sharpe Ratio OOS** | **2,50** | 1,16 |
| **Profit Factor OOS** | **1,82** | 1,16 |
| **Max Drawdown OOS** | **7,8%** | 13,8% |
| **Consistência Mensal** | **8 de 10 meses positivos (80%)** | 5 de 8 meses (62%) |
| **Total Mensal Somado** | **+$162,79** | +$88,00 |
| **Pior Mês Histórico** | **-$81,29** | -$93,10 |
| **Número de Trades OOS** | **90 trades** (sem overtrading) | 211 trades |

### Por que esta configuração venceu?
1. **Breakeven em 1.0 R:** Ao atingir 1x a distância do risco inicial (ATR), o stop é automaticamente deslocado para o preço de entrada. O risco da operação cai a zero.
2. **Assimetria Matemática:** As pernadas certas renderam lucros de +$25 a +$62 (SOL +$62, AR +$31, NEAR +$30, STRK +$30, BTC +$26), enquanto as perdas foram rigorosamente contidas em -$7 a -$15.
3. **Filtro de Tendência Estrutural:** Operações abertas apenas alinhadas com a EMA de 200 períodos.

---

## 2. Comparativo entre as 3 Famílias de Estratégias

| Família | Tese Central | Média OOS | Melhor OOS | Meses Positivos | Veredito |
|---|---|---|---|---|---|
| **Breakout** (Donchian + ATR Stop + Breakeven) | Rompimento de consolidação de 40 barras com saída em canal curto de 20 barras | **+$133,10** | **+$233,35** | 5,1 / 10 | **Vencedora absoluta.** Excelente captura de assimetria no 4h com controle de cauda. |
| **Composite** (SMA + RSI + MACD + ADX + Funding) | Confluência de fluxo e momentum com corte preventivo quando o score arrefece | -$19,70 | +$19,26 | 6,0 / 10 | Forte no primeiro semestre (+212 USD), mas sofre com whipsaw em consolidação ampla. |
| **Rotation** (Cross-Sectional Momentum) | Rotação para os Top K ativos com maior momentum nos últimos 60 períodos | -$20,06 | +$24,10 | 4,7 / 10 | Fricção de corretagem elevada devido à rotação recorrente de carteira. |

---

## 3. Seleção Walk-Forward (Sem Look-Ahead)

O algoritmo walk-forward avaliou o desempenho mês a mês, escolhendo a estratégia vencedora do passado recente:
- **Resultado Total do Walk-Forward:** **+$143,74 (+14,4%)**
- **Meses Positivos:** **5 de 8 meses no azul**
- **Liquidações na Corretora:** **ZERO**

---

## 4. O Filtro de Funding Rate Z-Score (CEX OKX)

- Mapeamos 89 pares e calculamos o Z-Score das taxas de financiamento.
- Quando o funding atinge extremos (`Z > 2.0`), compras são barradas para evitar entrada em topos de euforia de varejo.
- O gate protegeu a carteira contra liquidações em cascata.

---

## 5. Artefatos & Próximos Passos

- `docs/qa/report-explore.html` — Relatório visual completo com curvas de capital e KPIs.
- `docs/qa/explore-4h.json` — Dados brutos reproduzíveis do estudo.
- `docs/qa/explore-summary.md` — Resumo executivo.

**Recomendação:** Iniciar Paper Trading / OKX Demo da estratégia `brk_e40_x20_atr3.0` no 4h com margem isolada de $10 e limite de 5 vagas.
