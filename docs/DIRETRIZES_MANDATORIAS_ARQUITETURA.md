# Diretrizes Mandatórias de Arquitetura e Engenharia Quantitativa

**Data de Registro:** 21 de Novembro de 2026  
**Repositório:** `quant-openbot-bot`  
**Escopo:** Motor Quantitativo, Hard Risk Guardian, Protocolos de Execução e Gestão de Carteira

---

## 1. Visão Geral e Princípios Fundamentais
Este documento consolida as diretrizes operacionais e técnicas mandatórias emanadas pelo titular para o desenvolvimento, execução e evolução da infraestrutura quantitativa do projeto. O objetivo central é **maximizar as métricas ajustadas ao risco (Sharpe, Sortino e Calmar líquidos)** através de uma política rigorosa de contenção de cauda (*tail risk*), alavancagem assimétrica consciente e engenharia de software determinística em Go.

---

## 2. Pilares Técnicos e Regras de Implementação

### Pilar 1: Ordens e Execução Cost-Aware
- **Prevalência Maker (Post-Only):** O motor de execução deve priorizar ordens limite com flag post-only para capturar spread e reduzir despesas de taxas taker, aumentando o retorno líquido por ciclo.
- **Exceção de Saída de Risco:** Ordens a mercado são restritas a execuções emergenciais:
  1. Disparo de Stop-Loss determinístico;
  2. Disparo do Kill-Switch manual ou automático.
- **Filtro de Fricção (2,5x):** Nenhuma ordem deve ser submetida se o retorno esperado projetado for inferior a 2,5x a fricção total estimada (taxa maker/taker + spread efetivo + slippage esperado + funding acumulado da janela).

### Pilar 2: Dimensionamento (Sizing) e Gestão de Alavancagem
- **Híbrido Volatility Targeting & Kelly Fracionado:**
  $$\text{Tamanho Nocional} = \min\left(\text{Sizing}_{\text{VolTarget}}, \text{Sizing}_{\text{Kelly}}\right)$$
  - $\text{Sizing}_{\text{VolTarget}} \propto \frac{1}{\text{ATR}_{14} \text{ ou Vol. Realizada}}$
  - $\text{Sizing}_{\text{Kelly}} \le 0,25 \times \text{Kelly Completo}$
- **Teto Estrito de Risco por Operação:** O risco máximo permitido por trade não deve exceder **0,75% do patrimônio líquido**, sujeito a atenuação adicional (*Drawdown Throttling*) em regimes de rebaixamento da curva de capital.
- **Proibição de Martingale Irrestrito:** É vetado qualquer incremento de posição perdedora ("preço médio") que não esteja respaldado por um orçamento matemático finito pré-computado e explicitamente validado pelo Hard Risk Guardian.

### Pilar 3: Gestão Ativa e Determinística de Saídas
- **Stop-Loss Estrutural na Entrada:** Todo trade aprovado nasce com nível de Stop-Loss inviolável calculado por ATR e estrutura técnica de preços.
- **Scale-Out Parcial:** Implementação determinística de saídas parciais (e.g., realização de 50% em 1,5R ou 2,0R) para amortizar risco da carteira.
- **Trailing Stop & Breakeven Ajustado por Custos:** Assim que a operação atinge o limiar de proteção (+1R ou percentual equivalente calibrado), o Stop-Loss deve ser automaticamente deslocado para o preço de entrada acrescido de uma margem que cubra integralmente as taxas de corretagem e slippage de saída (risco zero real).
- **Time-Stop:** Deslocamento e liquidação de posições cuja duração temporal exceda o horizonte estatístico projetado sem rompimento ou fluxo direcional, liberando margem para novos trades.

### Pilar 4: Filtros de Regime de Mercado
- **Contrato de Estratégia por Regime:** Cada estratégia deve declarar expressamente seus regimes operacionais válidos (`BULL_TREND`, `BEAR_TREND`, `RANGE_GRID`, `LOW_VOL`).
- **Política de Incompatibilidade:** Caso o classificador determinístico aponte divergência de regime, anomalia de volatilidade (`HIGH_VOL_PAUSE`) ou alargamento anômalo de spread, o sistema reduz o risco para zero e aloca 100% da cota em caixa livre.

### Pilar 5: Gate de Promoção Anti-Overfitting
1. **Gate 1: BACKTEST $\rightarrow$ PAPER**
   - Validação estritamente Out-of-Sample (OOS) e Walk-Forward;
   - Auditoria contra look-ahead bias e survivorship bias;
   - Estresse obrigatório com aplicação de **2x taxas nominais** e **2x slippage estimado**;
   - Critérios mínimos de aprovação:
     * Profit Factor $\ge 1,25$;
     * Sharpe Ratio OOS $\ge 1,0$;
     * Rebaixamento Máximo (Max Drawdown) $< 10\%$;
     * Amostra mínima de 100 trades.
2. **Gate 2: PAPER $\rightarrow$ LIVE**
   - Execução mínima contínua em Paper Trading (mínimo de 7 a 14 dias ou 50 operações);
   - Reconciliação contábil com zero divergência de posições e saldo;
   - Ausência total de incidentes de risco ou exceções no Hard Risk Guardian;
   - Rastreabilidade de latência e aderência estocástica aos resultados do backtest.

### Pilar 6: Padrões de Engenharia de Software em Go
- **Aritmética Decimal Exata:** Banimento de `float64` para valores financeiros. Adoção obrigatória de `github.com/shopspring/decimal` ou inteiros de base fixa.
- **Determinismo Temporal:** Uso obrigatório de UTC e injeção de dependência de `Clock` (`type Clock interface { Now() time.Time }`) para garantir testes reprodutíveis.
- **Concorrência e Tratamento de Erro:**
  - Propagação de `context.Context` em todo fluxo com I/O ou cancelamento;
  - Proibição absoluta de `_ = err` ou ignorar erros retornados;
  - Verificação estrita via `go test -race ./...`;
  - Tratamento de encerramento suave (*graceful shutdown*) sob sinais de sistema (`SIGINT`, `SIGTERM`).
- **Filosofia Fail-Closed:** Em caso de perda de conexão com a corretora, dados de candle desatualizados ou inconsistência em memória, o sistema veta novas entradas e entra em modo de proteção.
- **Auditabilidade e Segurança:** Logs estruturados em formato JSON; proibição de credenciais e segredos em repositório ou rastros de execução.

### Pilar 7: Protocolo Obrigatório de Entrega e Verificação
- **Em caso de Sucesso (`Verification Command` retornou exit 0):**
  Responder estritamente no formato:
  - *Arquivos criados/modificados:* lista objetiva com o propósito de cada arquivo.
  - *Verificação executada:* comando exato executado (ex.: `go test -race ./...`) e confirmação de exit 0.
  - *Cobertura e invariantes validadas:* edge cases financeiros, cenários de falha e regras do Hard Risk Guardian testados.
- **Em caso de Bloqueio (após 3 tentativas consecutivas com falha):**
  Parar imediatamente (sem afrouxar testes ou usar `t.Skip`) e reportar:
  - *Comando executado:* comando exato de verificação.
  - *Erro exato / stack trace:* saída literal da falha.
  - *Hipótese de causa raiz:* análise técnica concisa do problema.
  - *Decisão humana necessária:* definição ou destravamento necessário para continuar.

---

## 3. Matriz de Conformidade Atual e Plano de Ação

| Pilar | Status Atual no Repositório | Ação / Plano de Adequação |
|---|---|---|
| **1. Execução Maker / Limite** | Parcial (ordens mercado em paper, adaptadores OKX/Lighter suportam limite) | Configurar `ExecutionType=LIMIT` como padrão no módulo `internal/execution` e parametrizar `post_only=true`. |
| **2. Sizing Híbrido & Risco 0,75%** | Em adequação (atualmente 1% a 1,5% em `internal/risk/guardian.go`) | Implementar `internal/risk/sizing.go` com Volatility Targeting + Kelly $\le 0,25x$ e teto máximo de 0,75%. |
| **3. Gestão de Saídas (Scale-out & Time-stop)** | Parcial (Trailing Breakeven implementado em `internal/papertrader`) | Expandir `tracker.go` para suportar `ScaleOutTargets []float64` e `MaxHoldingPeriod time.Duration`. |
| **4. Filtros de Regime** | Implementado parcialmente (`HIGH_VOL_PAUSE` no Guardian) | Formalizar enum de regimes em `internal/models` e vincular à validação de propostas de estratégias. |
| **5. Gates Anti-Overfitting** | Implementado no motor de backtest | Adicionar comando `quant-cli evaluate-gate --backtest <path>` com validação automatizada dos 4 critérios de corte. |
| **6. Padrões Go (Decimal & Clock)** | Parcial (Clock injetável presente em venues; float64 usado em parte dos modelos) | Planejar migração progressiva dos modelos financeiros para `decimal.Decimal` sem quebrar compatibilidade da API externa. |

---

## 4. Próximos Passos Imediatos
1. Registrar e auditar este documento no repositório oficial.
2. Criar pacote `internal/risk/sizing.go` com testes unitários cobrindo Kelly Fracionado e Volatility Targeting.
3. Ajustar `internal/config/config.go` e `internal/risk/guardian.go` para reduzir o teto de risco por trade de 1,5% para 0,75%.
4. Manter verificação com `make verify` garantindo aprovação total.
