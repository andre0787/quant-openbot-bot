# Matriz Técnica de Estratégias Customizadas por Token
**Data:** 2026-11-24 UTC  
**Aprovado por:** Coordenação Geral (Andre Silva via Telegram)  
**Escopo:** `quant-openbot-bot/internal/papertrader`, `quant-openbot-bot/internal/monitor`

---

## 1. Classificação e Perfis Operacionais dos Ativos

### Cluster A: Breakout & Momentum (Trend Followers)
- **Ativos:** `ARB-USDT-SWAP`, `UNI-USDT-SWAP`, `INJ-USDT-SWAP`, `LINK-USDT-SWAP`
- **Timeframe Primário:** 1H / 4H (Donchian 40/20, Breakout EMA)
- **Gatilho de Breakeven:** **+1.0 R** (deslocamento suficiente para absorver ruído e proteger 100% da margem com folga de taxas).
- **Alvo Parcial (Scale-Out 50%):** **+2.0 R** (captura expansão direcional completa).
- **Condução Residual:** Trailing Stop ativado pós-parcial ancorado em 1.5 ATR da máxima/mínima local.
- **Regra Exclusiva LINK:** Viés estrutural Long. Bloquear sinais de SHORT caso o preço esteja acima da EMA200 4H ou RSI 4H > 45 (bloquear shorts contra tendência macro).

### Cluster B: Mean Reversion & Scalp Curto (Extremos Rápidos)
- **Ativos:** `HYPE-USDT-SWAP`, `XRP-USDT-SWAP`, `CRV-USDT-SWAP`, `AERO-USDT-SWAP`, `ZEC-USDT-SWAP`
- **Timeframe Primário:** 15m / 1H (Bandas de Bollinger 2.5σ, RSI 14 < 30 ou > 70)
- **Gatilho de Breakeven:** **+0.75 R**
- **Alvo Fixo (Take Profit 100%):** **+1.5 R** fixo. Proibida condução longa tipo trend following (liquidar totalmente no alvo para evitar reversão contra).
- **Max Holding Hours:** 12 horas (Time-stop agressivo).

### Cluster C: Delta-Neutral & Macro Compass (Ativos Âncora)
- **SOL-USDT-SWAP:**
  - 50% do capital Delta-Neutral alocado na perna perp/spot (+16.4% APR).
  - Trades direcionais limitados a scalps curtos em resistência com stop curto.
- **ETH-USDT-SWAP:**
  - 30% da cesta Delta-Neutral (+10.9% APR).
  - Livro 2 Especialista 1H/4H com Trend Gate estrito (somente opera na direção da EMA50/200).
- **BTC-USDT-SWAP:**
  - 20% da cesta Delta-Neutral (+8.8% APR).
  - **Macro Trend Gate:** Se BTC estiver abaixo da EMA200 (4H) ou MACD diário negativo, **bloquear novos LONGS em Altcoins**. Longs só são autorizados em Altcoins quando BTC mantiver tendência de alta confirmada.

### Cluster D: Saneamento e Trava de Histerese
- **NEAR-USDT-SWAP:**
  - **Trava de Histerese Obrigatória:** Mínimo de 1 barra fechada de 1h desde a entrada E variação mínima de preço de 0.5% antes de permitir qualquer encerramento por reversão de sinal. Elimina os 22 falsos flips consecutivos observados no histórico.
- **Tokens Desativados:**
  - `VVV-USDT-SWAP`, `SOXL-USDT-SWAP`, `JUP-USDT-SWAP` definitivamente removidos de qualquer varredura operacional.

---

## 2. Invariantes do Hard Risk Guardian
1. Risco isolado máximo por trade: `<= 0.75%` do patrimônio líquido.
2. Teto de margem global: `<= 35.0%` do patrimônio líquido.
3. R:R mínimo esperado pré-trade: `>= 2.5x` fricção total (taxas + slippage + funding).
4. Verificação contínua: `go test -count=1 -race ./...` com exit 0.
