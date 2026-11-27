"""Extract 5-minute opening observations from OKX public 1-minute archives."""
import csv
import concurrent.futures
import gzip
import hashlib
import io
import json
import pathlib
import subprocess
import sys
import zipfile

from fetch_okx import SYMBOLS, milliseconds, request

START = milliseconds("2026-09-19")
END = milliseconds("2026-11-21")
STEP = 300_000

def fetch(file):
    name, url = file["filename"], file["url"]
    raw = subprocess.check_output(["curl", "-fsS", "--retry", "2", "--max-time", "25", url])
    digest = hashlib.sha256(raw).hexdigest()
    rows = {}
    with zipfile.ZipFile(io.BytesIO(raw)) as archive:
        with archive.open(archive.namelist()[0]) as source:
            for row in csv.DictReader(io.TextIOWrapper(source, "utf-8-sig")):
                at = int(row["open_time"])
                if START <= at < END and at % STEP == 0 and row["confirm"] == "1":
                    rows[at] = row["open"]
    return name, rows, (url, digest)

def main():
    destination = pathlib.Path(sys.argv[1])
    destination.mkdir(parents=True, exist_ok=True)
    files = {}
    for i in range(0, len(SYMBOLS), 5):
        group = SYMBOLS[i:i+5]
        families = ",".join(s + "-USDT" for s in group)
        for granularity, begin, end in (
            ("monthly", milliseconds("2026-09-01"), milliseconds("2026-11-01") - 1),
            ("daily", milliseconds("2026-10-31"), milliseconds("2026-11-09")),
            ("daily", milliseconds("2026-11-10"), milliseconds("2026-11-19")),
            ("daily", milliseconds("2026-11-20"), END),
        ):
            data = request("public/market-data-history", module=2, instType="SWAP", instFamilyList=families,
                           dateAggrType=granularity, begin=begin, end=end)
            for block in data:
                for family in block["details"]:
                    for file in family["groupDetails"]:
                        files[file["filename"]] = file
    rows = {symbol: {} for symbol in SYMBOLS}
    sources = {}
    with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
        for name, observations, source in pool.map(fetch, (files[key] for key in sorted(files))):
            rows[name.split("-")[0]].update(observations)
            sources[name] = source
    for symbol, data in rows.items():
        out = destination / (symbol + ".json.gz")
        out.write_bytes(gzip.compress(json.dumps(sorted(data.items()), separators=(",", ":")).encode(), mtime=0))
        print(symbol, len(data), (END-START)//STEP-len(data))
    (destination / "sources.json").write_text(json.dumps(sources, indent=2, sort_keys=True) + "\n")

if __name__ == "__main__":
    main()
