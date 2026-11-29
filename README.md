# Quant OpenBot

Motor quantitativo em Go, com paper trading, grid persistente, guardião de risco e camada de execução autenticada para OKX Demo e Lighter Testnet.

Modos: `paper` (padrão), `okx-demo` e `lighter-testnet`. O modo autenticado exige `VENUE_EXECUTION_CONFIRM` idêntico ao modo e um arquivo de credencial `0600` fora do projeto. Nenhuma ordem real foi enviada; o perpétuo da OKX está indisponível para esta conta no Brasil, inclusive em demonstração.

Leia [estado completo](OPENBOT_MASTER_SPEC.md), [retomada](HANDOFF.md) e [critérios](GATES.md).

## Documentação

Consulte o [índice da wiki](docs/wiki/README.md) para arquitetura, operação e configuração.

## Verificação

```sh
export PATH="$HOME/.local/opt/quant-go/go/bin:$PATH"
make verify
make verify-execution
make verify-performance
make verify-venues
```

## Uso

```sh
make build
./bin/quant-engine
./bin/quant-cli snapshot
./bin/quant-cli mcp
./bin/quant-cli venue-probe   # diagnóstico autenticado somente-leitura
```

O daemon escuta em 127.0.0.1:8080. Credenciais nunca devem ser adicionadas ao repositório.
