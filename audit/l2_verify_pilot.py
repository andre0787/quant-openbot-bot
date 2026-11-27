"""Independently replay selected pilot samples using Decimal and flat maps."""
import argparse
import decimal
import hashlib
import json
import pathlib
import tarfile

D = decimal.Decimal

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=pathlib.Path)
    parser.add_argument("sample", type=pathlib.Path)
    args = parser.parse_args()
    result = json.loads(args.sample.read_text())
    with args.archive.open("rb") as raw:
        assert hashlib.file_digest(raw,"sha256").hexdigest()==result["archive_sha256"]
    quotes = result["quotes"]
    positions = sorted(set(range(0,len(quotes),max(1,len(quotes)//12))) | {len(quotes)-1})
    expected = iter(quotes[i] for i in positions)
    sample = next(expected, None)
    last = 0
    events = snapshots = 0
    bid, ask = {}, {}
    def verify():
        assert last == sample["source_ms"] <= sample["at_ms"]
        assert sample["at_ms"]-last <= result["max_age_ms"]
        assert max(bid) == D(sample["bid"]) and min(ask) == D(sample["ask"])
        assert bid[max(bid)] == D(sample["bid_contracts"])
        assert ask[min(ask)] == D(sample["ask_contracts"])
    with tarfile.open(args.archive,"r|gz") as archive:
        member=archive.next()
        with archive.extractfile(member) as lines:
            for raw in lines:
                event=json.loads(raw)
                stamp=int(event["ts"])
                while sample and sample["at_ms"] < stamp:
                    verify()
                    sample=next(expected,None)
                assert stamp>=last and event["instId"]==result["symbol"]
                if event["action"]=="snapshot":
                    bid.clear()
                    ask.clear()
                    snapshots+=1
                else:
                    assert event["action"]=="update"
                for book,levels in ((bid,event["bids"]),(ask,event["asks"])):
                    for p,q,*_ in levels:
                        if D(q):
                            book[D(p)]=D(q)
                        else:
                            book.pop(D(p),None)
                events+=1
                last=stamp
    while sample:
        verify()
        sample=next(expected,None)
    assert events==result["events"] and snapshots==result["snapshots"]
    print(f"VERIFIED piloto {result['symbol']} {events} eventos e {len(positions)} observações conferidas")

if __name__=="__main__":
    main()
