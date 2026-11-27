# Gates da ampliação de cobertura

OWNS: cmd/engine/**, cmd/quant-cli/explore.go, internal/backtest/**, internal/monitor/**, internal/venues/okx/market*.go, internal/web/**, docs/qa/cobertura-2026-11-19*.json

Scope: Comparar estratégias e colocar a varredura de mercado ampliada no painel.

- [x] G1: O código compila e passa nos testes do repositório.
  CHECK: make verify
  EXPECT: verification passed
  EVIDENCE: make verify e make verify-execution executados diretamente em quant-openbot-bot, ambos com saída 0.

- [x] G2: O estudo compara 2h e 4h no universo ampliado com custos e teto de alavancagem explícitos.
  EVIDENCE: Os dois JSONs passaram na conferência jq com 98 pares, 26 variantes, margem de US$ 10, teto 3x, taxas e derrapagem.

- [x] G3: O serviço e o painel apresentam cobertura medida com dados públicos e candles fechados.
  EVIDENCE: systemd active. API confirmou 75 pares e 150 leituras, painel renderizou os mesmos dados e Telegram confirmou a mensagem 79252 com os quatro sinais.

- [ ] G4: A OKX Demo autentica a chave configurada e permite validar a execução.
  EVIDENCE: venue-probe saiu com código 1 e a OKX retornou 401/50110.

ABANDON: G4 A chave Demo não autoriza o IP atual. O usuário autorizou seguir com o feed público e os sinais simulados sem ordem na corretora.
