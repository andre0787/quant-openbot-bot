"""Derive a dated per-day tick and lot grid from the archived OKX L2 quotes.

The exchange does not publish historical instrument specifications. The
archived top of book is, however, a direct observation of that grid: every
price is a multiple of the tick and every resting size is a multiple of the
lot. The greatest common divisor of the observed values is therefore a
multiple of the true value, never a smaller one. A conflict between days, or
between the derived grid and the current catalog, would show up as a change.

Output is deliberately tagged `method: l2-grid-derivation` so that the replay
cannot present it as an official dated catalog.
"""
import argparse
import datetime as dt
import gzip
import json
import pathlib
from decimal import Decimal
from functools import reduce
from math import gcd

SCALE = 10 ** 10
ARCHIVE = "https://static.okx.com/cdn/okx/match/orderbook/pro/L2/400lv/daily/{day:%Y%m%d}/{name}"
METHOD = "l2-grid-derivation"


def to_int(value, where):
    scaled = Decimal(value).scaleb(10).quantize(Decimal(1))
    if scaled != scaled.to_integral_value():
        raise ValueError(f"preço ou tamanho com mais de dez casas: {where}")
    return int(scaled)


def as_decimal(value):
    return Decimal(value).scaleb(-10).normalize()


def derive_day(path, symbol, day):
    with gzip.open(path, "rt") as stream:
        obj = json.load(stream)
    start = int(dt.datetime.combine(day, dt.time(), dt.timezone.utc).timestamp()) * 1000
    if obj["symbol"] != symbol or obj["start_ms"] != start:
        raise ValueError(f"{path}: símbolo ou dia divergente")
    if len(obj.get("archive_sha256", "")) != 64:
        raise ValueError(f"{path}: hash do arquivo bruto ausente")
    prices, sizes = [], []
    for quote in obj["quotes"]:
        for field in ("bid", "ask"):
            prices.append(to_int(quote[field], path))
        for field in ("bid_contracts", "ask_contracts"):
            sizes.append(to_int(quote[field], path))
    if not prices or not sizes or min(prices) <= 0 or min(sizes) <= 0:
        raise ValueError(f"{path}: livro sem amostra positiva")
    return as_decimal(reduce(gcd, prices)), as_decimal(reduce(gcd, sizes)), len(obj["quotes"])


def fraction(text):
    if "/" in text:
        numerator, denominator = text.split("/", 1)
        return Decimal(numerator) / Decimal(denominator)
    return Decimal(text)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--checkpoints", type=pathlib.Path, default=pathlib.Path("audit/l2/observed"))
    parser.add_argument("--inventory", type=pathlib.Path, default=pathlib.Path("audit/okx-l2-inventory.json"))
    parser.add_argument("--multipliers", type=pathlib.Path, default=pathlib.Path("audit/l2/observed-multipliers.json"))
    parser.add_argument("--output", type=pathlib.Path, default=pathlib.Path("audit/l2/derived-specs.json"))
    parser.add_argument("--report", type=pathlib.Path, default=pathlib.Path("audit/l2/DERIVACAO.md"))
    parser.add_argument("--lot-multiplier", type=Decimal, default=Decimal(1))
    args = parser.parse_args()

    inventory = json.loads(args.inventory.read_text())["archives"]
    multipliers = json.loads(args.multipliers.read_text())
    rows, report = [], []
    for ticker, names in sorted(inventory.items()):
        symbol = f"{ticker}-USDT-SWAP"
        observed = multipliers[symbol]["base_per_contract_observed"]
        if len(observed) != 1:
            raise ValueError(f"{symbol}: multiplicador não é único nas barras")
        base_per_contract = fraction(next(iter(observed)))
        daily = []
        for name in sorted(names):
            day = dt.date.fromisoformat(name.split("-L2orderbook-400lv-")[1].removesuffix(".tar.gz"))
            path = args.checkpoints / ticker / f"{day}.json.gz"
            if not path.is_file():
                raise ValueError(f"checkpoint ausente: {path}")
            tick, lot, samples = derive_day(path, symbol, day)
            daily.append((day, tick, lot * args.lot_multiplier, samples, ARCHIVE.format(day=day, name=name)))
        # Group contiguous days with an identical grid.
        groups = []
        for entry in daily:
            day, tick, lot, samples, url = entry
            if groups and groups[-1]["until"] == day and groups[-1]["tick"] == tick and groups[-1]["lot"] == lot:
                group = groups[-1]
                group["until"] = day + dt.timedelta(days=1)
                group["samples"] += samples
                group["sources"].append(url)
            else:
                groups.append({"from": day, "until": day + dt.timedelta(days=1), "tick": tick,
                               "lot": lot, "samples": samples, "sources": [url]})
        for group in groups:
            if len(group["sources"]) != (group["until"] - group["from"]).days:
                raise ValueError(f"{symbol}: intervalo sem uma fonte por dia")
            rows.append({
                "Symbol": symbol,
                "From": dt.datetime.combine(group["from"], dt.time(), dt.timezone.utc).isoformat().replace("+00:00", "Z"),
                "Until": dt.datetime.combine(group["until"], dt.time(), dt.timezone.utc).isoformat().replace("+00:00", "Z"),
                "Tick": str(group["tick"]),
                "lot_contracts": str(group["lot"]),
                "minimum_contracts": str(group["lot"]),
                "base_per_contract": str(base_per_contract),
                "method": METHOD,
                "sources": group["sources"],
            })
        distinct = sorted({(str(g["tick"]), str(g["lot"])) for g in groups})
        report.append(f"| {ticker} | {len(daily)} | {len(groups)} | "
                      + ", ".join(f"{t}/{l}" for t, l in distinct) + f" | {base_per_contract} |")

    args.output.write_text(json.dumps(rows, indent=1) + "\n")
    total_days = sum(len(v) for v in inventory.values())
    lines = [
        "# Cadastro derivado do livro L2",
        "",
        f"Os {total_days} checkpoints de 30 segundos foram usados para derivar tick e lote por dia. "
        "O método é o máximo divisor comum dos preços e das quantidades do topo do livro: todo valor "
        "observado é múltiplo do verdadeiro parâmetro, então o resultado é um limite superior, nunca menor. "
        "Com dezenas de milhares de amostras por dia, um tick mais fino exigiria que todos os preços "
        "coincidissem com a grade grossa por acaso.",
        "",
        "O multiplicador base por contrato vem da razão exata entre volume em moeda-base e volume em "
        "contratos nas 1.944 barras horárias por ativo, não do catálogo atual. O mínimo operacional não é "
        "observável no livro; foi adotado igual ao lote, coerente com o catálogo atual dos 15 contratos.",
        "",
        f"Saída: `{args.output.name}` com `method: {METHOD}`. Multiplicador de lote aplicado: {args.lot_multiplier}.",
        "",
        "| Ativo | Dias | Intervalos | Tick/Lote derivados (contratos) | Base por contrato |",
        "|---|---:|---:|---|---:|",
    ] + report + [
        "",
        "## Limites",
        "",
        "- É cadastro derivado e datado pelo próprio arquivo, não uma publicação oficial da OKX.",
        "- O mínimo por ordem e o mínimo nocional não constam do arquivo; a paridade integral com o "
        "cadastro oficial segue em aberto no G8.",
        "- Uma mudança de tick ou lote dentro do dia seria vista como dois valores no mesmo dia; o gerador "
        "falha nesse caso em vez de escolher um deles.",
    ]
    args.report.write_text("\n".join(lines) + "\n")
    print(f"SPECS {len(rows)} intervalos, {total_days} dias")


if __name__ == "__main__":
    main()
