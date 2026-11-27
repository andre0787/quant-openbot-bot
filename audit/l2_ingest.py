"""Resume bounded public OKX L2 ingestion by UTC day and asset."""
import argparse
import concurrent.futures
import datetime as dt
import gzip
import json
import os
import pathlib
import re
import subprocess
import tempfile
import time

ARCHIVE = re.compile(r"([A-Z0-9]+)-USDT-SWAP-L2orderbook-400lv-(\d{4}-\d{2}-\d{2}).tar.gz\Z")
ORIGIN = "https://static.okx.com/cdn/okx/match/orderbook/pro/L2/400lv/daily"
LIMIT = str(2 * 1024**3)

def jobs(inventory, start, end, assets):
    for ticker, files in sorted(inventory["archives"].items()):
        if assets and ticker not in assets:
            continue
        for name in sorted(files):
            match = ARCHIVE.fullmatch(name)
            if not match or match[1] != ticker:
                raise ValueError(f"unexpected archive: {name}")
            day = dt.date.fromisoformat(match[2])
            if start <= day < end:
                yield day, ticker, name

def process(job, binary, output, scratch):
    day, ticker, archive = job
    symbol = ticker + "-USDT-SWAP"
    target = output / ticker / (str(day) + ".json.gz")
    if target.exists():
        with gzip.open(target, "rt") as prior:
            stored = json.load(prior)
        if stored["symbol"] != symbol or stored["start_ms"] != int(dt.datetime.combine(day,dt.time(),dt.timezone.utc).timestamp()*1000) or stored["step_ms"] != 30000 or not stored["archive_sha256"]:
            raise ValueError(f"checkpoint inválido: {target}")
        return "cached", str(day), ticker
    url = f"{ORIGIN}/{day:%Y%m%d}/{archive}"
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=scratch, prefix="l2-day-") as tmp:
        raw = pathlib.Path(tmp) / archive
        started = time.monotonic()
        transfer = subprocess.check_output(["curl", "-fSs", "--retry", "2", "--retry-max-time", "240",
            "--max-time", "240", "--max-filesize", LIMIT, "--output", str(raw),
            "--write-out", "%{http_code} %{size_download} %{time_total} %{speed_download}", url], text=True)
        if not transfer.startswith("200 "):
            raise ValueError(f"unexpected HTTP response: {transfer}")
        parsed = json.loads(subprocess.check_output([binary, "-archive", str(raw),
            "-symbol", symbol, "-day", str(day)], timeout=600))
        parsed["source"] = url
        parsed["transfer"] = transfer
        partial = target.with_suffix(".partial")
        with partial.open("wb") as f:
            f.write(gzip.compress(json.dumps(parsed, sort_keys=True, separators=(",", ":")).encode(),mtime=0))
            f.flush()
            os.fsync(f.fileno())
        partial.replace(target)
        return "done",str(day),ticker,parsed["compressed_bytes"],round(time.monotonic()-started,3)

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--inventory", required=True, type=pathlib.Path)
    p.add_argument("--binary", required=True)
    p.add_argument("--output", required=True, type=pathlib.Path)
    p.add_argument("--scratch", required=True, type=pathlib.Path)
    p.add_argument("--start", required=True, type=dt.date.fromisoformat)
    p.add_argument("--end", required=True, type=dt.date.fromisoformat)
    p.add_argument("--assets", nargs="*")
    p.add_argument("--workers", type=int, default=2, choices=(1,2))
    args = p.parse_args()
    args.scratch.mkdir(parents=True,exist_ok=True)
    args.output.mkdir(parents=True,exist_ok=True)
    selected = sorted(jobs(json.loads(args.inventory.read_text()),args.start,args.end,args.assets))
    failures = 0
    with concurrent.futures.ThreadPoolExecutor(max_workers=args.workers) as pool:
        pending = {pool.submit(process, job, args.binary, args.output, args.scratch): job for job in selected}
        for task in concurrent.futures.as_completed(pending):
            try:
                print(json.dumps(task.result()),flush=True)
            except (OSError, subprocess.SubprocessError, ValueError, KeyError) as err:
                day, ticker, _ = pending[task]
                print(json.dumps(("failed",str(day),ticker,str(err))),flush=True)
                failures += 1
    print(json.dumps({"jobs":len(selected),"failures":failures}),flush=True)
    if failures:
        raise SystemExit(1)

if __name__ == "__main__":
    main()
