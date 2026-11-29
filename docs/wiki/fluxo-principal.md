# Fluxo principal

1. `cmd/engine/main.go:main` cria contexto cancelado por SIGINT/SIGTERM, lê `config.Load`, abre SQLite e chama `execution.Build`.
2. Em paper usa `exchange.NewPaperAdapter`; nos modos autenticados faz `Probe`, exige alimentação de mercado e cria `execution.Manager` e `engine.NewWithVenue`. Erros de inicialização encerram o processo.
3. `Orchestrator.Step` busca 250 candles, exige ao menos 201 e valida preço e idade do último candle. Em seguida lê estado, métricas e posição, calcula indicadores e processa a reconciliação quando aplicável (`internal/engine/orchestrator.go`).
4. O daemon executa um ciclo imediatamente e depois a cada cinco segundos. Em paralelo, atualiza proteção do monitor a cada 30 segundos e executa o scanner no intervalo definido em `internal/monitor/`. O servidor HTTP fica em `127.0.0.1` na porta configurada e é desligado no cancelamento.
5. `ApplyProposalWithContext` encaminha propostas pelo fluxo de validação e execução; `KillWithContext` implementa o acionamento de emergência. Consulte também `internal/risk/guardian.go` e `internal/engine/reconciliation.go` para as condições efetivas.

Com `--once`, o processo executa um único `Step` e encerra, sem iniciar o servidor ou os loops periódicos. Uma falha no ciclo periódico é registrada e o próximo ciclo continua; não se deve inferir que toda falha encerra o processo.
