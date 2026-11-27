# Regras de Engenharia Quantitativa e Arquitetura Go (quant-openbot-bot)

Este documento define os padrões obrigatórios e inegociáveis para o desenvolvimento e manutenção do motor quantitativo.

## 1. Ordens & Execução
- **Preferência Limite / Post-Only:** Todas as ordens regulares de abertura e ajuste devem utilizar ordens limite e flags post-only (`maker`) para captura de spread e minimização de custos de corretagem.
- **Exceção de Saída de Emergência:** Saídas acionadas por violação de Stop-Loss determinístico ou pelo acionamento do Kill-Switch utilizam ordens a mercado para priorizar liquidação instantânea.
- **Relação Retorno/Custo:** Proibido abrir operações cujo retorno projetado seja inferior a 2,5x a soma de taxas, spread, slippage modelado e taxa de funding.

## 2. Dimensionamento (Sizing) & Alavancagem
- **Volatility Targeting + Kelly Fracionado:** O tamanho de posição deve ser inversamente proporcional ao ATR/volatilidade realizada do ativo e limitado a no máximo 0,25x da fração de Kelly.
- **Risco Máximo por Trade:** Limitado estritamente ao menor valor entre:
  * 0,75% do patrimônio líquido total da conta;
  * Teto imposto pela política de Drawdown Throttling (redução progressiva de risco em sequências perdedoras).
- **Proibição de Martingale:** Proibido qualquer aumento de posição perdedora que não faça parte de um orçamento de risco pré-fixado, registrado e aprovado determinística e matematicamente pelo Hard Risk Guardian.

## 3. Gestão Ativa de Saídas
- **Stop-Loss Obrigatório:** Calculado no momento da entrada com base em múltiplos de ATR e suportes/resistências estruturais.
- **Scale-Out Parcial:** Suporte a encerramento parcial em alvos pré-definidos de assimetria de risco/retorno (ex.: 1,5R e 2,0R).
- **Trailing Stop Adaptativo:** Deslocamento automático do stop loss para o breakeven (com compensação de taxas e custos) assim que atingido o primeiro gatilho de proteção, seguido por rastreamento de topos/fundos.
- **Time-Stop:** Fechamento forçado de posições estagnadas cuja permanência temporal não justifique a alocação de margem de oportunidade.

## 4. Filtros de Regime de Mercado
- **Declaração Explícita de Regime:** Toda estratégia deve declarar seus regimes permitidos (e.g., `BULL_TREND`, `BEAR_TREND`, `RANGE_GRID`, `LOW_VOL`).
- **Comportamento Fail-Safe:** Se o regime identificado pelo motor for incompatível ou houver choque de volatilidade (`HIGH_VOL_PAUSE`) ou alargamento anormal de spread, novas entradas são bloqueadas e o capital permanece em caixa.

## 5. Gate de Promoção Anti-Overfitting
- **Gate 1 (Backtest -> Paper):**
  * Validação Out-of-Sample (OOS) com Walk-Forward Analysis;
  * Ausência comprovada de look-ahead bias e survivorship bias;
  * Teste de estresse com 2x taxas de corretagem e 2x slippage;
  * Métricas mínimas: Profit Factor > 1.25, Sharpe Ratio OOS > 1.0, Max Drawdown < 10%, mínimo de 100 trades executados.
- **Gate 2 (Paper -> Live):**
  * Operação em tempo real (Paper) sem nenhuma divergência contábil de reconciliação;
  * Latência de execução controlada e monitorada;
  * Zero violações de limites de risco do Hard Risk Guardian;
  * Aderência estatística comprovada entre a curva paper e o modelo de backtest.

## 6. Padrões de Engenharia Go
- **Aritmética Financeira:** Proibido `float64` em qualquer cálculo monetário, notional, saldo, margem ou preço em produção. Utilizar `shopspring/decimal` ou aritmética inteira em base fixa (micros/centavos).
- **Tempo & Determinismo:** Todos os timestamps em UTC (`time.UTC`). Uso de interface `Clock` injetável para permitir testes determinísticos e reprodução causal perfeita.
- **Concorrência & Erros:** Propagação de `context.Context` em todas as rotinas; nunca silenciar erros (`_ = err` é estritamente proibido); tratamento explícito de todas as falhas; graceful shutdown com interceptação de SIGINT/SIGTERM.
- **Política Fail-Closed:** Falha de comunicação com corretora, atraso de feed ou inconsistência em estado resulta em parada de novas ordens e acionamento de reconciliação de segurança.
- **Auditabilidade & Segurança:** Logs estruturados em formato JSON; zero segredos, chaves ou senhas em arquivos de código ou saída de log.
- **Validação de Testes:** Todo commit ou alteração deve passar pelo comando de verificação `go test -race ./...` com retorno 0.

## 7. Protocolo Obrigatório de Entrega e Verificação
- **Em caso de Sucesso (`Verification Command` com exit 0):**
  Responder estritamente no formato:
  - *Arquivos criados/modificados:* lista objetiva com propósito de cada arquivo.
  - *Verificação executada:* comando exato rodado (`go test -race ./...`) e confirmação de exit 0.
  - *Cobertura e invariantes validadas:* edge cases financeiros, cenários de falha e regras do Hard Risk Guardian testados.
- **Em caso de Bloqueio (após 3 tentativas consecutivas com falha):**
  Parar imediatamente (sem afrouxar testes ou usar `t.Skip`) e reportar:
  - *Comando executado:* comando exato de verificação.
  - *Erro exato / stack trace:* saída literal da falha.
  - *Hipótese de causa raiz:* análise técnica concisa do problema.
  - *Decisão humana necessária:* definição ou destravamento necessário para continuar.
