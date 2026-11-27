# Gates: backtest histórica (estudo de estratégias)

Escopo: motor de backtest determinístico em Go, dados históricos da OKX, varredura walk-forward em várias moedas e relatório honesto (in-sample vs out-of-sample).

- [ ] B1: O motor de backtest compila e os testes provam custo, slippage, stop intrabar, gap e ausência de lookahead.
  CHECK: make verify-backtest
  EXPECT: backtest verification passed

- [ ] B2: O carregador baixa candles reais da OKX, pagina o histórico e agrega timeframes sem buracos.
  CHECK: go test -race -run 'TestFetch|TestAggregate|TestParse' ./internal/backtest
  EXPECT: ok

- [ ] B3: A varredura roda somente do cache local, com relatório JSON e Markdown reproduzíveis.
  CHECK: ./bin/quant-cli backtest --dir ~/.config/quant/candles --out docs/qa/backtest-2026-11-16 --symbols BTC,ETH,SOL,XRP,DOGE,ADA,AVAX,LINK,LTC,BCH,TON,SUI,BNB,DOT,TRX,ATOM,NEAR,APT,ARB,OP,INJ,TIA,SEI,PEPE
  EXPECT: backtest report written

- [ ] B4: O relatório separa in-sample de out-of-sample e declara o que não funcionou.
  CHECK: grep -q "Out-of-sample" docs/qa/backtest-2026-11-16.md && grep -q "não funcionou\|no edge\|sem vantagem" docs/qa/backtest-2026-11-16.md
  EXPECT: exit 0

- [ ] B5: O projeto inteiro continua verde e o pacote fonte é regenerado.
  CHECK: make verify && make verify-execution
  EXPECT: verification passed
