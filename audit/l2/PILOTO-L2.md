# Livro histórico OKX e cadastro datado

O piloto processou dois arquivos diários integrais de 400 níveis de 20/10/2026 UTC e preservou as amostras compactas. Um terceiro dia de AAPL testou download incremental e retomada.

| Contrato | Arquivo | Transferência | Reconstrução | Eventos | Snapshots | Cotações a cada 30 s | Maior intervalo entre eventos |
|---|---:|---:|---:|---:|---:|---:|---:|
| AAPL-USDT-SWAP | 14,17 MB | 3,36 s | 3,43 s | 667.182 | 96 | 2.879/2.880 | 4,58 s |
| ETH-USDT-SWAP | 524,75 MB | 36,21 s | 90,71 s | 6.815.724 | 96 | 2.879/2.880 | 1,04 s |

Nas duas séries, a amostra de meia-noite antecede o primeiro snapshot. Todos os eventos mantiveram a ordem de horário e os livros reconstruídos tinham bid e ask válidos. Nenhum evento apresentou `seqId` e `prevSeqId`. Assim, a ordem temporal está verificada e a prova de completude por sequência segue indisponível. O reconstrutor verifica elos nos formatos que trazem sequência, suspende amostras após quebra até novo snapshot e limita a idade a 30 segundos. Um hiato superior a 60 segundos sem sequência suspende deltas até novo snapshot. As amostras guardam horário do evento-fonte, preços, quantidades do primeiro nível e SHA-256 do arquivo integral.

A verificação independente `audit/l2_verify_pilot.py` reconstruiu o arquivo AAPL com mapas e Decimal e conferiu 14 pontos distribuídos pelo dia. O spread observado de AAPL teve mediana de 0,2935 bp e P99 de 1,1754 bp. Em ETH foram 0,0416 e 0,0420 bp. Essas observações descrevem os dois dias processados e a granularidade disponível. [Arquivo L2 e formato público OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-historical-market-data)

## Ingestão da janela

O inventário contém 945 dias/ativos de 19/09 a 21/11/2026 UTC, fim exclusivo. O processo compartilha no máximo duas transferências ao mesmo tempo. Cada trabalhador mantém só um arquivo bruto temporário, limitado a 2 GiB, e publica o resumo compactado por dia após validar o arquivo integral. Um reinício reutiliza resumos já publicados. O maior item do inventário tem 862,87 MB. Somados, os arquivos indicam 113,77 GB compactados. O piloto mediu 4,21 a 14,49 MB/s e o ETH mais pesado demorou cerca de 127 segundos entre download e processamento. A estimativa inicial da ingestão completa com dois trabalhadores é de 4 a 8 horas, sujeita à taxa do serviço e ao tipo de arquivo.

```bash
bash audit/run_l2_history.sh
```

O processo em execução registra progresso em `audit/l2/work/full-ingestion.log`, checkpoints em `audit/l2/observed/` e código de saída em `audit/l2/work/exit-code`. A execução completa grava `audit/l2/strict-complete.json.gz` e `audit/l2/strict-topology-complete.json.gz`. Os arquivos brutos são processados em fluxo, sem descompactar o dia para disco.

## Cobertura do cadastro

- O catálogo público fornece valores atuais de `tickSz`, `lotSz`, `minSz`, `ctVal` e data de listagem. O campo `upcChg` contém mudanças futuras. O canal `instruments` transmite alterações quando acontecem. Essas fontes não reconstroem a configuração de setembro, outubro ou novembro retroativamente. [Documentação OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-instruments) · [Canal de instrumentos](https://www.okx.com/docs-v5/trick_en/#instrument-configuration)
- O changelog e os anúncios oficiais foram pesquisados para os 15 swaps e a janela de 01/09 a 21/11/2026. As publicações encontradas sobre outras classes ou datas não cobrem a janela. Desde 15/01/2026 a OKX aplica ajustes automáticos de tick e mínimo, geralmente sem anúncio. Para swaps, a documentação indica mudança de lote junto com o mínimo. A ausência de comunicado não prova estabilidade do cadastro. [Política de ajustes](https://www.okx.com/en-gb/help/okx-to-enable-automatic-adjustment-of-several-trading-parameters) · [Changelog](https://www.okx.com/docs-v5/log_en/)
- As 1.944 barras de 1h por contrato entre 01/09 e 21/11 observam uma razão única e exata de volume em moeda-base por volume em contratos para cada um dos 15 nomes. Isso evidencia a conversão efetiva nas barras. A evidência não determina o tick, o menor lote ou o mínimo operacional vigente. [Campos de volume das barras](https://www.okx.com/docs-v5/en/#market-data-rest-api-get-candlesticks-history)
- `dated-specs.json` ficou sem intervalos verificados com os quatro campos necessários. Os modos `observed` e `compare-observed` exigem intervalo e fonte datados. Nenhum deles carrega tick, lote ou mínimo do catálogo atual.

## Replay estrito do piloto

As amostras são reconstruídas a cada 30 segundos e o replay atual usa a grade de cinco minutos para manter a comparação com o estudo congelado. A cotação vem do último evento de ordem temporal válida e idade de até 30 segundos. O simulado compra no ask e vende no bid com slippage adverso. A entrada é limitada à quantidade visível no primeiro nível, arredondada ao lote verificado. A proteção só simula saída integral num ponto observado cujo lado tenha quantidade suficiente. A grade perde disparos e liquidez entre pontos. Ela não modela fila, latência real, execução parcial ao varrer níveis ou preenchimento garantido durante gaps.

O piloto teve 574 pontos observados de cinco minutos para AAPL em dois dias e 287 para ETH em um dia. Houve **zero pontos com cadastro integral verificado**. O replay nominal, o estresse e os comparativos de carteiras ficaram com zero trades, abaixo da amostra mínima. Isso indica insuficiência de dados de execução. Os resultados econômicos já congelados continuam referentes ao cenário de spread calibrado.

```bash
go run ./cmd/paperstudy observed audit/study.json audit/data audit/l2/pilot-ready audit/marks \
  audit/spreads_before_dev.json.gz audit/l2/dated-specs.json
go run ./cmd/paperstudy compare-observed audit/study.json audit/data audit/l2/pilot-ready audit/marks \
  audit/spreads_before_dev.json.gz audit/l2/dated-specs.json
go test -race ./...
```

A conferência final usa `audit/finalize_l2_history.sh`. O script espera a liberação da trava do corredor de ingestão, valida integridade, janela, ordem temporal, idade das cotações, spread e profundidade. Depois confronta a cobertura com ambos os replays e grava `RELATORIO-FINAL.md`, `coverage-final.json` e `CHECKPOINTS.sha256`. As estatísticas de spread p50 e p99 são amostrais na grade de 30 segundos.
