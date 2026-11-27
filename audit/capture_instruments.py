"""Capture the official OKX instrument catalog once per UTC day.

The exchange publishes only the current specification. Keeping a dated copy
every day turns the live endpoint into an official, timestamped series, which
is what a future strict study needs. Files are immutable: a second capture on
the same day must match the first, and an intraday change is reported instead
of overwriting history.
"""
import argparse
import datetime as dt
import hashlib
import json
import pathlib
import subprocess
import sys

ENDPOINT = "https://www.okx.com/api/v5/public/instruments?instType=SWAP"
FIELDS = ("instId", "tickSz", "lotSz", "minSz", "ctVal", "ctMult", "listTime", "state")
POSITIVE = ("tickSz", "lotSz", "minSz", "ctVal", "ctMult")


def fetch(url):
    raw = subprocess.check_output(["curl", "-fSs", "--retry", "2", "--retry-max-time", "60",
                                   "--max-time", "60", url], timeout=90)
    return raw, json.loads(raw)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--inventory", type=pathlib.Path, default=pathlib.Path("audit/okx-l2-inventory.json"))
    parser.add_argument("--output", type=pathlib.Path, default=pathlib.Path("audit/l2/catalog"))
    parser.add_argument("--day", type=dt.date.fromisoformat)
    args = parser.parse_args()

    symbols = sorted(t + "-USDT-SWAP" for t in json.loads(args.inventory.read_text())["archives"])
    day = args.day or dt.datetime.now(dt.timezone.utc).date()
    raw, payload = fetch(ENDPOINT)
    if payload.get("code") != "0":
        raise SystemExit(f"resposta inesperada da OKX: {payload.get('code')} {payload.get('msg')}")
    by_id = {row["instId"]: row for row in payload["data"]}
    missing = [s for s in symbols if s not in by_id]
    if missing:
        raise SystemExit(f"contratos ausentes no catálogo: {missing}")
    snapshot = {"day": str(day), "fetched_at": dt.datetime.now(dt.timezone.utc).isoformat().replace("+00:00", "Z"),
                "source": ENDPOINT, "response_sha256": hashlib.sha256(raw).hexdigest(),
                "instruments": {}}
    for symbol in symbols:
        row = by_id[symbol]
        if row.get("state") != "live":
            raise SystemExit(f"{symbol} não está ativo: {row.get('state')}")
        for field in POSITIVE:
            if not row.get(field) or not float(row[field]) > 0:
                raise SystemExit(f"{symbol}: campo inválido {field}={row.get(field)!r}")
        snapshot["instruments"][symbol] = {k: row.get(k) for k in FIELDS}
        snapshot["instruments"][symbol]["settleCcy"] = row.get("settleCcy")

    args.output.mkdir(parents=True, exist_ok=True)
    target = args.output / f"{day}.json"
    encoded = json.dumps(snapshot, indent=1, sort_keys=True) + "\n"
    if target.exists():
        prior = target.read_text()
        if prior == encoded:
            print(f"CATALOG {target} inalterado")
            return
        before = json.loads(prior)["instruments"]
        changed = sorted(k for k in before if before[k] != snapshot["instruments"][k])
        if changed:
            print(f"CATALOG mudança intradiária em {changed}; arquivo preservado", file=sys.stderr)
            raise SystemExit(3)
        print(f"CATALOG {target} difere apenas em metadados; preservado")
        return
    temporary = target.with_suffix(".json.part")
    temporary.write_text(encoded)
    temporary.replace(target)
    print(f"CATALOG {target} com {len(snapshot['instruments'])} contratos")


if __name__ == "__main__":
    main()
