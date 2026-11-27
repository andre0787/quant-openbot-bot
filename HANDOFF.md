# Retomada com o usuário

Estado em 15/11/2026: **paper trading operacional; ciclo completo validado na OKX Demo (entrada, stop anexado, fechamento e reconciliação).** Nenhuma ordem real foi enviada. Leia OPENBOT_MASTER_SPEC.md antes de habilitar execução externa.

## O que está rodando agora

- Motor paper em serviço systemd de usuário: quant-openbot-paper.service (`execution_mode=paper`).
- Dashboard local: http://127.0.0.1:8080.
- Kill-Switch manual ativo; sem posição aberta e sem grid pendente.
- MCP quant-guardian registrado e validado por stdio contra a API em execução.
- Rotina QuantStrategist criada desativada; nenhum agendamento de negociação ativo.

## O que mudou desde a rodada anterior

- **Fechamento e cancelamento com escopo**: o contrato de venue não tem mais `CloseAll`/`CancelAll` por instrumento. `ClosePosition(models.Position)` envia ordem reduce-only exatamente no tamanho do ledger local e recusa quando a corretora mostra menos exposição; `CancelOrders(symbol, clientIDs)` cancela apenas client IDs do bot e trata lista vazia como no-op. `manager.CancelAll` monta a lista a partir das intenções não resolvidas no SQLite. Posições e ordens abertas à mão na mesma conta ficam intocadas — coberto por testes nos dois adaptadores e no executor.
- Ciclo demo validado ponta a ponta: OPEN_LONG BTC-USDT (2x, risco 0,1%, notional 3.134 USD) preencheu 0,0484 BTC @ 64.763,26 com stop 63.360,69 e alvo 66.863,73 anexados; `venue-probe` deu `OK`; fechamento pelo kill-switch zerou a posição e o probe final deu `EMPTY`, exit 0. Nenhuma posição do titular foi tocada.
- Dois defeitos encontrados nesse ciclo e corrigidos: saldo demo em USDT era ignorado (lia só USDC, `available=0`), e stop/alvo anexados aparecem na OKX como `ordType=oco`, não `conditional` (gerava DRIFT falso). Ambos com teste.
- A chave OKX criada antes no celular era **live** (`OKX HTTP 401 code 50101`) e não foi usada; a cópia local foi apagada. Ela deve ser revogada pelo titular.
- Cliente OKX agora decodifica o envelope JSON de respostas não-200 e reporta só o código numérico (nunca o corpo, que pode ecoar credenciais).
- `quant-cli venue-probe`: diagnóstico somente-leitura de autenticação, conta, posições, ordens e reconciliação.

## Estado do G4

Concluído para OKX Demo: autenticação, entrada com stop consultado na corretora, fechamento com escopo e reconciliação `OK` → `EMPTY`. Pendente apenas a Lighter Testnet (adaptador pronto, sem conta/API key emitida).

Nada disso autoriza dinheiro real. A chave em uso é de **Trading de demonstração**; o cliente só fala com o ambiente simulado (`x-simulated-trading: 1`).

## Cuidados com a conta

- A conta tem posições abertas pelo titular. O bot nunca as fecha nem cancela: o fechamento só reduz o tamanho registrado localmente e o cancelamento só toca client IDs gravados no diário de intenções.
- Se a reconciliação der `DRIFT`, o bot bloqueia novas entradas e não fecha nada por conta própria.
- Se a chave demo for recriada, o IP de confiança é `177.23.251.146`, com permissões Ler + Transacionar, mercado Perpétuo e BTC.

## Passo a passo para concluir

```sh
export PATH="$HOME/.local/opt/quant-go/go/bin:$PATH"
cd quant-openbot-bot
make verify && make verify-execution
```

1. Conferir a demo novamente:

```sh
EXECUTION_MODE=okx-demo VENUE_EXECUTION_CONFIRM=okx-demo \
VENUE_CREDENTIALS_FILE=$HOME/.config/quant/okx-demo.json \
SYMBOL=BTC-USDT ./bin/quant-cli venue-probe
```

   Saída esperada: `reconciliation.status` = `EMPTY` ou `OK`. `DRIFT` retorna 1 e bloqueia entradas.
2. Para repetir a validação: subir uma instância isolada (`DB_PATH` e `PORT` próprios) em `okx-demo`, postar uma proposta OPEN_LONG mínima, conferir `venue-probe` = `OK` e fechar pelo kill-switch; o probe final deve dar `EMPTY`. O paper em 8080 não é afetado.
3. Lighter Testnet: criar conta financiada e API key; gravar `{"api_private_key":"...","account_index":123,"api_key_index":2}` em arquivo 0600 fora do projeto e repetir o `venue-probe` com `EXECUTION_MODE=lighter-testnet`.
4. Na rotina OpenBot, gerar o segredo do webhook, configurar o emissor e validar uma entrega antes de ativar.

## Pendências conhecidas

- Grid continua paper-only: é uma escada finita com inventário único, não dez posições simultâneas.
- Fila de sinais do webhook é em memória: reinício perde o sinal pendente.
- Feed paper usa candles públicos da Binance Futures; sem rede o motor bloqueia execução.
- Sem ferramenta de desbloqueio automático do Kill-Switch manual.

## Credenciais e segredos

- `$HOME/.config/quant/okx-demo.json` (0600): chave **demo** com api_key, secret_key e passphrase.
- Cópias no Vault do OpenBot: `OKX_DEMO_CREDENTIALS` e `OKX_DEMO_PASSPHRASE`.
- Nenhum segredo entra no projeto, em logs, no chat ou no pacote fonte.

## Verificações desta rodada

- `gofmt -l .`, `go vet ./...`: limpos.
- `go test -race ./...`: todos os pacotes passam.
- `make verify`: saída 0.
- `make verify-execution`: saída 0.
- `venue-probe` após a entrada: `OK`; após o fechamento: `EMPTY`, exit 0.
- Gates: 11 satisfeitos (G4 incluído); resta a Lighter Testnet como escopo separado.

O pacote fonte exclui bancos locais, credenciais, logs de execução e binários. O banco paper local conserva o teste de SET_GRID e o Kill-Switch ativo.
