# Product Requirements Document — Quant OpenBot

**Versão:** 1.0
**Data:** 27/11/2026
**Baseline:** `ef4f7f4`
**Status:** Paper Trading Operacional | Pré-Live

---

## 1. Visão do Produto

Motor quantitativo determinístico em Go para negociação de perpétuos em criptoativos e ativos tradicionais, com gestão de risco institucional, execução cost-aware e auditabilidade completa. O sistema opera em três modos: paper trading (padrão), OKX Demo e Lighter Testnet, com promoção para live condicionada a gates anti-overfitting e reconciliação contábil zero-divergência.

### Princípios Inegociáveis
- **Fail-closed por padrão:** qualquer anomalia bloqueia novas entradas, nunca o fechamento
- **Zero float64 em finanças:** aritmética decimal exata via `shopspring/decimal`
- **Determinismo temporal:** UTC + Clock injetável para reprodução causal
- **Credenciais fora do repo:** arquivos `0600` externos, nunca em logs ou código
- **Risco máximo por trade:** ≤ 0,75% do equity, sujeito a Drawdown Throttling

---

## 2. Requisitos Funcionais

### RF-01: Motor de Indicadores Técnicos
- EMA 9/21/200, RSI 14, ATR 14, Bandas de Bollinger, Volume Z-Score
- Bullish Score composto
- Todos os cálculos em `decimal.Decimal` ou inteiros de base fixa
- Benchmarks documentados (< 1ms para 250 candles + guardian)

### RF-02: Hard Risk Guardian
- Teto absoluto de alavancagem: 5x (configurável, default 3x)
- Risco máximo por trade: 0,75% do equity líquido
- Bloqueio diário cumulativo: 3% do equity
- Rejeição de entradas em regime `HIGH_VOL_PAUSE`
- Propostas de alavancagem limitadas ao teto configurado
- Kill-Switch manual persistente (sem desbloqueio automático)

### RF-03: Sizing Híbrido (Volatility Targeting + Kelly Fracionado)
- Tamanho nocional = min(VolTarget, 0.25 × Kelly)
- VolTarget inversamente proporcional ao ATR14 ou volatilidade realizada
- Kelly fracionado calculado a partir de win rate e payoff ratio históricos
- Drawdown Throttling: redução progressiva de risco em sequências perdedoras

### RF-04: Execução Cost-Aware
- Ordens limite post-only (maker) como padrão para abertura e ajuste
- Ordens a mercado restritas a: Stop-Loss determinístico e Kill-Switch
- Filtro de fricção 2,5x: retorno projetado ≥ 2,5 × (taxas + spread + slippage + funding)
- Intenção durável gravada em SQLite antes do envio
- Timeout com cancelamento; consulta de envio incerto sem reenvio cego

### RF-05: Gestão Ativa de Saídas
- Stop-Loss estrutural calculado na entrada (múltiplos de ATR + suportes/resistências)
- Scale-out parcial em alvos pré-definidos (1,5R e 2,0R)
- Trailing stop adaptativo com breakeven ajustado por custos (+1R → move SL para entry + fees)
- Time-stop: fechamento forçado de posições estagnadas além do horizonte estatístico

### RF-06: Filtros de Regime de Mercado
- Enum formal: `BULL_TREND`, `BEAR_TREND`, `RANGE_GRID`, `LOW_VOL`, `HIGH_VOL_PAUSE`
- Cada estratégia declara regimes permitidos
- Incompatibilidade de regime → risco zero, 100% caixa
- Choque de volatilidade ou alargamento anormal de spread → bloqueio de entradas

### RF-07: Grid Persistente (Paper Only)
- 5 níveis de compra + 5 níveis de venda
- Uma posição por vez; cada nível consumido uma vez
- Rearme explícito via proposta SET_GRID
- Entradas passam pelo mesmo guardião e contabilização
- Recusado em modo autenticado

### RF-08: Venues e Contrato Neutro
- Interface `Venue`: conta, posição, ordem, ack, Reconcile, normalização
- Adaptador OKX V5 Demo: HMAC, metadados, consulta, cancelamento, envio com stops anexos
- Adaptador Lighter Testnet: assinador oficial, nonce serializado, alavancagem isolada
- Fechamento com escopo: `ClosePosition(Position)` reduce-only no tamanho do ledger
- Cancelamento com escopo: `CancelOrders(symbol, clientIDs)` só toca IDs do bot
- Reconciliação fail-closed: DRIFT bloqueia entradas, nunca fechamento

### RF-09: Paper Trader
- Simulação com feed Binance Futures público
- Tracker de posições, PnL e variação de caixa em transação SQLite
- Migração de contas com bloqueio de aliases, symlinks e divergências por origem
- Identificação de dados sintéticos em falha de rede → bloqueio de execução

### RF-10: Backtest Engine
- Walk-forward analysis out-of-sample
- Estratégias: breakout, pairs stat arb, regime mean-reversion, leveraged, composite
- Estresse obrigatório: 2x taxas + 2x slippage
- Métricas mínimas Gate 1: PF ≥ 1,25, Sharpe OOS ≥ 1,0, MaxDD < 10%, ≥ 100 trades
- Monte Carlo para validação estatística

### RF-11: Dashboard e API
- Servidor HTTP em 127.0.0.1:8080
- Templates HTMX + Alpine.js locais (sem CDN)
- Inspeção desktop e mobile
- Botão Kill-Switch funcional e testado
- Logs estruturados JSON

### RF-12: MCP (Model Context Protocol)
- stdio: `quant_snapshot`, `quant_propose`, `quant_panic`
- Registrado como `quant-guardian`
- Budget de tokens documentado (< 200 tokens cl100k_base)

### RF-13: Notificações
- Webhook OpenBot com HMAC-SHA256
- Retentativa com mesmo corpo/ID
- Intervalo mínimo 30 min por símbolo/motivo
- Segredo em arquivo externo `0600`

### RF-14: Auditoria e Reprodutibilidade
- Pipeline Python: ingestão L2, replay, verificação
- SHA-256 versionado para dados e checkpoints
- Estudos reproduzíveis byte a byte
- Logs de decisão estruturados

---

## 3. Requisitos Não-Funcionais

| Categoria | Requisito | Métrica |
|-----------|-----------|---------|
| Performance | Ciclo engine + guardian | < 1ms (250 candles, benchmark local) |
| Concorrência | Race detector | `go test -race ./...` exit 0 |
| Segurança | Vulnerabilidades conhecidas | `govulncheck` clean |
| Determinismo | Reprodução causal | Clock injetável + UTC |
| Resiliência | Fail-closed | Perda de feed/rede → bloqueio, não execução cega |
| Auditabilidade | Logs | JSON estruturado, zero segredos |
| Cobertura | Testes unitários | Todas as funções críticas com teste |
| Deploy | Serviço systemd | `quant-openbot-paper.service` com linger |

---

## 4. Gates de Promoção

### Gate 1: Backtest → Paper
- [x] Walk-forward OOS validado
- [x] Look-ahead bias e survivorship bias auditados
- [x] Estresse 2x taxas + 2x slippage
- [x] PF ≥ 1,25, Sharpe OOS ≥ 1,0, MaxDD < 10%, ≥ 100 trades

### Gate 2: Paper → Live
- [x] Código e testes locais concluídos
- [x] Ciclo demo OKX validado ponta a ponta
- [ ] Lighter Testnet: conta e API key pendentes
- [ ] Execução mínima contínua (7–14 dias ou 50 operações)
- [ ] Zero violações do Hard Risk Guardian
- [ ] Reconciliação contábil zero-divergência
- [ ] Webhook OpenBot configurado e testado

### Gate 3: Auditoria Histórica
- [x] 945 arquivos L2 processados (2.720.698 cotações)
- [x] Replay estrito consolidado
- [ ] G8: Catálogo datado e bid/ask integral (ABANDON declarado)

---

## 5. Matriz de Conformidade Atual

| Pilar Diretriz | Status | Ação Pendente |
|----------------|--------|---------------|
| Execução Maker/Post-Only | ⚠️ Parcial | Configurar LIMIT post-only como default no executor |
| Sizing Híbrido + 0,75% | ⚠️ Em adequação | Wire completo de sizing.go; reduzir teto de 1,5% → 0,75% |
| Scale-Out + Time-Stop | ⚠️ Parcial | Implementar ScaleOutTargets e MaxHoldingPeriod no tracker |
| Filtros de Regime | ⚠️ Parcial | Formalizar enum de regimes em models |
| Gates Anti-Overfitting | ✅ Implementado | Adicionar CLI evaluate-gate |
| Decimal + Clock | ⚠️ Parcial | Migrar modelos financeiros restantes para decimal |

---

## 6. Riscos Conhecidos e Mitigações

| Risco | Impacto | Mitigação |
|-------|---------|-----------|
| Feed paper = Binance público | Sem rede → bloqueio de execução | Dados sintéticos identificados; fail-closed |
| Fila webhook em memória | Reinício perde sinal pendente | Aceito; próximo ciclo reavalia gatilhos |
| Grid paper-only | Não funciona em modo autenticado | By design; grid é escada finita com inventário único |
| Kill-Switch sem desbloqueio auto | Requer intervenção manual | By design; segurança sobre conveniência |
| float64 em modelos | Imprecisão financeira | Migração progressiva planejada |
| G8 abandonado | Limitação na paridade histórica | Documentado; interpretar resultados com caveat |
| Conta OKX Brasil sem perpétuos | Impossível validar live na OKX | Usar Lighter ou outra venue liberada |

---

## 7. Roadmap Pós-Baseline

### Fase 1: Adequação às Diretrizes Mandatórias
1. Reduzir teto de risco para 0,75% em `guardian.go`
2. Wire completo de `sizing.go` (Kelly + VolTarget)
3. Implementar scale-out e time-stop no tracker
4. Formalizar enum de regimes em `models`
5. Migrar modelos financeiros restantes para `decimal.Decimal`

### Fase 2: Validação Externa
1. Emitir credencial Lighter Testnet
2. Validar venue-probe + ciclo completo na Lighter
3. Configurar e testar webhook OpenBot
4. Executar paper contínuo por 7–14 dias

### Fase 3: Melhoria de Estratégias
1. Avaliar performance das estratégias existentes no holdout L2
2. Explorar novos sinais de microestrutura (order flow imbalance, VWAP deviation)
3. Implementar ensemble de estratégias com alocação dinâmica por regime
4. Backtest walk-forward com janela deslizante

### Fase 4: Produção
1. Promover para live com capital mínimo
2. Monitorar aderência estatística paper vs live
3. Escalar gradualmente sob supervisão do Hard Risk Guardian