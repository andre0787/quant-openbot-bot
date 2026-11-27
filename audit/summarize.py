"""Render the frozen PAPER study into reviewable Markdown."""
import gzip
import json
import pathlib
import sys

def value(number, digits=2):
    return "—" if number is None else f"{number:.{digits}f}".replace(".", ",")

def row(label, costs, m):
    return "| " + " | ".join([
        label, "Nominal" if costs == 1 else "Estresse",
        value(m["Net"]), value(m["Sharpe"]), value(m["Sortino"]),
        value(m["Calmar"]), value(m["PF"]), value(100*m["MaxDD"])+"%",
        str(m["Trades"]), str(m["Open"]), "Passou" if m["Pass"] else "Reprovou",
    ]) + " |"

def table(title, rows):
    print(f"## {title}\n")
    print("| Grupo | Custos | PnL líquido USD | Sharpe | Sortino | Calmar | Fator de lucro | Drawdown | Trades | Abertas | Cortes |")
    print("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---|")
    print(*rows, sep="\n")
    print()

def main():
    with gzip.open(pathlib.Path(sys.argv[1]), "rt") as stream:
        data = json.load(stream)
    final = data["Holdout"]
    print("# Estudo PAPER com parâmetros congelados\n")
    print("**Validação reprovada no nominal e no estresse.** Os dois cenários alcançaram 100 trades e drawdown abaixo de 10%. "
          "O fator de lucro ficou abaixo de 1,25 e Sharpe abaixo de 1. O Sortino também ficou abaixo de 1,5.\n")
    print(f"A configuração congelada foi **{data['Selected']['Name']}**. "
          "Nenhuma variante elegível passou nos dois cenários de desenvolvimento. O motor preservou a regra de reversão da estratégia de origem.\n")
    print("O cenário congelado usa um único estado PAPER e US$ 1.000. A comparação com os dois estados independentes está em [REVISAO-TOPOLOGIA.md](REVISAO-TOPOLOGIA.md).\n")
    print("## Método e dados\n")
    print("- Aquecimento de 1 a 19 de setembro de 2026. Desenvolvimento de 19 de setembro a 17 de outubro UTC, com duas sub-janelas divididas em 3 de outubro. "
          "Validação final independente de 17 de outubro a 21 de novembro UTC. Limites finais exclusivos. Cada simulação começa com US$ 1.000 em caixa.")
    print("- O replay e o PAPER chamam a mesma avaliação de candles fechados e a mesma transição de carteira. "
          "Os sinais de 1h, 2h e 4h só usam barras disponíveis no horário UTC de decisão. O preço executável parte da seguinte observação pública e incorpora spread, slippage, tick e lote. "
          "A proteção e o drawdown são observados a cada cinco minutos. Uma observação depois de cruzar o stop usa o preço observado com slippage e arredondamento adverso.")
    print("- As taxas e o slippage nominais usam os parâmetros PAPER de 0,05% e 0,02% por perna. No estresse passam a 0,10% e 0,04%. "
          "A reserva de funding usa a taxa e o intervalo disponíveis na decisão. O replay aplica a taxa da última liquidação estritamente anterior como estimativa da próxima. "
          "O caixa usa as liquidações observadas e o fechamento da marca na fronteira de cada evento.")
    print("- O spread simulado por ativo usa o percentil 75 de amostras L2 de 10, 12 e 17 de setembro, com piso de 1 ponto-base. "
          "Aplica-se o dobro fora da sessão de referência do subjacente para ações e ouro. Os contratos da OKX são perpétuos com negociação contínua. "
          "Os horários da sessão regular das ações seguem Nova York. Para ouro, o modelo usa a janela semanal de futuros e a pausa diária das 17h às 18h em Nova York. "
          "Essa classificação informa o spread simulado e preserva os preços e gaps observados.")
    print("- PnL líquido inclui saídas, taxas, funding e marcação das posições abertas a um preço líquido de saída estimado. "
          "Fator de lucro agrega parciais, funding e saída final por posição, usando só posições concluídas. Sharpe e Sortino usam retornos diários UTC e anualização por 365 dias. "
          "Calmar divide o retorno anualizado pelo drawdown máximo observado na grade de cinco minutos. Nas contribuições, a referência de capital é a carteira de US$ 1.000, compartilhada.")
    print("- As estratégias de tendência só concorrem quando há regime de tendência. Squeeze e Liquidity Sweep também podem concorrer em compressão ou lateralidade. "
          "Picos de ATR bloqueiam novas entradas locais e o regime de BTC 4h controla os tetos de margem da carteira. Não se supõe liquidez a qualquer tamanho.")
    print("- A grade de execução depende de preços de abertura de candles de um minuto amostrados a cada cinco minutos. "
          "O bid/ask completo, a sequência dentro do intervalo e a evolução histórica de tick e lote continuam sem cobertura. "
          "O universo começa nos 15 nomes homologados informados hoje e exige contrato negociável na data, a partir da listagem e da presença de dados. "
          "Esse recorte valida disponibilidade dos 15 nomes e deixa em aberto o viés de seleção decorrente da homologação atual. Os cortes quantitativos são descritivos desta janela e deste modelo.")
    print("- Fontes primárias. [API e arquivos históricos OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-historical-market-data), "
          "[perpétuos de ações](https://www.okx.com/en-us/help/stock-perpetuals), "
          "[perpétuos de commodities](https://www.okx.com/en-us/help/commodity-perpetuals).\n")

    table("Validação final da carteira", [row("Carteira", r["CostMultiplier"], r["Metrics"]) for r in final])
    for key, title in [("ByBook", "Contribuições por livro"), ("ByAsset", "Contribuições por ativo"), ("ByStrategy", "Contribuições por estratégia")]:
        table(title, [row(label, r["CostMultiplier"], m) for r in final for label,m in sorted(r[key].items())])
    table("Comparações no desenvolvimento", [row(r["Variant"]["Name"], r["CostMultiplier"], r["Metrics"]) for r in data["Development"]])

    by_variant = {(r["Variant"]["Name"], r["CostMultiplier"]): r for r in data["Development"]}
    nominal, stress = (by_variant[("origem", multiplier)] for multiplier in (1,2))
    print("## Leitura das comparações\n")
    for costs, base in [(1,nominal),(2,stress)]:
        without = by_variant[("sem Liquidity Sweep",costs)]
        diff = base["Metrics"]["Net"] - without["Metrics"]["Net"]
        print(f"- Contribuição marginal da Liquidity Sweep {'nominal' if costs == 1 else 'sob estresse'} de US$ {value(diff)}. "
              "A comparação representa a carteira com a estratégia ativa menos a carteira com ela desativada. Inclui disputa por vagas e risco.")
    print("- O controle que aceitava reversão de qualquer estratégia encerrou mais posições no desenvolvimento. "
          "O experimento de saída no neutro alterou apenas a variante dedicada de ETH. Ambos ficaram fora da seleção operacional.")
    print("- A confirmação pelo candle adicional reduziu a amostra e piorou o PnL em ambos os cenários. "
          "O cooldown de quatro horas reduziu a perda no desenvolvimento e continuou abaixo dos cortes.")
    print("- A comparação de tetos 1x, 2x, 3x e 5x usa o mesmo orçamento agregado. O menor teto reduziu a perda na janela anterior. "
          "No teste final, o livro dedicado registrou resultado marcado positivo, com apenas sete posições concluídas e fator de lucro abaixo de 1,25 nos dois cenários.")
    print(f"- Foram observados {nominal['ETHOverlapSignals']} sinais de outro livro com exposição ETH ainda aberta no desenvolvimento nominal, "
          f"e {final[0]['ETHOverlapSignals']} no teste final nominal. Um único estado PAPER aplica a restrição ao ativo. "
          "As simulações dos livros isolados partem cada uma com US$ 1.000 para medir a disputa. A soma dessas simulações duplicaria o capital de referência.\n")

    print("## Cobertura dos dados\n")
    print("| Contrato | Candles 1h | Horas ausentes | Preços de proteção | Pontos ausentes | Liquidações | Sem marca no replay | Cotações L2 | Spread p75 bps |")
    print("|---|---:|---:|---:|---:|---:|---:|---:|---:|")
    for asset in data["Coverage"]:
        print("| " + " | ".join(map(str,[asset["Symbol"],asset["Bars"],asset["MissingHours"],
            asset["ProtectionSamples"],asset["MissingProtectionSamples"],asset["Funding"],
            asset["FundingWithoutMark"],asset["SpreadSamples"],value(asset["ObservedSpreadP75"],4)])) + " |")
    print("\nO JSON compactado inclui curvas diárias, encerramentos, funding, partições anteriores e resultados completos. "
          "O manifesto registra os hashes dos dados, das amostras L2 e dos parâmetros.")

if __name__ == "__main__":
    main()
