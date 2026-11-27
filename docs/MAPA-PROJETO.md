# Mapa do Projeto — Quant OpenBot

**Data:** 27/11/2026
**Commit Baseline:** `ef4f7f4`
**Go:** 1.26 | **Arquivos Go:** 130 | **Testes:** 55 suítes

---

## 1. Visão Executiva

Motor quantitativo em Go para trading de criptoativos e ativos tradicionais via perpétuos. Paper trading operacional, execução autenticada (OKX Demo validada; Lighter Testnet pendente), guardião de risco determinístico e pipeline de auditoria histórica L2.

**Status:** Não certificado para capital real. Gate G8 pendente.

---

## 2. Arquitetura por Camadas

```
┌─────────────────────────────────────────────────────┐
│                   cmd/ (Binários)                    │
│  engine · quant-cli · l2quote · omfetch · paperstudy │
├──────────┬──────────┬───────────┬───────────────────┤
│  engine  │   risk   │ execution │      venues       │
│ orchestr │ guardian │ executor  │ okx · lighter     │
│ grid     │ sizing   │ build     │ venue.go (contrato)│
├──────────┼──────────┼───────────┼───────────────────┤
│papertrade│ backtest │indicators │    storage        │
│ tracker  │ breakout │ EMA/RSI   │ SQLite WAL        │
│ reconcile│ pairs    │ ATR/BB    │                   │
│ migration│ regimeMR │ VolZ      │                   │
├──────────┴──────────┴───────────┴───────────────────┤
│  web (HTMX/Alpine) · notify (webhook) · MCP (stdio) │
│  monitor · microstructure · mc · audit · config      │
└─────────────────────────────────────────────────────┘
```

### Pacotes Internos (`internal/`)

| Pacote | Arquivos | Responsabilidade |
|--------|----------|------------------|
| `engine` | 4 | Orquestrador principal + Grid persistente (5 níveis C/V) |
| `risk` | 6 | Hard Risk Guardian, Sizing (Kelly/VolTarget), Margin Regime |
| `execution` | 4 | Executor fail-closed com intenção durável em SQLite |
| `venues` | 10 | Contrato neutro + adaptadores OKX V5 e Lighter Testnet |
| `papertrader` | 12 | Simulação, tracker, reconciliação, migração de contas |
| `backtest` | 22 | Motor histórico, estratégias (breakout, pairs, regime MR, leveraged) |
| `indicators` | 5 | EMA 9/21/200, RSI 14, ATR 14, Bollinger, Volume Z, Bullish Score |
| `storage` | 2 | SQLite WAL com transações |
| `web` | 2+templates | Dashboard HTMX/Alpine em :8080 |
| `notify` | 2 | Webhook OpenBot com HMAC e retentativa |
| `audit` | 3 | Auditoria estruturada de decisões |
| `config` | 3 | Configuração tipada com validação |
| `models` | 2 | Tipos financeiros centrais |
| `mc` | 2 | Simulação Monte Carlo |
| `microstructure` | 2 | Inspetor de livro L2 |
| `monitor` | 4 | Scanner de alpha e execução |
| `ops` | 2 | Manager operacional |

### Binários (`cmd/`)

| Binário | Propósito |
|---------|-----------|
| `engine` | Daemon principal (:8080) |
| `quant-cli` | CLI completa: snapshot, propose, panic, venue-probe, backtest, mc, mcp, audit, papertrade |
| `l2quote` | Ferramenta de cotação L2 |
| `omfetch/omreplay/omstudy` | Pipeline de dados de microestrutura |
| `paperstudy` | Estudo de paper trading com topologia |
| `adxcheck/soltest` | Utilitários de diagnóstico |

---

## 3. Fluxo de Dados

```
Candles (Binance Futures / OKX / Lighter)
        ↓
   Indicators (EMA, RSI, ATR, BB, VolZ)
        ↓
   Engine Orchestrator ←→ Risk Guardian (fail-closed)
        ↓                    ↓
   Paper Trader         Execution Intent (SQLite WAL)
        ↓                    ↓
   Tracker/Reconcile    Venue Adapter (OKX/Lighter/Paper)
        ↓                    ↓
   Position Ledger      Fill Confirmation → Reconcile
        ↓
   Dashboard (HTMX) + MCP (stdio) + Webhook (HMAC)
```

---

## 4. Gates de Qualidade (GATES.md)

| Gate | Status | Descrição |
|------|--------|-----------|
| G1 | ✅ | Baseline e 7 defeitos reproduzidos |
| G2 | ✅ | 7 regressões corrigidas na CLI |
| G3 | ✅ | Risco, execução, proteção aplicados no PAPER |
| G4 | ✅ | Migração, reconciliação e persistência recuperáveis |
| G5 | ✅ | Estudo versionado e reproduzível byte a byte |
| G6 | ✅ | Suíte Go completa com race detector |
| G7 | ✅ | Patch, dados e evidências entregues |
| G8 | ❌ | Paridade histórica com bid/ask integral e catálogo datado |
| R1 | ✅ | Entrega PAPER com ACK idempotente |
| R2 | ✅ | Migração barra aliases e divergências |
| R3 | ✅ | Comparação reproduzível dos estados |
| L2A | ✅ | Piloto integral AAPL/ETH |
| L2B | ✅ | 945 arquivos L2 processados |
| L2C | ✅ | Lacuna de tick/lote/mínimo demonstrada |

---

## 5. Conformidade com Diretrizes Mandatórias

| Pilar | Status | Gap |
|-------|--------|-----|
| 1. Execução Maker/Post-Only | ⚠️ Parcial | Default não é LIMIT post-only no executor |
| 2. Sizing Híbrido + Risco 0,75% | ⚠️ Em adequação | Teto atual 1–1,5%; sizing.go existe mas não fully wired |
| 3. Scale-Out + Time-Stop | ⚠️ Parcial | Trailing breakeven ok; scale-out e time-stop faltam |
| 4. Filtros de Regime | ⚠️ Parcial | HIGH_VOL_PAUSE funciona; enum formal falta |
| 5. Gates Anti-Overfitting | ✅ Implementado | CLI evaluate-gate pendente |
| 6. Decimal + Clock | ⚠️ Parcial | Clock injetável presente; float64 ainda em modelos |

---

## 6. Dependências Críticas

| Dependência | Versão | Uso |
|-------------|--------|-----|
| `shopspring/decimal` | v1.4.0 | Aritmética financeira exata |
| `modernc.org/sqlite` | v1.62.0 | Storage pure Go (sem CGO) |
| `elliottech/lighter-go` | v1.0.12 | SDK Lighter Testnet |
| `modelcontextprotocol/go-sdk` | v1.8.0 | MCP stdio |
| `ethereum/go-ethereum` | v1.17.0 | Criptografia (atualizado por segurança) |

---

## 7. Infraestrutura de Auditoria (`audit/`)

Pipeline Python completo:
- Ingestão L2: 945 arquivos, 2.720.698 cotações de 30s
- Replay baseline e correção de 7 regressões
- Verificação de proteção, derivação de specs
- SHA-256 versionado em `DATA.sha256` e `CHECKPOINTS.sha256`
- Relatórios: `RESULTADOS.md`, `RELATORIO-FINAL.md`, `REVISAO-TOPOLOGIA.md`

---

## 8. Pontos de Atenção para Próximo Agente

1. **float64 em modelos financeiros** — migrar progressivamente para `decimal.Decimal`
2. **Grid paper-only** — não funciona em modo autenticado
3. **Fila webhook em memória** — reinício perde sinal pendente
4. **Feed paper = Binance Futures público** — sem rede bloqueia execução
5. **Kill-Switch manual** — sem desbloqueio automático
6. **Lighter Testnet** — adaptador pronto, conta/key pendentes
7. **G8 abandonado** — catálogo datado não disponível; interpretar resultados com essa limitação