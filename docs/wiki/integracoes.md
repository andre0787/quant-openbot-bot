# Integrações

- **Paper e dados Binance:** `internal/exchange/adapter.go` implementa `PaperAdapter`, consulta dados públicos da Binance Futures e simula ordens. O adaptador identifica quando usa dados sintéticos; o snapshot expõe a origem.
- **OKX Demo:** `internal/venues/okx/` implementa cliente, mercado e WebSocket. `execution.Build` carrega JSON com `api_key`, `secret_key` e `passphrase`; a inicialização executa `Probe`.
- **Lighter Testnet:** `internal/venues/lighter/` usa o SDK Go e implementa cliente, adaptador e WebSocket. O JSON contém `api_private_key`, `account_index` e `api_key_index`.
- **Webhook opcional:** `cmd/engine/main.go:loadNotifier` e `internal/notify/webhook.go` configuram notificações ao estrategista, quando a URL estiver definida.

`internal/execution/build.go` exige arquivo regular de credenciais sem permissões para grupo ou outros. `config.Load` exige confirmação explícita do modo autenticado. Não coloque credenciais no repositório.

O contrato em `internal/venues/venue.go` distingue confirmação de envio de preenchimento; a execução consulta ordens e reconcilia estado. `venues.Reconcile` sinaliza divergências de posição ou proteção, e `internal/engine/reconciliation.go` contém a reconciliação de segurança. Erros de conexão e dados devem ser analisados no caminho específico: o processo não trata todas as falhas da mesma forma.
