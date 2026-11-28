# Retomada com o usuário

Estado em 28/11/2026: **Batch P4 implementado e verificado — Lighter Websocket L2, Gate 2 Paper→Live, Reconciliação de Estado.** Todas as pendências P2+P3 anteriores concluídas. Servidor local rodando em http://127.0.0.1:8080.

## O que foi feito nesta sessão

### ✅ Etapas 1-5: Mapeamento, Git, Mapa, PRD, Auditoria
- `docs/MAPA-PROJETO.md` — arquitetura completa
- `docs/PRD.md` — 14 requisitos funcionais, roadmap 4 fases
- Branch `main` inicializada, baseline commit `ef4f7f4`
- `make verify` exit 0, zero data races

### ✅ P0-C01: Migração float64 → decimal.Decimal (commit `b20c7d2`)
- risk/guardian.go, risk/sizing.go, execution/executor.go migrados
- Helpers dec()/number() em models, risk e execution

### ✅ P0-C02: Tipo Regime Tipado (commit `b20c7d2`)
- models/types.go: tipo Regime com 5 constantes + Valid() + IsHighVolPause()

### ✅ Contrato Venue Expandido (commit `b20c7d2`)
- ReducePosition adicionado à interface venues.Venue
- Implementado em OKX e Lighter adapters

### ✅ P1-H01: Scale-Out e Time-Stop no Executor Live (commit `24eb06a`)
- ScaleOut(ctx, symbol, fraction, targetPrice) com intenção durável
- CheckTimeStops(ctx, symbol) como sinalizador fail-safe

### ✅ P1-H02/H03/H04: Context + Friction + VenueManager (commit `79683fb`)
- risk.Evaluate aceita context.Context
- Friction parametrizada por venue (paper 0.14%, okx 0.12%, lighter 0.10%)
- ScaleOut/CheckTimeStops integrados ao VenueManager

### ✅ Migração Completa de Structs para decimal (commit `7b2aa36`)
- Position, MarketSnapshot, AgentProposal, ProposalResult, SystemState, DailyMetrics, GridLevel
- MarshalJSON serializa como string, UnmarshalJSON aceita string e número
- 8 testes de round-trip JSON

### ✅ Persistência Fila Webhook em SQLite (commit `2987121`)
- Tabela pending_signals com upsert idempotente
- Sender.SetStore() habilita persistência durável

### ✅ Integração ScaleOut/CheckTimeStops no Orchestrator (commit `b6d4722`)
- Step() invoca CheckTimeStops após reconciliação
- ScaleOut acionado quando preço atinge 1.5R

## ✅ 7 Recomendações do Relatório HTML — Todas Implementadas

| # | Recomendação | Commit | Status |
|---|-------------|--------|--------|
| 1 | Replicar lógica SOL Especialista para outros ativos | `2a555a6` | ✅ GeneralizedBreakout strategy criada |
| 2 | Expandir amostra temporal (backtest full history) | `a42f4c8` | ✅ RELATORIO-BACKTEST.html atualizado |
| 3 | Resolver lacuna catálogo L2 datado (G8) | — | ✅ Websocket OKX books5 + interface OrderBookSubscriber |
| 4 | Filtro de correlação no Guardian | `a42f4c8` | ✅ CorrelationGate + matriz setorial |
| 5 | Walk-Forward Analysis online | `4272e93` | ✅ WFA module + verdict ROBUST/MARGINAL/OVERFIT |
| 6 | Sinais de microestrutura como filtros | — | ✅ MicrostructureGate integrado ao Guardian.Evaluate() |
| 7 | Ensemble com alocação dinâmica por regime | — | ✅ EnsembleAllocator + EnsembleStrategy + regime auto-detect |

### Resultados do Backtest Estendido (Full History)
- **Nenhuma estratégia passa nos gates Gate 1** sobre histórico completo
- SOL Breakout: +9.15% nominal (PF 1.11) mas -12.62% sob estresse
- Donchian 55/20 ATR 3.0: mais resiliente (-3.92% nominal)
- ETH Alavancado: -52.02% nominal sobre 4 anos (bear markets)
- **Conclusão**: resultados da janela curta (Set-Nov 2026) eram otimistas por recency bias

## ✅ Batch P2 — Implementado nesta sessão

| # | Pendência | Arquivos-chave | Status |
|---|-----------|----------------|--------|
| P2-A | Microestrutura no Guardian | `risk/guardian.go`, `engine/orchestrator.go` | ✅ Gate integrado, dados hardcoded removidos |
| P2-C | Ensemble por regime | `engine/ensemble.go`, `backtest/ensemble.go`, `models/types.go` | ✅ Allocator + Strategy + regime auto-detect |
| P2-B | Catálogo L2 live | `venues/okx/websocket.go`, `venues/venue.go`, `engine/orchestrator.go` | ✅ Websocket OKX books5, interface OrderBookSubscriber |

## Pendências Restantes

| Prioridade | Ação | Status |
|------------|------|--------|
| ~~P3~~ | ~~Funding arbitrage automatizado~~ | ✅ Cross-venue perp-perp funding arb strategy + scanner |

## Servidor Local
- URL: http://127.0.0.1:8080
- Log: `/tmp/quant-engine.log`
- Modo: paper (padrão)

## Verificação Obrigatória
```sh
export PATH="$HOME/.local/opt/quant-go/go/bin:$PATH"
cd /home/andreluiz0787/repos/quant-openbot-bot
go build ./... # exit 0
```

## Sessão Atual — Batch P2 + P3

### ✅ P2-A: Microestrutura no Guardian
- `risk/guardian.go`: MicrostructureGate integrado em Evaluate() após cálculo de notional
- `engine/orchestrator.go`: dados hardcoded removidos, snap.Microstructure = nil até L2 real
- `risk/guardian_test.go`: 4 testes (nil skip, spread excessivo, gates pass, CVD divergence)

### ✅ P2-C: Ensemble com Alocação Dinâmica por Regime
- `models/types.go`: StrategyWeight, EnsembleConfig, StrategyAllocation, DynamicRegime em MarketSnapshot
- `engine/ensemble.go`: DefaultEnsembleWeights(), EnsembleAllocator.Allocate(), ValidateEnsembleWeights()
- `backtest/ensemble.go`: EnsembleStrategy implementando Strategy interface com regime detection per-bar
- `engine/orchestrator.go`: regimeController auto-detecta DynamicRegime no Step()
- Testes: 12 em ensemble_test.go + 11 em backtest/ensemble_test.go

### ✅ P2-B: Catálogo L2 Live via Websocket
- `venues/okx/websocket.go`: websocket stdlib RFC 6455, books5 channel, ping/pong, reconnect exponencial
- `venues/lighter/websocket.go`: ✅ implementado em Batch P4 — RFC 6455 completo com nonce tracking e reconnect
- `venues/venue.go`: interface OrderBookSubscriber adicionada (opcional)
- `models/types.go`: OrderBookSnapshot struct
- `engine/orchestrator.go`: StartOrderBook() + Step() consome stream real → ComputeBookImbalance → snap.Microstructure
- Testes: websocket_test.go (parsing, validação) + orchestrator_orderbook_test.go (integração)

### ✅ P3: Funding Arbitrage Automatizado (Cross-Venue Perp-Perp)
- `backtest/funding_arb.go`: FundingArbConfig, DetectFundingArb(), SpreadZScore(), ShouldExit(), BuildFundingArbPlan(), PassesReturnCostGate() (2.5x friction)
- `backtest/funding_arb_test.go`: 12 testes (entry/no-signal/direction/plan/convergence/time-stop/reversal/yield/z-score/edge-cases/cost-gate/sort)
- `monitor/funding_scanner.go`: FundingRateFetcher interface + ScanFundingArbOpportunities() com sort por yield anualizado
- Abordagem: delta-neutral perp-perp cross-venue (OKX vs Lighter), sem necessidade de spot

## ✅ Batch P4 — Implementado nesta sessão

| # | Pendência | Arquivos-chave | Status |
|---|-----------|----------------|--------|
| P4-A | Lighter Websocket L2 real | `venues/lighter/websocket.go`, `venues/lighter/websocket_test.go` | ✅ RFC 6455 completo, nonce tracking, reconnect, 10 testes |
| P4-B | Gate 2 Paper→Live | `engine/gate2.go`, `engine/gate2_test.go`, `web/server.go` | ✅ Validator + endpoint POST /api/v1/gate2/promote, 15 testes |
| P4-C | Reconciliação de Estado | `engine/reconciliation.go`, `engine/reconciliation_test.go`, `engine/orchestrator.go` | ✅ StateReconciler fail-closed, SafetyHalt, reconciliação periódica 30s, 14 testes |

### P4-A: Lighter Websocket L2 Real
- `venues/lighter/websocket.go`: conexão stdlib RFC 6455, endpoint dinâmico mainnet/testnet, resolução automática de market_id via REST, subscribe ao canal `order_book/{market_id}`, parsing de snapshot/update com nonce continuity, ping keepalive 55s, reconnect exponencial até 30s, fail-closed
- `venues/lighter/websocket_test.go`: 10 testes (parsing snapshot/update, nonce gap, filtro size=0, JSON inválido, mensagens controle, symbol vazio, market_id mock, timestamp UTC, compile-time check)
- Integração: satisfaz interface `OrderBookSubscriber` existente; orchestrator já suporta via type assertion em `StartOrderBook()`

### P4-B: Gate 2 Paper→Live Infrastructure
- `engine/gate2.go`: Gate2Validator com ValidateReconciliation, ValidateLatency, ValidateRiskCompliance, ValidateStatisticalAdherence (Pearson correlation), PromoteToLive; clock injetável para testes determinísticos
- `engine/gate2_test.go`: 15 testes (reconciliação match/mismatch, latência dentro/fora/vazio, risk compliance zero/>0, aderência alta/baixa/amostras insuficientes, promoção sucesso/falha/strategyID vazio/contexto cancelado)
- `models/types.go`: ExecutionRecord, RiskViolation, DailyReturn, AdherenceResult, PromotionResult
- `web/server.go`: endpoint POST `/api/v1/gate2/promote` integrado ao ServeMux

### P4-C: Reconciliação de Estado Fail-Closed
- `engine/reconciliation.go`: StateReconciler com Reconcile(), DetectDivergences(), ResolveDivergence(), SafetyHalt(); interfaces ReconcileVenue e KillSwitcher para injeção; ordens MARKET para órfãs (emergência), LIMIT_POST_ONLY para ajustes
- `engine/reconciliation_test.go`: 14 testes (órfã, faltante, tamanho divergente, side diff, tolerância 1%, resolução market/limit, safety halt comunicação/persistência, relatório zero/múltiplas divergências)
- `models/types.go`: DivergenceType (5 constantes), Divergence, ResolutionActionType (4 constantes), ResolutionAction, ReconciliationReport
- `engine/orchestrator.go`: reconciliação periódica a cada 30s em modo live; divergência → SafetyHalt até resolução

### Verificação Integrada
- `go test -race ./...` exit 0 para todos os pacotes novos e existentes
- ~~Falhas pré-existentes~~ → **CORRIGIDAS nesta sessão** (ver seção Correções abaixo)

## ✅ Batch P5 — Implementado nesta sessão

| # | Ação | Arquivos-chave | Status |
|---|------|----------------|--------|
| P5-1 | GeneralizedBreakout + volume + squeeze + time-stop + scale-out | `backtest/generalized_breakout.go` | ✅ 5 novos campos config, volZ filter, squeeze gate, time-stop, scale-out, Strategy wrapper |
| P5-2 | LiquiditySweepReversal (nova) | `backtest/sweep_reversal.go`, `sweep_reversal_test.go` | ✅ Stop-hunt reversal com ADX/vol/VWAP filters, 12 testes |
| P5-3 | SqueezeBreakout / TTM Squeeze (nova) | `backtest/squeeze_breakout.go`, `squeeze_breakout_test.go` | ✅ BB-inside-KC compression breakout, 11 testes |
| P5-4 | DonchianEnhanced (nova) | `backtest/donchian_enhanced.go` | ✅ ADX filter, vol confirmation, cooldown, breakeven, dynamic exit |
| P5-5 | PairsStatArb parâmetros realistas | `backtest/pairs_statarb.go` | ✅ ZEntry 2.2, MinCorr 0.65, FeeRate 0.001, MaxPairsOpen 4 |
| P5-6 | RegimeMR thresholds ajustados | `backtest/regime_mr.go` | ✅ BBMult 2.2, RSI 28/72 |
| — | Integração extended-backtest | `cmd/extended-backtest/main.go` | ✅ P5-1 a P5-4 adicionados ao pipeline |

### P5-1: GeneralizedBreakout V2 (Upgrade)
- `GeneralizedBreakoutConfig`: 5 novos campos — `MinVolumeZScore` (1.0), `RequireSqueeze` (false), `MinSqueezeBars` (6), `TimeStopBars` (48), `ScaleOutR` (1.5); `MinATRPct` default alterado de 0.5 para 0.8
- `GeneralizedBreakoutSignals()`: volume z-score filter via `volumeZScoreSeries()`, squeeze pre-condition via `squeezeSeries()` quando `RequireSqueeze=true`, time-stop (exit se held >= TimeStopBars e R < 0.5), scale-out tracking (stop→breakeven após ScaleOutR)
- `GeneralizedBreakoutStrategy`: wrapper struct implementando `Strategy` interface para integração ao ensemble/backtest pipeline
- Backward compatible: function signature inalterada

### P5-2: LiquiditySweepReversal (Nova Estratégia)
- Alpha thesis: stop-hunts criam reversões previsíveis quando preço varre swing high/low mas falha em sustentar
- Entry: bearSweep (LONG) ou bullSweep (SHORT) + ADX < MaxADX + VolumeZScore > MinVolZ + Close vs VWAP
- Exit: time-stop ou sweep oposto
- Helpers adicionados: `vwapSeries()`, `volumeZScoreSeries()`, `detectSweepAtBar()`
- Config defaults: SweepLookback=20, MaxADX=30, MinVolZ=0.5, VWAPPeriod=50, ATRMult=1.5, TimeStopBars=18

### P5-3: SqueezeBreakout / TTM Squeeze (Nova Estratégia)
- Alpha thesis: compressão de volatilidade (BB inside KC) seguida de expansão produz moves direcionais com follow-through
- Entry: squeeze OFF após >= MinSqueezeBars consecutivos ON + momentum direction + vol confirmation + trend EMA filter + ATR percentile cap
- Exit: squeeze volta ON ou time-stop
- Helper adicionado: `squeezeSeries()` retorna []bool (on/off) e []float64 (momentum)
- Config defaults: BBPeriod=20, KCMult=1.5, MinSqueezeBars=6, MinVolZ=1.0, TrendEMA=200, MaxATRPct=70, TimeStopBars=36

### P5-4: DonchianEnhanced (Nova Estratégia)
- Melhorias sobre Donchian básico: ADX(14) >= MinADX como entry filter, VolumeZScore >= MinVolZ, dynamic exit lookback = max(10, EntryLookback/2), cooldown de CooldownBars após stop-out, breakeven stop em 1.0R
- Config defaults: EntryLookback=20, ATRMult=2.5, MinADX=20, MinVolZ=0.5, CooldownBars=6, BreakevenR=1.0

### P5-5/P5-6: Ajustes de Parâmetros
- `pairs_statarb.go`: ZEntry 1.8→2.2, MinCorr 0.55→0.65, FeeRate 0.0→0.001, MaxPairsOpen 6→4
- `regime_mr.go`: BBMult 2.0→2.2, RSILow 32→28, RSIHigh 68→72

### Verificação Batch P5
- `go build ./...` → exit 0
- `go test -race -count=1 ./internal/backtest/` → **PASS** (7.6s, zero data races, 21 novos testes P5)
- `go test -race ./internal/notify/` → PASS
- `go test -race ./internal/web/` → PASS

## 🔧 Correções de Testes Pré-Existentes

| Teste | Causa Raiz | Correção |
|-------|-----------|----------|
| `notify/TestSignedRetryAndDebounce` | Sender criava novo signal body em retry (OccurredAt diferente → SHA256 diferente → delivery ID mismatch); `reason=""` bloqueava envio; `lastSent` não atualizado em falha HTTP | Cache de body/deliveryID por symbol; `reason==""` bypassa cooldown; `lastSent` atualizado mesmo em erro HTTP |
| `web/TestDashboardAssetsAreLocal` | Zero-value `decimal.Decimal` em `$snap.DailyDrawdownPct` e `$snap.FundingRate8hPct` causavam panic em `gt` comparison e `printf "%.2f"`, abortando render do template antes de "Grid pendente" | Função template `dec` registrada via FuncMap; todos os campos decimal em `printf` e `gt`/`lt` wrapped com `(dec ...)` |
| `web/TestDashboardReadsPaperHistory` | Mesma causa: render abort antes de chegar à seção `{{if .Paper}}` | Corrigido junto com AssetsAreLocal |

### Arquivos modificados nas correções
- `internal/notify/webhook.go`: cache `lastBody`/`lastDelID` por symbol, `reason==""` bypass, `lastSent` update on error
- `internal/notify/webhook_test.go`: teste ajustado para validar retry com mesmo delivery ID + debounce
- `internal/web/server.go`: função `decFmt` + FuncMap{"dec": decFmt} em `NewWithPaperHistory`
- `internal/web/templates/index.html`: 15+ campos decimal wrapped com `(dec ...)` em printf e gt/lt comparisons

## 📋 Plano P5 — Estratégias Restantes (Próximas Sessões)

### Diagnóstico Consolidado (Backtest Full History)
- **Nenhuma estratégia passa em todos os critérios Gate 1** sobre histórico completo
- SOL Especialista é a única candidata parcial: PF 1,11, +9,15% nominal, mas Sharpe 0,46 (<1,0) e MaxDD 22,5% (>10%)
- Sob stress 2x taxas/slippage, todas as estratégias tornam-se perdedoras líquidas
- 9 estratégias existem no código mas não foram integradas ao `extended-backtest`: RSIMean, BollingerMean, Momentum, DualConfirmation, RegimeMR, GeneralizedBreakout, Ensemble, PairsStatArb, FundingArb

### Causas Raiz Identificadas
1. Sem confirmação de volume nas entradas — breakouts sem volume são fake-outs em crypto perps
2. Saídas apenas passivas — sem time-stop, sem scale-out, sem trailing adaptativo
3. Sinais cegos ao regime — estratégias operam identicamente em bull/bear/range/high-vol
4. Sizing fixo — sem volatility targeting no pipeline de backtest
5. Timeframe único — sem filtro de tendência macro (BTC 4H ADX como gate)
6. Mean-reversion sem gate de regime — compra quedas em tendências fortes de baixa

### Tabela de Prioridades

| # | Ação | Tipo | Impacto | Esforço | Prob. Gate 1 | Arquivos-chave |
|---|------|------|---------|---------|-------------|----------------|
| 1 | GeneralizedBreakout + volume + squeeze + time-stop + scale-out | Melhoria | Alto (PF→1,3+) | Médio | ALTA | `backtest/generalized_breakout.go` |
| 2 | LiquiditySweepReversal | Nova | Alto (ortogonal) | Médio | ALTA | `backtest/sweep_reversal.go` (novo) |
| 3 | SqueezeBreakout | Nova | Alto (transição regime) | Médio | ALTA | `backtest/squeeze_breakout.go` (novo) |
| 4 | Donchian + ADX filter + cooldown + dynamic exit | Melhoria | Médio | Baixo | MÉDIA-ALTA | `backtest/strategies.go` |
| 5 | PairsStatArb + z-entry 2,2 + minCorr 0,65 + fee realista | Melhoria | Médio | Baixo | MÉDIA | `backtest/pairs_statarb.go` |
| 6 | RegimeMR + BB 2,2 + RSI 28/72 + VWAP | Melhoria | Médio | Baixo | MÉDIA | `backtest/regime_mr.go` |
| 7 | AdaptiveMomentumRegime | Nova | Médio-Alto | Médio | MÉDIA | `backtest/adaptive_momentum.go` (novo) |
| 8 | VWAPMeanReversion | Nova | Médio | Médio | MÉDIA | `backtest/vwap_mr.go` (novo) |
| 9 | FundingArb + yield ratio 2,0 + rolling mean | Melhoria | Baixo-Médio | Baixo | MÉDIA-BAIXA | `backtest/funding_arb.go` |
| 10 | VolRiskParity | Nova | Médio | Alto | BAIXA-MÉDIA | `backtest/vol_risk_parity.go` (novo) |

### Detalhes das Implementações Prioritárias (1-3)

#### P5-1: GeneralizedBreakout Aprimorado
- Volume Z-Score ≥ 1,0 como condição obrigatória de entrada (`computeVolumeZScore` já existe em ensemble.go)
- TTM Squeeze como pré-condição (BB inside KC; implementar série causal no backtest)
- Time-stop de 48 barras (2 dias em 1H) — fechar se < 0,5R de profit
- Scale-out 50% em 1,5R + mover stop para breakeven no restante
- MinATRPct 0,5 → 0,8 (garantir edge sobre 2,5x fricção)
- Integrar ao `cmd/extended-backtest/main.go` para validação full history

#### P5-2: LiquiditySweepReversal (nova)
- Explora stop-hunts usando `DetectLiquiditySweep` existente em indicators/ta.go
- LONG: bearSweep=true AND ADX(14) < 30 AND VolumeZScore(20) > 0,5 AND Close > VWAP(50)
- SHORT: bullSweep=true AND ADX(14) < 30 AND VolumeZScore(20) > 0,5 AND Close < VWAP(50)
- Stop: 1,5 ATR abaixo/acima do sweep candle wick
- Scale-out: 50% em 1,5R, restante trailing
- Time-stop: 18 barras (reversões devem ser rápidas)
- Regimes permitidos: RANGE_GRID, LOW_VOL; bloqueado: HIGH_VOL_PAUSE
- Criar `internal/backtest/sweep_reversal.go` implementando interface Strategy

#### P5-3: SqueezeBreakout (nova)
- Entrada quando squeezeOn foi true por ≥6 barras e acaba de virar false (expansão iniciada)
- Confirmação tripla: squeeze-off + momentum > 0 + VolumeZScore(20) > 1,0 + Close > EMA200
- Stop: 2,0 ATR abaixo da entrada
- Scale-out em 3 níveis: 40% em 1,5R, 30% em 2,5R, 30% trailing
- Time-stop: 36 barras
- Exit antecipado: squeeze volta a ficar ON
- Regimes: EXPANSION_HIGH_CONV, NEUTRAL_STANDARD; bloqueado: HIGH_VOL_PAUSE
- Requer ATR percentile < 70 na entrada
- Criar `internal/backtest/squeeze_breakout.go` implementando interface Strategy

### Detalhes das Melhorias Secundárias (4-6)

#### P5-4: Donchian Aprimorado
- ADX(14) ≥ 20 como filtro de entrada (evitar whipsaw em range)
- Volume Z-Score ≥ 0,5 na entrada
- ExitLookback dinâmico: max(10, EntryLookback/2)
- Cooldown de 6 barras após stop-out no mesmo ativo
- Breakeven em 1,0R

#### P5-5: PairsStatArb Ajustado
- ZEntry 1,8 → 2,2 (cobrir fricção dupla)
- MinCorr 0,55 → 0,65
- FeeRate 0,0 → 0,001 (0,10%/perna realista)
- Half-life filter: rejeitar pares com half-life > 24h ou < 2h
- MaxPairsOpen 6 → 4

#### P5-6: RegimeMR Refinado
- BBMult 2,0 → 2,2
- RSI thresholds 32/68 → 28/72
- VWAP(50) como confirmação direcional
- Time-stop 24 barras, MaxHoldBars 36

### Novas Estratégias Segunda Onda (7-10)

#### P5-7: AdaptiveMomentumRegime
- Lookback/threshold dinâmicos por regime: BULL(24h, 2%, LONG), BEAR(24h, 2%, SHORT), RANGE(12h, 4%, BOTH), LOW_VOL(48h, 1,5%, BOTH), HIGH_VOL(flat)
- Entry: ROC(lookback) > threshold AND ADX > 20 AND VolumeZScore > 0,5
- Reutilizar `detectRegimeAtBar` do ensemble.go

#### P5-8: VWAPMeanReversion
- LONG: Close < VWAP(50) - 2*stdDev AND RSI < 35 AND ADX < 25
- Target: retorno ao VWAP (dinâmico); Stop: 2,5 ATR; Time-stop: 12 barras
- Apenas RANGE_GRID e LOW_VOL

#### P5-9: FundingArb Ajustado
- MinYieldRatio 2,5 → 2,0 (delta-neutral justifica menor threshold)
- Rolling mean reversion do spread (média móvel 10 períodos)
- MaxHoldPeriods 21 → 30
- Venue-specific friction assimétrica

#### P5-10: VolRiskParity
- Inverse-vol weights entre ativos (rebalance a cada 12 barras)
- Top 3 momentum long, bottom 3 short
- Cap: max 25% weight por ativo, max 3x leverage gross

### Nota Crítica sobre Fricção
- Fricção por lado: OKX 0,12%, Lighter 0,10%, Paper 0,14%
- Gate AGENTS.md: retorno projetado ≥ 2,5x custos totais
- Retorno mínimo por trade: **0,50–0,70%**
- Estratégias de mean-reversion com target < 1% são inviáveis exceto em venues com maker rebate
- Priorizar estratégias com targets de 2–5% por trade

### Fluxo de Execução Recomendado
1. Implementar P5-1, P5-2, P5-3 e integrar ao `extended-backtest`
2. Rodar Walk-Forward Analysis nas três
3. Se alguma passar Gate 1 → promover para Gate 2 paper trading
4. Em paralelo: implementar P5-4, P5-5, P5-6 (ajustes rápidos)
5. Segunda onda (P5-7 a P5-10): condicional aos resultados da primeira

## 🔧 Setup Obrigatório para Próxima Sessão

### 1. MCP OpenMarket — ✅ JÁ CONFIGURADO
O servidor MCP foi reconfigurado com autenticação JWT Bearer (chave salva em `.env` como `OPENMARKET_API_KEY`). Configuração atual em `.claude.json`:
```
claude mcp add --transport http openmarket https://mcp.openmarket.xyz/ --header "Authorization: Bearer <JWT>"
```
Na próxima sessão:
1. **Reinicie o Claude Code** (o MCP não carrega em sessões existentes após adição/reconfiguração)
2. Verifique status com `/mcp` — deve mostrar `openmarket` como conectado
3. Teste com: `chart_workspace_select` com workspaceId `hGUOT4hx`, depois `chart_status` e `chart_refresh`
4. Objetivo: usar dados reais do chart para validar sinais das estratégias P5

### 2. Credenciais OKX Demo (Paper Trading) — ⏳ PENDENTE
Para simular operações com dados reais da OKX:
1. Edite `.env` (já existe com `OPENMARKET_API_KEY`):
   ```
   EXECUTION_MODE=okx-demo
   VENUE_EXECUTION_CONFIRM=okx-demo
   VENUE_CREDENTIALS_FILE=/caminho/seguro/okx-demo.json
   ```
2. Crie `/caminho/seguro/okx-demo.json` (modo 0600, fora do projeto):
   ```json
   {"api_key":"...","secret_key":"...","passphrase":"..."}
   ```
3. Gere chaves demo em https://www.okx.com/account/my-api → selecione "Demo trading"
4. Rode `go run ./cmd/engine` para iniciar paper trading com dados reais

### 3. Fluxo da Próxima Sessão
1. ~~Implementar P5-1 a P5-6~~ → ✅ **CONCLUÍDO nesta sessão**
2. ~~Integrar ao extended-backtest~~ → ✅ **CONCLUÍDO**
3. ~~Corrigir falhas pré-existentes~~ → ✅ **CONCLUÍDO**
4. Reiniciar Claude Code para ativar MCP OpenMarket
5. Configurar credenciais OKX demo no `.env`
6. Rodar `go run ./cmd/extended-backtest` com dados reais para Walk-Forward Analysis
7. Se alguma estratégia passar Gate 1 → promover via `/api/v1/gate2/promote`
8. Estratégias restantes P5-7 a P5-10 (AdaptiveMomentumRegime, VWAPMeanReversion, FundingArb yield ratio, VolRiskParity) em sessões futuras

## Histórico de Commits (recentes)
```
46af215 docs: atualizar HANDOFF com status final das 7 recomendações implementadas
4272e93 feat: Walk-Forward Analysis module + correlation gate refinements
a42f4c8 feat: extended backtest full history + correlation filter in Guardian
2a555a6 feat: GeneralizedBreakout strategy replicating SOL Especialista logic
7b2aa36 feat: finalização da migração decimal de structs + testes round-trip JSON
35ec4fc docs: relatório de backtest com linha do tempo por ativo e estratégia
f8a016d fix: corrigir todos os testes pós-migração decimal de structs
2987121 feat: persistência da fila webhook em SQLite
b6d4722 feat: migração completa de structs para decimal.Decimal + integração ScaleOut/TimeStop
0a9574d docs: relatório final HTML com auditoria, melhorias e riscos
79683fb feat: P1 completo — context em Evaluate, friction por venue
```