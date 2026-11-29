# Como rodar

O módulo requer Go 1.26 conforme `go.mod`. Com Go e acesso às dependências do módulo:

```sh
go mod download
make build
./bin/quant-engine --once
./bin/quant-engine
```

Por padrão o engine usa `paper`, SQLite em `./quant.db` e dashboard em `http://127.0.0.1:8080`. `--once` ainda busca dados de mercado. Para mudar configuração, exporte as variáveis desejadas antes de executar; consulte [configuração](configuracao.md). Modos autenticados exigem confirmação e credenciais privadas; veja [integrações](integracoes.md).

```sh
./bin/quant-cli snapshot
make test
go test -race ./...
```

O `Makefile` também oferece `make verify`, `make verify-execution` e verificações específicas. Testes e execução podem depender das ferramentas, rede ou recursos disponíveis no ambiente; consulte os testes e os comandos específicos antes de operar uma venue.
