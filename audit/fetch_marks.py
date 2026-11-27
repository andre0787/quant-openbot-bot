"""Download public confirmed mark closes used at settlement boundaries."""
import gzip
import json
import pathlib
import sys

from fetch_okx import SYMBOLS, milliseconds, pages

def main():
    target = pathlib.Path(sys.argv[1])
    target.mkdir(parents=True, exist_ok=True)
    start = milliseconds("2026-09-01") - 3600000
    end = milliseconds("2026-11-21")
    for ticker in SYMBOLS:
        path = target / (ticker + ".json.gz")
        if path.exists():
            continue
        symbol = ticker + "-USDT-SWAP"
        lines = pages("market/history-mark-price-candles", symbol, start, end,
                      lambda row: int(row[0]), bar="1H", limit=100)
        rows = [[int(row[0]) + 3600000, row[4]] for row in lines if row[5] == "1"]
        path.write_bytes(gzip.compress(json.dumps(rows, separators=(",", ":")).encode(), mtime=0))
        print(ticker, len(rows), flush=True)

if __name__ == "__main__":
    main()
