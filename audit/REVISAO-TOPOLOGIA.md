# Revisão da topologia PAPER

O estudo congelado `final-results.json.gz` valida a proposta unificada em um portfólio de US$ 1.000 com os 15 ativos e teto ETH de 5x. Os livros desse relatório são grupos por estratégia dentro da carteira. As variantes isoladas de desenvolvimento são sensibilidades. A comparação abaixo isola o desenho dos estados e o teto de alavancagem em três cenários fixos, sem nova seleção de estratégias.

A janela permanece de 17/10 a 21/11/2026 UTC, com fim exclusivo. Cada cenário começa com **US$ 2.000 agregados**. A carteira unificada tem US$ 2.000 próprios. Nos dois cenários separados, cada arquivo representa US$ 1.000 de capital independente. Os valores são pressupostos do experimento.

| Desenho | Custos | PnL líquido USD | Fator de lucro | Sharpe | Sortino | Calmar | Drawdown | Trades |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| Unificado 5x | Nominal | −19,67 | 0,64 | −2,11 | −3,17 | −3,31 | 2,96% | 288 |
| Unificado 5x | Estresse | −29,46 | 0,58 | −3,23 | −4,52 | −4,38 | 3,27% | 290 |
| Dois estados 5x | Nominal | −9,06 | 0,67 | −0,82 | −1,36 | −1,61 | 2,87% | 298 |
| Dois estados 5x | Estresse | −19,59 | 0,60 | −1,83 | −2,83 | −3,04 | 3,21% | 300 |
| Dois estados com teto histórico 20x | Nominal | +42,08 | 0,71 | 2,02 | 4,38 | 7,27 | 3,33% | 298 |
| Dois estados com teto histórico 20x | Estresse | +27,48 | 0,64 | 1,35 | 2,75 | 4,14 | 3,69% | 299 |

**Todos reprovaram.** Os seis resultados ficaram abaixo de 1,25 no fator de lucro, calculado apenas sobre posições concluídas. O PnL também inclui o valor líquido estimado das posições abertas. O teto histórico de 20x é o limite da função `StopBasedLeverage` na baseline `35e4d8d`, sujeita à distância do stop e à margem de manutenção. A comparação preserva as correções de execução e risco e isola o teto antigo em memória. A CLI corrigida e o formato JSON PAPER aplicam o teto de 5x da proposta.

Nos estados separados, o comando de 15 ativos recebe todos os sinais homologados, inclusive ETH. O comando dedicado usa `--symbols ETH-USDT-SWAP --strategy 'ETH Alavancado'`. Cada estado dimensiona a partir de seu próprio caixa e pode carregar uma exposição ETH. Nos dois cenários separados ocorreram 7.625 observações de cinco minutos com ETH aberto nos dois estados, entre 10.080 observações totais. A carteira unificada permite uma posição nova por ativo, com orçamento comum. A fixture executa os dois comandos reais e confirma a diferença de exposição com capital agregado igual.

O comparativo usa o mesmo ponto de entrada `SyncPaper` da CLI, os mesmos filtros, candles e custos do estudo congelado. O JSON de resultados inclui os cenários por estado e também os grupos por estratégia, que são recortes diferentes. O stress dobra taxa e slippage. O cenário com teto histórico investiga uma diferença específica da baseline e não reproduz os defeitos da baseline nem certifica a carteira operacional atual.

## Dados de microestrutura

O inventário oficial consultado para 19/09 a 21/11/2026 UTC listou 945 arquivos diários de livro L2 com 400 níveis, 63 por ativo, sem erro nas consultas e com tamanho total informado de 113,77 GB compactados. Foram extraídas anteriormente amostras reais de bid/ask dos prefixos desses arquivos em 10, 12 e 17/09, com URL, hash e cotações no artefato de calibração. O replay usa o spread calibrado e observações de preço de cinco minutos. A série integral de 945 arquivos ficou fora da ingestão. [Dados históricos da OKX](https://www.okx.com/historical-data) · [API do arquivo L2](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-historical-market-data)

A consulta ao catálogo público retorna a configuração corrente e a data de listagem. A documentação indica publicações de mudanças no canal WebSocket `instruments`. A pesquisa por anúncios oficiais de alteração de tick e lote para setembro a novembro de 2026 não forneceu uma série completa e datada dos 15 contratos. O modelo mantém o catálogo atual congelado. A validade integral de tick, lote e bid/ask por instante segue em aberto. [Catálogo público OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-instruments) · [Atualizações de cadastro OKX](https://www.okx.com/docs-v5/trick_en/#instrument-configuration)

## Reprodução

```bash
bash audit/verify.sh delivery
bash audit/verify.sh topology
bash audit/verify.sh study
go test -race ./...
go vet ./...
```

`audit/okx-l2-inventory.json` registra o inventário público. Refaça a consulta separadamente com `PYTHONDONTWRITEBYTECODE=1 python3 audit/probe_okx_history.py /tmp/okx-l2-review.json`. `audit/topology-results.json.gz` contém as curvas, saídas, funding e métricas de cada cenário.
