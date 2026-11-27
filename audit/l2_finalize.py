"""Verify archived quote checkpoints and reconcile both strict replay outputs."""
import argparse
import collections
import datetime as dt
from decimal import Decimal
import gzip
import hashlib
import json
import pathlib
import re

DAY_MS = 86_400_000
STEP_MS = 30_000
REPLAY_MS = 300_000
ARCHIVE = re.compile(r"([A-Z0-9]+)-USDT-SWAP-L2orderbook-400lv-(\d{4}-\d{2}-\d{2})\.tar\.gz")

def require(valid, message):
    if not valid:
        raise ValueError(message)

def quantile(sorted_values, percentage):
    if not sorted_values:
        return "—"
    index = (len(sorted_values) * percentage + 99) // 100 - 1
    return str(sorted_values[index].quantize(Decimal("0.0001")))

def read_checkpoint(path, market, day, totals, spreads):
    encoded = path.read_bytes()
    obj = json.loads(gzip.decompress(encoded))
    start = int(dt.datetime.combine(day, dt.time(), dt.timezone.utc).timestamp()) * 1000
    require(obj["symbol"] == f"{market}-USDT-SWAP" and obj["start_ms"] == start, f"{path}: data ou ativo incorreto")
    require(bool(re.fullmatch(r"[0-9a-f]{64}", obj["archive_sha256"])), f"{path}: SHA-256 bruto inválido")
    require(obj["step_ms"] == STEP_MS and obj["max_age_ms"] == STEP_MS, f"{path}: passo ou idade máxima incorretos")
    require(obj["snapshots"] >= 1 and obj["events"] >= obj["snapshots"], f"{path}: arquivo sem snapshot utilizável")
    require(start <= obj["first_event_ms"] <= obj["last_event_ms"] < start + DAY_MS, f"{path}: limites de eventos incorretos")
    require(len(obj["quotes"]) + obj["missing_samples"] == DAY_MS // STEP_MS, f"{path}: tabela de cobertura incorreta")
    require(0 <= obj["events_without_sequence"] <= obj["events"], f"{path}: contagem de sequência incompatível")
    previous = start - 1
    for q in obj["quotes"]:
        at, source = q["at_ms"], q["source_ms"]
        require(previous < at < start + DAY_MS and at % STEP_MS == 0, f"{path}: amostras fora da grade ou duplicadas")
        require(start <= source <= at and at - source <= STEP_MS, f"{path}: cotação futura ou vencida")
        bid, ask = Decimal(q["bid"]), Decimal(q["ask"])
        require(0 < bid <= ask, f"{path}: bid/ask inválido")
        require(Decimal(q["bid_contracts"]) > 0 and Decimal(q["ask_contracts"]) > 0, f"{path}: nível sem quantidade")
        spreads.append((ask - bid) * 10000 / bid)
        if at % REPLAY_MS == 0:
            totals["quotes_5m"] += 1
        totals["max_quote_age_ms"] = max(totals["max_quote_age_ms"], at - source)
        previous = at
    totals["days"] += 1
    totals["quotes_30s"] += len(obj["quotes"])
    totals["max_gap_ms"] = max(totals["max_gap_ms"], obj["largest_gap_ms"])
    for field in ("events", "snapshots", "events_without_sequence", "sequence_discontinuities",
                  "time_regressions", "crossed_or_empty", "events_without_valid_book",
                  "compressed_bytes", "uncompressed_bytes", "unsequenced_long_gaps"):
        totals[field] += obj.get(field, 0)
    return hashlib.sha256(encoded).hexdigest()

def read_replay(path, results, expected_days):
    with gzip.open(path, "rt") as stream:
        obj = json.load(stream)
    coverage = {r["Symbol"].split("-")[0]: r for r in obj["Coverage"]}
    require(coverage.keys() == results.keys(), f"{path}: cobertura por contrato divergente")
    for market, totals in results.items():
        r = coverage[market]
        require(r.get("ObservedDays", 0) == totals["days"], f"{path}: dias divergentes em {market}")
        require(r["ProtectionSamples"] == totals["quotes_5m"], f"{path}: pontos L2 divergentes em {market}")
        require(r["MissingProtectionSamples"] == expected_days * (DAY_MS // REPLAY_MS) - totals["quotes_5m"],
                f"{path}: pontos ausentes divergentes em {market}")
        require(r.get("EventsWithoutSequence", 0) == totals["events_without_sequence"], f"{path}: sequência divergente em {market}")
    return obj

def write_atomic(path, content):
    temporary = path.with_suffix(path.suffix + ".part")
    temporary.write_text(content, encoding="utf-8")
    temporary.replace(path)

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--inventory", type=pathlib.Path, default=pathlib.Path("audit/okx-l2-inventory.json"))
    parser.add_argument("--checkpoints", type=pathlib.Path, default=pathlib.Path("audit/l2/observed"))
    parser.add_argument("--dated-specs", type=pathlib.Path, default=pathlib.Path("audit/l2/dated-specs.json"))
    parser.add_argument("--study", type=pathlib.Path, default=pathlib.Path("audit/l2/strict-complete.json.gz"))
    parser.add_argument("--topology", type=pathlib.Path, default=pathlib.Path("audit/l2/strict-topology-complete.json.gz"))
    parser.add_argument("--derived-specs", type=pathlib.Path, default=pathlib.Path("audit/l2/derived-specs.json"))
    parser.add_argument("--derived-study", type=pathlib.Path, default=pathlib.Path("audit/l2/strict-derived.json.gz"))
    parser.add_argument("--derived-topology", type=pathlib.Path, default=pathlib.Path("audit/l2/strict-topology-derived.json.gz"))
    parser.add_argument("--derived-lot2x", type=pathlib.Path, default=pathlib.Path("audit/l2/strict-derived-lot2x.json.gz"))
    parser.add_argument("--output", type=pathlib.Path, default=pathlib.Path("audit/l2"))
    parser.add_argument("--allow-partial", action="store_true")
    args = parser.parse_args()
    inv = json.loads(args.inventory.read_text())
    expected_days = (dt.date.fromisoformat(inv["last_exclusive"]) - dt.date.fromisoformat(inv["first"])).days
    expected, hashes, results, missing = set(), [], {}, []
    for market, names in sorted(inv["archives"].items()):
        totals = collections.Counter()
        spreads = []
        for name in sorted(names):
            match = ARCHIVE.fullmatch(name)
            require(match and match[1] == market, f"inventário incompatível: {name}")
            day = dt.date.fromisoformat(match[2])
            path = args.checkpoints / market / f"{day}.json.gz"
            require(path not in expected, f"entrada duplicada no inventário: {name}")
            expected.add(path)
            if not path.is_file():
                missing.append(f"{market}/{day}")
                continue
            digest = read_checkpoint(path, market, day, totals, spreads)
            hashes.append(f"{digest}  {path}")
        spreads.sort()
        results[market] = {**totals, "days": totals["days"], "quotes_5m": totals["quotes_5m"],
                           "events_without_sequence": totals["events_without_sequence"],
                           "expected_days": len(names), "spread_p50_bps": quantile(spreads, 50),
                           "spread_p99_bps": quantile(spreads, 99)}
    require(not (set(args.checkpoints.glob("*/*.json.gz")) - expected), "checkpoint fora do inventário")
    require(args.allow_partial or not missing, f"faltam {len(missing)} checkpoints; primeiros: {missing[:10]}")
    study = read_replay(args.study, results, expected_days)
    topology = read_replay(args.topology, results, expected_days)
    require(study["QuoteMode"] == "observed-verified-dated-spec" and not study["PromotionApproved"],
            "modo de estudo inválido")
    require(len(study["Holdout"]) == 2 and len(topology["Scenarios"]) == 3, "cenários incompletos")
    derived = None
    derived_rows = json.loads(args.derived_specs.read_text()) if args.derived_specs.is_file() else []
    if derived_rows:
        require(all(r.get("method") == "l2-grid-derivation" for r in derived_rows),
                "cadastro derivado com método divergente")
        require(args.derived_study.is_file() and args.derived_topology.is_file(),
                "cadastro derivado sem os dois replays")
        derived = read_replay(args.derived_study, results, expected_days)
        derived_topology = read_replay(args.derived_topology, results, expected_days)
        require(derived["QuoteMode"] == "observed-derived-dated-spec" and not derived["PromotionApproved"],
                "modo do estudo derivado inválido")
        require(len(derived["Holdout"]) == 2 and len(derived_topology["Scenarios"]) == 3,
                "cenários derivados incompletos")
        derived_points = sum(r.get("SpecAndQuoteSamples", 0) for r in derived["Coverage"])
        require(derived_points > 0, "cadastro derivado não liberou nenhum ponto")
        lot2x = None
        if args.derived_lot2x.is_file():
            lot2x = read_replay(args.derived_lot2x, results, expected_days)
            require(lot2x["QuoteMode"] == "observed-derived-dated-spec", "modo da sensibilidade inválido")
            require(len(lot2x["Holdout"]) == 2, "cenários da sensibilidade incompletos")
    study_trades = [r["Metrics"]["Trades"] for r in study["Holdout"]]
    topology_trades = [[r["Metrics"]["Trades"] for r in s["Results"]] for s in topology["Scenarios"]]
    specs = json.loads(args.dated_specs.read_text())
    verified_points = sum(r.get("SpecAndQuoteSamples", 0) for r in study["Coverage"])
    if not specs:
        require(verified_points == 0 and study_trades == [0, 0] and topology_trades == [[0, 0]] * 3,
                "cadastro datado vazio permitiu trades")
    counts = collections.Counter()
    for row in results.values():
        counts.update({k: v for k, v in row.items() if isinstance(v, int) and not k.startswith("max_")})
    derived_summary = None
    if derived is not None:
        derived_summary = {
            "intervals": len(derived_rows), "points": derived_points,
            "holdout": [{k: r["Metrics"][k] for k in ("Net", "PF", "Sharpe", "Sortino", "Calmar", "MaxDD", "Trades", "Pass")}
                        for r in derived["Holdout"]],
            "topology_trades": [[r["Metrics"]["Trades"] for r in s["Results"]] for s in derived_topology["Scenarios"]],
            "official_catalog": False,
            "lot2x": [{k: r["Metrics"][k] for k in ("Net", "PF", "Trades", "Pass")}
                      for r in lot2x["Holdout"]] if lot2x is not None else None,
        }
    evidence = {"window_start": inv["first"], "window_end_exclusive": inv["last_exclusive"],
                "expected_archives": len(expected), "verified_archives": len(hashes), "missing_archives": missing,
                "counts": dict(counts), "by_asset": results, "dated_spec_intervals": len(specs),
                "verified_executable_points": verified_points, "holdout_trades": study_trades,
                "topology_trades": topology_trades, "derived": derived_summary}
    args.output.mkdir(parents=True, exist_ok=True)
    write_atomic(args.output / "CHECKPOINTS.sha256", "\n".join(hashes) + "\n")
    write_atomic(args.output / "coverage-final.json", json.dumps(evidence, sort_keys=True, indent=2) + "\n")
    report = [
        "# Conferência da janela L2 da OKX", "",
        f"Foram verificados **{len(hashes)} de {len(expected)}** arquivos compactos de dia e ativo. "
        f"A janela UTC vai de {inv['first']} a {inv['last_exclusive']}, com fim exclusivo.",
        "",
        f"Os checkpoints contêm {counts['quotes_30s']:,} cotações válidas de 30 segundos e "
        f"{counts['quotes_5m']:,} pontos válidos na grade de cinco minutos dos estudos. "
        f"A ausência de identificadores de sequência afetou {counts['events_without_sequence']:,} de "
        f"{counts['events']:,} eventos. A checagem de horário e integridade não prova completude de sequência."
        .replace(",", "."),
        "",
        "| Ativo | Dias | Cotações 30 s | Cotações 5 min | Maior hiato entre eventos | Spread p50 (bps) | Spread p99 (bps) |",
        "|---|---:|---:|---:|---:|---:|---:|",
    ]
    for market, t in results.items():
        report.append(f"| {market} | {t['days']} | {t.get('quotes_30s', 0)} | {t['quotes_5m']} | "
                      f"{t.get('max_gap_ms', 0) / 1000:.3f} s | {t['spread_p50_bps']} | {t['spread_p99_bps']} |")
    report += [
        "", "## Estudos estritos", "",
        f"- Pontos elegíveis com cadastro datado integral e cotação observada: **{verified_points}**.",
        f"- Trades no estudo nominal e sob estresse: **{study_trades[0]} e {study_trades[1]}**.",
        f"- Trades nominal/estresse nos três desenhos: **{topology_trades}**.",
        "",
        "A evidência pública não estabelece os intervalos de vigência de tick, lote e mínimo. "
        "Com zero pontos elegíveis, o estudo estrito mantém as entradas bloqueadas e não fornece métricas de desempenho. "
        "Os resultados anteriores continuam sendo do modelo com spread estimado. "
        "Os limites de execução e fontes constam no [relatório do piloto](PILOTO-L2.md).",
        "",
        "O manifesto `CHECKPOINTS.sha256` cobre os checkpoints compactos. `coverage-final.json` contém os contadores por ativo.",
    ]
    if derived is not None:
        report += [
            "", "## Estudo estrito com cadastro derivado do livro", "",
            f"- Intervalos derivados por dia e ativo: **{len(derived_rows)}**, cobrindo os {len(expected)} checkpoints.",
            f"- Pontos elegíveis com cotação observada e cadastro derivado: **{derived_points}**.",
            f"- Trades nominal/estresse nos três desenhos: **{derived_summary['topology_trades']}**.",
            "",
            ("Sensibilidade com lote 2x: " +
             (f"{derived_summary['lot2x'][0]['Trades']} e {derived_summary['lot2x'][1]['Trades']} trades, "
              f"fator de lucro {derived_summary['lot2x'][0]['PF']:.3f} nominal e "
              f"{derived_summary['lot2x'][1]['PF']:.3f} no estresse.")) if derived_summary.get("lot2x") else
             "Sem arquivo de sensibilidade de lote.",
            "",
            "| Cenário | PnL líquido | Fator de lucro | Sharpe | Sortino | Calmar | Drawdown | Trades | Aprova |",
            "|---|---:|---:|---:|---:|---:|---:|---:|:---:|",
        ]
        for name, row in zip(("nominal", "taxas e slippage 2x"), derived_summary["holdout"]):
            def cell(key):
                value = row[key]
                return "—" if value is None else f"{value:.4g}"
            report.append(f"| {name} | {cell('Net')} | {cell('PF')} | {cell('Sharpe')} | {cell('Sortino')} | "
                          f"{cell('Calmar')} | {cell('MaxDD')} | {row['Trades']} | {'sim' if row['Pass'] else 'não'} |")
        report += [
            "",
            "Tick e lote foram derivados do próprio livro por dia, pelo máximo divisor comum dos preços e das "
            "quantidades do topo. É um limite superior verificável, não uma publicação oficial: o mínimo por "
            "ordem e o nocional mínimo não constam do arquivo. Os resultados acima não são paridade com o "
            "cadastro oficial e mantêm o G8 aberto. Ver [DERIVACAO.md](DERIVACAO.md).",
        ]
    write_atomic(args.output / "RELATORIO-FINAL.md", "\n".join(report) + "\n")
    print(f"VERIFIED L2 {len(hashes)}/{len(expected)}; {verified_points} pontos com cadastro completo")

if __name__ == "__main__":
    main()
