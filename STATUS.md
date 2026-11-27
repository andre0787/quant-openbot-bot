# Remediação da auditoria quant

- Baseline `35e4d8d16c47fbb2175c1b303e80fa3c098bfe00`. Cópia por lista positiva da árvore fonte, sem credenciais, bancos, logs, binários ou estados PAPER reais.
- A baseline passou em `go test -race ./...` e confirmou os sete sintomas em `audit/replay_baseline.py`.
- A CLI corrigida passou nos sete casos e na prova de concorrência e outbox. Stop com gap saiu a 89,98 após slippage e tick. Perda modelada até o stop com taxas e slippage foi US$ 0,749561 para a conta sintética de US$ 100. O gap observado pode exceder essa estimativa.
- `bash audit/verify.sh baseline`, `regressions`, `risk`, `accounting`, `suite` e `study` verificaram a entrega. `go test -v -race ./internal/backtest/...` e `go vet ./...` também passaram. A segunda execução histórica produziu um resultado idêntico byte a byte.
- Dados públicos versionados em `audit/data/`, `audit/protection/`, `audit/marks/` e `audit/spreads_before_dev.json.gz`. A integridade é conferida com `audit/DATA.sha256`.
- A validação final reprovou no nominal e no estresse. PnL líquido de −US$ 19,67 e −US$ 29,46, respectivamente. Métricas, premissas e limitações em `audit/RESULTADOS.md` e `audit/final-results.json.gz`.
- A divergência histórica comunicada de US$ 9,52 segue sem causa demonstrada. `audit/MIGRACAO.md` descreve revisão em cópias e consolidação com capital independente.
- Pendência de evidência G8. O bid/ask contínuo e o catálogo datado não entraram no conjunto. A homologação atual também não prova seleção historicamente disponível. Consulte `GATES.md`.
- Relatório, patch, resultado congelado e instruções foram encaminhados ao Trader Chefe. A mensagem entrou na fila para revisão independente.
- `audit/remediacao.patch` passou em `git apply --check` sobre a baseline em clone temporário. `audit/revisao.bundle` transporta o histórico e os dados públicos.

## Retorno da revisão independente

- Entrega recuperável via `papertrade sync --json --retry-pending` e `papertrade outbox`. O consumidor isolado `audit/consume_outbox.py` grava um recibo idempotente antes do ACK. A integração encerrou um processo entre o recibo e o ACK e recuperou a pendência com um único recibo.
- A migração abre, identifica e lê cada origem no mesmo descritor. Bloqueia caminho duplicado, alias, symlink e hardlink sem criar JSON de destino. A divergência por origem mantém o bloqueio mesmo se o total se compensar. Caso limpo e nova consolidação também foram verificados.
- A comparação mantém US$ 2.000 agregados em todos os braços e testa a CLI com dois arquivos separados e um comum. Todos os braços reprovaram no fator de lucro. Os resultados congelados do estudo original permanecem byte a byte.
- O inventário da OKX listou 945 arquivos L2 em 19/09 a 21/11/2026 UTC, com 113,77 GB compactados. A série integral e o cadastro datado seguem fora da evidência de paridade. Consulte `audit/REVISAO-TOPOLOGIA.md`.
- `bash audit/verify.sh delivery`, `topology`, `study` e `suite`, `go vet ./...` e `git diff --check` passaram.

- Fixture exata do achado de migração coberta em `audit/replay_review.py`. A CLI de `3820409` reproduziu o desbloqueio. A revisão `5d1501e` bloqueou o mesmo destino após `status --json` e sincronização, preservou as duas posições ETH e registrou −9,52 e +9,52 sem ajustes. O controle com as duas origens reconciliadas abriu BTC com a mesma cotação. `bash audit/verify.sh delivery` e `go test -race ./...` passaram.

## Evidência histórica L2

- Pilotos integrais AAPL e ETH de 20/10/2026 UTC. Cada um forneceu 2.879 de 2.880 cotações de 30 segundos. O ETH de 524,75 MB levou 36,21 s para transferir e 90,71 s para reconstruir. A verificação independente de AAPL conferiu 14 cotações. Os arquivos omitem IDs de sequência.
- A conversão observada por barra ficou disponível para os 15 contratos em 1.944 horas por ativo. Sem continuidade verificável para tick, lote e mínimo datados, os replays estritos do piloto ficaram bloqueados e registraram zero trades. A coleta de L2 prossegue independente dessa lacuna.
- Ingestão retomável dos 945 arquivos iniciou às 10h23 de São Paulo, em 23/11/2026. Estimativa inicial de 4 a 8 horas. O progresso segue em `audit/l2/work/full-ingestion.log`. Ao terminar, o processo grava os dois replays estritos e o código de saída. Consulte `audit/l2/PILOTO-L2.md`.
- Retomada às 14h20 de São Paulo. A ingestão estava ativa e já havia publicado 791 de 945 checkpoints, sem falhas registradas. Faltavam cerca de 22 GB no balanço seguinte. Pela vazão média acumulada, a previsão revisada é cerca de uma hora para concluir.
- A rodada de 15h15 fechou com 925 checkpoints e 20 falhas por DNS transitório (`static.okx.com`) em 18/11 (TSLA, UNI, XAU), 19/11 (15 ativos) e 20/11 (AAPL, ARB). A retomada das 15h54 reaproveitou o cache e baixou apenas os 20 pendentes: `{"jobs": 945, "failures": 0}`, código de saída 0, em `audit/l2/work/full-ingestion-retry.log`. Nenhum checkpoint foi descartado ou refeito.
- A conferência final validou 945/945 arquivos. Foram 2720698 cotações de 30 segundos e 271258 pontos usados na grade de cinco minutos. O estudo estrito encontrou 0 pontos com cadastro integral e 0 trades na validação nominal e sob estresse. Evidência em `audit/l2/RELATORIO-FINAL.md`.
- Os dois replays estritos foram regerados sobre o conjunto completo em 16h01 (`strict-complete.json.gz` e `strict-topology-complete.json.gz`) e `audit/finalize_l2_history.sh` terminou com código 0, emitindo `RELATORIO-FINAL.md`, `coverage-final.json` e `CHECKPOINTS.sha256` (945 linhas, conferido por `sha256sum -c`). Marco L2B fechado; L2C permanece como lacuna de cadastro datado.
- A conferência final validou 945/945 arquivos. Foram 2720698 cotações de 30 segundos e 271258 pontos usados na grade de cinco minutos. O estudo estrito encontrou 0 pontos com cadastro integral e 0 trades na validação nominal e sob estresse. O cadastro derivado do livro liberou 271258 pontos e 487 trades no holdout, sem aprovação (fator de lucro 0.944 nominal e 0.851 no estresse). Evidência em `audit/l2/RELATORIO-FINAL.md`.
