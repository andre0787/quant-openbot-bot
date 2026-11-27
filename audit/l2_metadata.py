"""Report historical multipliers observed in paired public candle volumes."""
from collections import Counter
from fractions import Fraction
import gzip
import json
import pathlib
import sys

def main():
    root=pathlib.Path(sys.argv[1])
    report={}
    for file in sorted(root.glob("*.json.gz")):
        with gzip.open(file,"rt") as src:
            data=json.load(src)
        observations=Counter()
        for row in data["candles"]:
            contracts=Fraction(row[5])
            if contracts>0:
                observations[str(Fraction(row[6])/contracts)]+=1
        report[data["symbol"]]={"first_open_ms":int(data["candles"][0][0]),
            "last_open_ms":int(data["candles"][-1][0]),"candle_count":len(data["candles"]),
            "base_per_contract_observed":dict(observations)}
    print(json.dumps(report,sort_keys=True,indent=2))

if __name__=="__main__":
    main()
