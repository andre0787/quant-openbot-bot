"""Download confirmed public candles, settled funding and current catalog."""
import argparse
import datetime as dt
import gzip
import json
import pathlib
import time
import urllib.parse
import subprocess

SYMBOLS = "BTC ETH SOL SUI UNI LINK ARB HYPE XAU TSLA NVDA NEAR AAPL INJ PYTH".split()
BASE = "https://www.okx.com"

def request(path, **params):
    url = BASE + "/api/v5/" + path + "?" + urllib.parse.urlencode(params)
    for delay in (0.15, 1, 2):
        time.sleep(delay)
        try:
            page = json.loads(subprocess.check_output(["curl", "-fsS", "--max-time", "12", url], stderr=subprocess.STDOUT))
            if page["code"] != "0":
                raise ValueError(page)
            return page["data"]
        except (OSError, ValueError, subprocess.CalledProcessError) as err:
            failure = err
    raise RuntimeError(f"{url}: {failure}")

def pages(path, symbol, start, end, timestamp, **params):
    results = {}
    cursor = end + 1
    while cursor > start:
        batch = request(path, instId=symbol, after=cursor, **params)
        if not batch:
            break
        oldest = min(timestamp(row) for row in batch)
        if oldest >= cursor:
            raise RuntimeError("cursor não avançou")
        for row in batch:
            key = timestamp(row)
            if start <= key < end:
                results[key] = row
        cursor = oldest
    return [results[key] for key in sorted(results)]

def milliseconds(value):
    return int(dt.datetime.fromisoformat(value).replace(tzinfo=dt.timezone.utc).timestamp() * 1000)

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=pathlib.Path)
    parser.add_argument("--start", default="2026-09-01")
    parser.add_argument("--end", default="2026-11-21")
    args = parser.parse_args()
    start, end = milliseconds(args.start), milliseconds(args.end)
    args.output.mkdir(parents=True, exist_ok=True)
    catalog = request("public/instruments", instType="SWAP")
    for ticker in SYMBOLS:
        symbol = ticker + "-USDT-SWAP"
        target = args.output / (ticker + ".json.gz")
        if target.exists():
            continue
        data = {"symbol": symbol, "start": start, "end": end, "source": BASE, "errors": {}}
        data["catalog_current"] = next((x for x in catalog if x["instId"] == symbol), None)
        for key, path, timestamp, params in (
            ("candles", "market/history-candles", lambda row: int(row[0]), {"bar": "1H", "limit": 100}),
            ("funding", "public/funding-rate-history", lambda row: int(row["fundingTime"]), {"limit": 100}),
        ):
            try:
                data[key] = pages(path, symbol, start, end, timestamp, **params)
            except RuntimeError as err:
                data[key] = []
                data["errors"][key] = str(err)
        data["candles"] = [row for row in data["candles"] if row[8] == "1"]
        target.write_bytes(gzip.compress(json.dumps(data, sort_keys=True, separators=(",", ":")).encode(), mtime=0))
        print(symbol, len(data["candles"]), len(data["funding"]), data["errors"], flush=True)

if __name__ == "__main__":
    main()
