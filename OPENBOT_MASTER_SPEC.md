# Quant OpenBot — entrega de desenvolvimento

Estado em 15/11/2026: **paper trading operacional; camada de execução autenticada implementada e testada localmente, aguardando credencial emitida pelo titular**. O projeto completo não está certificado para operar capital real.

## Implementado e verificado

- Go: EMA 9/21/200, RSI 14, ATR 14, Bandas de Bollinger e Volume Z.
- Hard Risk Guardian: teto absoluto de 5x, risco máximo de 1,5% e bloqueio diário a 3%. A configuração padrão é mais restrita: 3x e 1%.
- Propostas de alavancagem são limitadas ao teto configurado. Entradas em HIGH_VOL_PAUSE são rejeitadas. CLOSE_ALL continua disponível quando os limites bloqueiam novas entradas.
- Grid paper persistente: cinco níveis de compra e cinco de venda, uma posição por vez. Cada nível é consumido uma vez. Para rearmar, é necessária outra proposta SET_GRID. Entradas passam pelo mesmo guardião e contabilização das demais ordens. Não é um grid com dez posições simultâneas.
- O nível é consumido antes da tentativa de execução: uma interrupção pode consumir uma oportunidade, mas não reproduz automaticamente uma ordem. A rejeição é auditada; a substituição do grid é explícita.
- SQLite WAL, posição e variação de caixa em transação, auditoria de decisões. O bloqueio diário expira no próximo dia UTC; o Kill-Switch manual permanece ativo.
- CLI, API e dashboard com arquivos HTMX/Alpine locais, inspeção desktop/móvel e teste do botão Kill-Switch.
- MCP oficial por stdio: quant_snapshot, quant_propose e quant_panic. Registrado no OpenBot como quant-guardian; disponível a todos os agentes deste servidor a partir do próximo turno.
- Cliente OKX V5 Demo: assinatura HMAC, metadados de contrato, consulta de ordem, cancelamento e envio de proposta pelo guardião com stops anexos.
- Cliente Lighter Testnet: assinador oficial Go v1.0.12, descoberta de mercados, nonce serializado, alavancagem isolada, grupo entrada/SL/TP e cancelamento por mercado.
- Contrato neutro de corretora (`internal/venues/venue.go`): conta, posição, ordem, ack, `Reconcile` e normalização de estados. A reconciliação é fail-closed: exposição não explicada ou stop ausente bloqueiam novas entradas, nunca o fechamento.
- Fechamento e cancelamento são **sempre com escopo**: `ClosePosition(models.Position)` reduz exatamente o tamanho registrado no ledger local (ordem reduce-only) e recusa quando a corretora expõe menos que o ledger; `CancelOrders(symbol, clientIDs)` cancela somente client order IDs do bot, com lista vazia como no-op. Posições e ordens abertas à mão na mesma conta nunca são tocadas — não existe `CloseAll`/`CancelAll` por instrumento no contrato.
- Executor de execução (`internal/execution`): intenção gravada em SQLite antes do envio, ack nunca vira posição, adoção apenas de fill consultado por client order ID, timeout com cancelamento, consulta de envio incerto sem reenvio cego, recuperação no reinício, fechamento antes de cancelamento e reconciliação de proteção.
- Modos de execução: `paper` (padrão), `okx-demo` e `lighter-testnet`. Modo autenticado exige simultaneamente `EXECUTION_MODE`, `VENUE_EXECUTION_CONFIRM` idêntico e arquivo de credencial `0600` fora do projeto. O motor roteia abertura, fechamento, cancelamento e sincronização de patrimônio pelo venue; o grid é recusado em modo autenticado.
- `quant-cli venue-probe`: diagnóstico autenticado somente-leitura (saldo, posições, ordens abertas, reconciliação), sem enviar, cancelar ou fechar nada.
- Os clientes devolvem confirmações de recebimento, **não posições executadas**; nenhuma ordem real ou demo foi enviada até aqui.
- Emissor de sinais OpenBot: HMAC, identificação de entrega, retentativa com o mesmo corpo/ID e intervalo mínimo de 30 minutos por símbolo/motivo. A fila e o intervalo são mantidos em memória: uma reinicialização perde o sinal pendente, e o próximo ciclo reavalia os gatilhos.

## Evidências

`make verify` compila, executa go vet e testes com detector de concorrência e cobertura. Os alvos verify-core, verify-engine, verify-grid, verify-venues, verify-execution, verify-mcp, verify-notify e verify-performance passaram. Os testes de API usam servidores locais controlados; os testes de contrato público (`QUANT_LIVE_CONTRACT=1`) consultam candles, funding e mercados reais da OKX e da Lighter sem autenticação e não enviam ordens. Nada disso equivale a uma execução autenticada nas corretoras.

GATES.md registra **10 critérios satisfeitos, 1 pendente (G4) e 0 abandonados**. O executor geral retorna 1 por causa desse critério de integração externa, não por falha nos testes locais. O registro está em docs/qa/gate-verification.log.

O benchmark de 250 candles mais o guardião ficou abaixo de 1 ms em média; o valor da última execução está em docs/qa/performance.log. O benchmark exclui rede, banco, assinaturas criptográficas e latência da corretora; não demonstra latência máxima nem percentil 99 do daemon.

A amostra real compacta do MCP ocupou 156 tokens em cl100k_base e 158 em o200k_base. Uma variante de teste com posição ocupou 193 e 196, respectivamente. Esses números são medidas dessas amostras, não um limite formal para qualquer símbolo/valor. Evidências em docs/qa/snapshot-token-budget.json e docs/qa/mcp-snapshot.json.

A varredura govulncheck v1.9.0 terminou com "No vulnerabilities found". A dependência Go Ethereum foi atualizada para v1.17.0 para corrigir os problemas apontados no SDK. Isso não substitui auditoria de segurança. Registro em docs/qa/vulnerability-scan.log.

A verificação de 15/11/2026 (`make verify` e `make verify-execution`, saída 0) está em docs/qa/verification-2026-11-15.log, junto com o teste do `venue-probe` em modo paper e o comportamento do caminho autenticado com credencial inválida (HTTP 401 da OKX, sem envio de ordens).

## Execução local

Requer Go 1.26. Nesta máquina: `~/.local/opt/quant-go/go/bin`. Execute `make build` e `make verify`. `./bin/quant-engine --once` executa um ciclo. `./bin/quant-cli snapshot` consulta o estado; `propose --json` envia uma proposta e `panic` ativa o bloqueio manual.

`EXECUTION_MODE` seleciona `paper` (padrão), `okx-demo` ou `lighter-testnet`. Modo autenticado exige também `VENUE_EXECUTION_CONFIRM` com o mesmo valor e `VENUE_CREDENTIALS_FILE` apontando para JSON `0600` fora do projeto; qualquer ausência impede a inicialização. `./bin/quant-cli venue-probe` valida credencial, saldo, posições, ordens abertas e reconciliação sem enviar nada. Detalhes em `.env.example` e HANDOFF.md.

O serviço de usuário `quant-openbot-paper.service` está habilitado e ativo. O usuário possui linger habilitado, permitindo a continuidade do serviço após logout. O instalador validado é deploy/install-paper-service.sh. O dashboard está em http://127.0.0.1:8080, restrito ao computador que executa OpenBot.

Após os testes de interface, o serviço ficou com Kill-Switch manual ativo, sem posições e sem grid pendente. Nenhuma ordem foi enviada à OKX ou à Lighter. Não há ferramenta de desbloqueio automático do Kill-Switch manual.

O feed paper ainda usa candles públicos da Binance Futures. Na falha da rede, identifica dados sintéticos e bloqueia execução. Dados sintéticos não fecham posições. Gaps, ausência de rede e interrupções do processo podem impedir fechamento ou superar a perda projetada.

## Integração OpenBot pendente de configuração

A rotina webhook "QuantStrategist — sinais paper" foi criada **desativada**, ID 5b0a8b70-15de-4628-99b7-09a53b87e8da. O emissor segue o contrato retornado pelo OpenBot. A pessoa responsável deve gerar o segredo na própria rotina, configurar a origem autorizada e só então ativá-la. O segredo não foi gerado, solicitado nem copiado para o projeto.

O programa recebe OPENBOT_WEBHOOK_URL e OPENBOT_WEBHOOK_SECRET_FILE; o segundo aponta para arquivo externo ao projeto com permissão 0600. A alteração de ambiente do serviço e o teste de entrega autenticada ficam para a configuração acompanhada. Nenhum agendamento alternativo foi criado.

## Pendências necessárias para G4

A parte de código e os testes locais estão concluídos; o que resta é externo e exige o titular da conta.

1. OKX: a conta usada não tem acesso a perpétuos no Brasil, nem em Trading simulado, e o formulário de chave de API oferece apenas Spot — `docs/qa/okx-perps-brazil.txt`. A emissão da chave exige verificação em dois fatores do titular. Nenhuma contramedida de região foi tentada.
2. Lighter: falta a conta Testnet financiada e a API key emitida pelo titular. Validar vínculo da chave, nonce e permissões com `quant-cli venue-probe`.
3. Escolher o venue autenticado de perpétuos: Lighter Testnet (adaptador pronto) ou outra corretora demo liberada no Brasil, que exigiria adaptador novo sobre o mesmo contrato.
4. Executar uma entrada mínima de demonstração e verificar fill, stop anexado, fechamento, taxas/funding e reconciliação antes de considerar o modo autenticado validado.
5. Configurar e testar o webhook do estrategista no OpenBot. A emissão e a validação de assinatura foram testadas localmente; nenhuma entrega à rotina foi tentada sem o segredo.

## Fontes dos contratos

- OKX V5: https://www.okx.com/docs-v5/en/
- Lighter Go oficial: https://github.com/elliottech/lighter-go
- Lighter Python/API: https://github.com/elliottech/lighter-python
- MCP Go oficial: https://github.com/modelcontextprotocol/go-sdk
- Contrato de webhook: retorno de create_webhook_routine do OpenBot, em 14/11/2026.
