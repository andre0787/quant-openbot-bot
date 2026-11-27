"""Inventory official L2 archive coverage without downloading entire day files."""
import datetime as dt
import json
import pathlib
import sys

from fetch_okx import SYMBOLS, milliseconds, request

START = dt.date(2026, 9, 19)
END = dt.date(2026, 11, 21)

def main():
    days = (END-START).days
    inventories = {market: {} for market in SYMBOLS}
    failed = []
    for offset in range(0, days, 7):
        first = START + dt.timedelta(days=offset)
        last = min(first + dt.timedelta(days=6), END - dt.timedelta(days=1))
        for i in range(0,len(SYMBOLS),5):
            batch = SYMBOLS[i:i+5]
            try:
                data = request("public/market-data-history", module=4, instType="SWAP",
                               instFamilyList=",".join(s+"-USDT" for s in batch), dateAggrType="daily",
                               begin=milliseconds(str(first)), end=milliseconds(str(last)))
            except RuntimeError as err:
                failed.append(dict(first=str(first),last=str(last),markets=batch,error=str(err)))
                continue
            for block in data:
                for item in block["details"]:
                    market = item["instFamily"].split("-")[0]
                    for file in item["groupDetails"]:
                        inventories[market][file["filename"]] = file["sizeMB"]
    output = dict(first=str(START), last_exclusive=str(END), expected_days=days, archives=inventories,
                  query_failures=failed,
                  metadata_checked=["https://www.okx.com/docs-v5/en/#public-data-rest-api-get-instruments",
                                    "https://www.okx.com/docs-v5/trick_en/","https://www.okx.com/historical-data"])
    pathlib.Path(sys.argv[1]).write_text(json.dumps(output,sort_keys=True,indent=2)+"\n")

if __name__ == "__main__":
    main()
