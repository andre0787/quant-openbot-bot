# Cadastro derivado do livro L2

Os 945 checkpoints de 30 segundos foram usados para derivar tick e lote por dia. O método é o máximo divisor comum dos preços e das quantidades do topo do livro: todo valor observado é múltiplo do verdadeiro parâmetro, então o resultado é um limite superior, nunca menor. Com dezenas de milhares de amostras por dia, um tick mais fino exigiria que todos os preços coincidissem com a grade grossa por acaso.

O multiplicador base por contrato vem da razão exata entre volume em moeda-base e volume em contratos nas 1.944 barras horárias por ativo, não do catálogo atual. O mínimo operacional não é observável no livro; foi adotado igual ao lote, coerente com o catálogo atual dos 15 contratos.

Saída: `derived-specs-lot2x.json` com `method: l2-grid-derivation`. Multiplicador de lote aplicado: 2.

| Ativo | Dias | Intervalos | Tick/Lote derivados (contratos) | Base por contrato |
|---|---:|---:|---|---:|
| AAPL | 63 | 1 | 0.01/0.02 | 1 |
| ARB | 63 | 1 | 0.00001/0.2 | 10 |
| BTC | 63 | 1 | 0.1/0.02 | 0.01 |
| ETH | 63 | 1 | 0.01/0.02 | 0.1 |
| HYPE | 63 | 1 | 0.001/2 | 0.1 |
| INJ | 63 | 1 | 0.001/2 | 0.1 |
| LINK | 63 | 1 | 0.001/0.2 | 1 |
| NEAR | 63 | 1 | 0.001/0.2 | 10 |
| NVDA | 63 | 1 | 0.01/0.02 | 1 |
| PYTH | 63 | 1 | 0.00001/2 | 10 |
| SOL | 63 | 1 | 0.01/0.02 | 1 |
| SUI | 63 | 1 | 0.0001/2 | 1 |
| TSLA | 63 | 1 | 0.01/0.02 | 1 |
| UNI | 63 | 1 | 0.001/2 | 1 |
| XAU | 63 | 1 | 0.1/2 | 0.001 |

## Limites

- É cadastro derivado e datado pelo próprio arquivo, não uma publicação oficial da OKX.
- O mínimo por ordem e o mínimo nocional não constam do arquivo; a paridade integral com o cadastro oficial segue em aberto no G8.
- Uma mudança de tick ou lote dentro do dia seria vista como dois valores no mesmo dia; o gerador falha nesse caso em vez de escolher um deles.
