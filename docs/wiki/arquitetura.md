# Arquitetura

O executável `cmd/engine/main.go` monta configuração, armazenamento, alimentação de mercado, execução e servidor web. `cmd/quant-cli/` contém comandos de operação e análise; os demais diretórios em `cmd/` contêm ferramentas específicas de estudo e dados.

| Caminho | Responsabilidade |
| --- | --- |
| `internal/config/` | Leitura e validação das variáveis de ambiente. |
| `internal/engine/` | Orquestração, grid, ensemble e reconciliação. |
| `internal/risk/` | Guardian, dimensionamento e regras de margem. |
| `internal/exchange/` | Adaptador de mercado e execução simulada para paper. |
| `internal/venues/` e `internal/execution/` | Contrato de corretora, clientes OKX/Lighter e gestão de execução autenticada. |
| `internal/storage/` | Persistência SQLite. |
| `internal/indicators/` e `internal/microstructure/` | Indicadores e inspeção de livro de ordens. |
| `internal/backtest/` e `internal/mc/` | Simulações históricas e Monte Carlo. |
| `internal/papertrader/` | Histórico, orçamento e reconciliação de paper trading. |
| `internal/monitor/`, `internal/web/`, `internal/notify/` | Monitoramento, dashboard e notificações. |
| `internal/models/`, `internal/audit/`, `internal/ops/` | Modelos compartilhados, auditoria e operações. |

O contrato `venues.Venue` está em `internal/venues/venue.go`. `engine.Orchestrator` recebe armazenamento e adaptadores; `execution.Manager` faz a ponte com a venue. Os módulos de backtest são ferramentas de pesquisa e não implicam que cada estratégia opere automaticamente no daemon.
