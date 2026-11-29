# Estratégias

`internal/backtest/scan.go:Families` registra famílias de pesquisa: cruzamento de EMAs, rompimento Donchian, reversão RSI, bandas de Bollinger, momentum, score bullish e confirmação dupla. Suas implementações incluem `internal/backtest/strategies.go`, `composite.go` e `confirmation.go`. Há outras simulações em `internal/backtest/`, incluindo breakout, VWAP, funding e pares. `internal/engine/grid.go` e `ensemble.go` tratam de lógica do motor; sua presença é distinta da seleção no scanner de backtest.

Para acrescentar uma estratégia ao scanner histórico:

1. Implemente `backtest.Strategy` (`Name()` e `Plan([]models.Candle)`) definido em `internal/backtest/backtest.go`. `Plan` contém `Target` e `StopFrac` por candle; a interface exige que a decisão não consulte candles futuros.
2. Adicione parâmetros à família em `Families` e, para uma família nova, atualize `FamilyOrder` em `internal/backtest/scan.go`.
3. Escreva testes de causalidade e comportamento e use os mecanismos de simulação e walk-forward existentes (`internal/backtest/walkforward.go`). A inclusão no scanner não habilita execução automática nem comprova aprovação para operar.

Os critérios de promoção e risco estão em [AGENTS.md](../../AGENTS.md); resultados históricos devem ser avaliados separadamente da implementação da estratégia.
