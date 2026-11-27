# Gates: remediação quant

OWNS: cmd/**, internal/**, audit/**, GATES.md, STATUS.md, go.mod, go.sum

Scope: simulador PAPER e revalidação histórica em cópia isolada.

- [x] G1: Baseline e sete defeitos reproduzidos com fonte e fixture temporária
  CHECK: bash audit/verify.sh baseline
  EXPECT: VERIFIED baseline
  EVIDENCE: baseline 35e4d8d e sete sintomas reproduzidos com CLI reconstruída.
- [x] G2: Sete regressões corrigidas no caminho normal da CLI
  CHECK: bash audit/verify.sh regressions
  EXPECT: VERIFIED regressions
  EVIDENCE: regressões da CLI com código 0 em 23/11/2026, inclusive duas invocações concorrentes e outbox.
- [x] G3: Risco, execução, proteção e universo aplicados no PAPER
  CHECK: bash audit/verify.sh risk
  EXPECT: VERIFIED risk
  EVIDENCE: verificações Go com detector de corridas, incluindo catálogo homologado, falta de funding no cadastro, spread anormal, tick inválido, quote antiga e kill switch persistente.
- [x] G4: Migração, reconciliação e persistência recuperáveis em fixture
  CHECK: bash audit/verify.sh accounting
  EXPECT: VERIFIED accounting
  EVIDENCE: fixtures com diferença histórica sintética, duas exposições ETH, funding, ajuste idempotente, outbox e renderização do histórico.
- [x] G5: Estudo versionado e reproduzível byte a byte
  CHECK: bash audit/verify.sh study
  EXPECT: VERIFIED study
  EVIDENCE: manifesto SHA-256 conferido e nova execução idêntica ao resultado congelado pelo cmp, com código 0.
- [x] G6: Suíte Go completa com detector de corridas
  CHECK: bash audit/verify.sh suite
  EXPECT: VERIFIED suite
  EVIDENCE: go test -race ./... com código 0 e go vet ./... com código 0.
- [x] G7: Patch, dados e evidências entregues ao Trader Chefe
  EVIDENCE: relatório, patch, resultados e instruções encaminhados ao Trader Chefe. A mensagem entrou na fila de revisão.
- [ ] G8: Paridade histórica validada com bid/ask integral e catálogo datado
  EVIDENCE: pendente. O estudo usa amostras L2 prévias, observações a cada cinco minutos e catálogo atual com data de listagem.

ABANDON: G8 O catálogo histórico por data e a sequência bid/ask integral não foram validados. A revisão quantitativa usa as amostras L2 verificadas e deverá preservar essa limitação ao interpretar os cortes.

- [x] R1: Entrega PAPER com repetição de pendências, destinatário idempotente e ACK após sucesso
  CHECK: bash audit/verify.sh delivery
  EXPECT: VERIFIED delivery
  EVIDENCE: bash audit/verify.sh delivery passou com falha simulada de transporte e reinício após recibo durável antes do ACK. Um único recibo.
- [x] R2: Migração barra aliases e divergências compensadas por origem
  CHECK: bash audit/verify.sh delivery
  EXPECT: PASS divergências compensadas bloqueiam
  EVIDENCE: A integração rejeitou caminho idêntico, alias, symlink e hardlink sem gravar destino. +9,52/−9,52 mantiveram o bloqueio por origem após reabrir e em nova consolidação. Caso limpo abriu normalmente.
- [x] R3: Comparação reproduzível dos dois estados independentes e do estado compartilhado
  CHECK: bash audit/verify.sh topology
  EXPECT: VERIFIED topology
  EVIDENCE: O teste da CLI comprovou o escopo dos filtros. bash audit/verify.sh topology e study produziram arquivos idênticos aos congelados.

- [x] L2A: Piloto integral com cotações causais, declaração de IDs ausentes e controle de sequência
  CHECK: bash audit/verify.sh l2-pilot
  EXPECT: VERIFIED l2-pilot
  EVIDENCE: AAPL e ETH completos, incluindo verificação independente de 14 cotações de AAPL.
- [x] L2B: Coleta dos 945 dias/ativos processada e replays estritos consolidados
  EVIDENCE: A conferência final validou 945/945 arquivos. Foram 2720698 cotações de 30 segundos e 271258 pontos usados na grade de cinco minutos. O estudo estrito encontrou 0 pontos com cadastro integral e 0 trades na validação nominal e sob estresse.
- [x] L2C: Fontes oficiais consultadas e lacuna de tick, lote e mínimo demonstrada
  EVIDENCE: audit/l2/PILOTO-L2.md, audit/l2/observed-multipliers.json e replays estritos do piloto.
