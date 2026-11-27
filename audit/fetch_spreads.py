"""Sample bounded prefixes of OKX L2 archives before the holdout window."""
import concurrent.futures
import decimal
import hashlib
import json
import math
import pathlib
import subprocess
import sys
import zlib

from fetch_okx import SYMBOLS, milliseconds, request

D = decimal.Decimal
DATES = ("2026-09-10", "2026-09-12", "2026-09-17")
PREFIX_BYTES = 1048576

def sample(file):
    url = file["url"]
    assert url.startswith("https://static.okx.com/cdn/")
    binary = subprocess.check_output(["curl", "-fsS", "--max-time", "15", "--retry", "1",
                                      "--range", f"0-{PREFIX_BYTES - 1}",
                                      "--max-filesize", str(PREFIX_BYTES), url])
    archive = zlib.decompressobj(31).decompress(binary)
    if archive[257:262] != b"ustar":
        raise ValueError("unsupported archive format")
    record = dict(source=url, prefix_sha256=hashlib.sha256(binary).hexdigest(), bytes=len(binary), quotes=[])
    bid, ask = {}, {}
    sampled_seconds = set()
    for line in archive[512:].splitlines()[:-1]:
        event = json.loads(line)
        if event["action"] == "snapshot":
            bid, ask = {}, {}
        for book, key in ((bid, "bids"), (ask, "asks")):
            for price, amount, *_ in event[key]:
                price = D(price)
                if D(amount):
                    book[price] = amount
                else:
                    book.pop(price, None)
        ms = int(event["ts"])
        if ms // 1000 in sampled_seconds or not bid or not ask:
            continue
        best_bid, best_ask = max(bid), min(ask)
        if best_ask < best_bid:
            continue
        record["quotes"].append([ms, str(best_bid), str(best_ask)])
        sampled_seconds.add(ms // 1000)
    return file["filename"], record

def main():
    states = {sym: dict(bps_p75=None, observations=0, archives={}) for sym in SYMBOLS}
    files = {}
    for date in DATES:
        for i in range(0, len(SYMBOLS), 5):
            families = ",".join(ticker + "-USDT" for ticker in SYMBOLS[i:i+5])
            timestamp = milliseconds(date)
            reply = request("public/market-data-history", module=4, instType="SWAP", instFamilyList=families,
                            dateAggrType="daily", begin=timestamp, end=timestamp)
            for block in reply:
                for group in block["details"]:
                    for file in group["groupDetails"]:
                        files[file["filename"]] = file
    with concurrent.futures.ThreadPoolExecutor(max_workers=6) as pool:
        futures = {name: pool.submit(sample, file) for name, file in files.items()}
        for name in sorted(futures):
            archive = states[name.split("-")[0]]["archives"]
            try:
                key, data = futures[name].result()
                archive[key] = data
            except (ValueError, OSError, subprocess.CalledProcessError, KeyError) as err:
                archive[name] = {"error": str(err)}
    for state in states.values():
        values = sorted((D(ask)-D(bid))/D(bid)*10000
                        for archive in state["archives"].values() for _, bid, ask in archive.get("quotes", []))
        state["observations"] = len(values)
        if values:
            state["bps_p75"] = float(values[math.ceil(len(values)*.75)-1])
    pathlib.Path(sys.argv[1]).write_text(json.dumps(states, sort_keys=True, indent=2) + "\n")

if __name__ == "__main__":
    main()
