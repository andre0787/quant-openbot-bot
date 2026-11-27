"""Integration tests using the PAPER CLI, temporary state and simulated delivery."""
from contextlib import closing
import http.server
import json
import os
import pathlib
import sqlite3
import subprocess
import sys
import tempfile
import threading

from consume_outbox import consume, deliver_local
from replay_corrected import Handler, book, directional, eth, payload, symbol

def main():
    binary = os.environ["QUANT_REPLAY_BIN"]
    with tempfile.TemporaryDirectory() as scratch, http.server.HTTPServer(("127.0.0.1", 0), Handler) as server:
        root = pathlib.Path(scratch)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        endpoint = f"http://127.0.0.1:{server.server_port}/fixture"

        def call(action, path, *args, ok=True):
            result = subprocess.run([binary, "papertrade", action, "--state", str(path), *args],
                                    capture_output=True, text=True, check=False)
            assert (result.returncode == 0) == ok, (result.args,result.stderr)
            return json.loads(result.stdout) if ok and result.stdout else result.stderr

        def sync(path, *args, ok=True):
            return call("sync", path, "--json", "--monitor", endpoint, *args, ok=ok)

        state = root / "outbox.json"
        book(100, eth)
        initial, = sync(state)["notifications"]
        assert not sync(state)["notifications"]
        retry, = sync(state, "--retry-pending")["notifications"]
        assert initial == retry
        receipts = root / "simulated-delivery.sqlite"
        def fail(*_):
            raise InterruptedError("falha simulada")
        try:
            consume([retry], fail, lambda _: sys.exit("ACK indevido"))
        except InterruptedError:
            pass
        else:
            raise AssertionError("falha do transporte não propagada")
        assert call("outbox", state) == [initial] and not receipts.exists()

        # Kill a separate process immediately after the local transport commits,
        # before it has the opportunity to call ACK on the CLI.
        crash_code = (
            "import json,os,sys; from consume_outbox import deliver_local;"
            "deliver_local(sys.argv[1],'eth-fixture',json.loads(sys.stdin.read()));os._exit(31)"
        )
        crash = subprocess.run([sys.executable, "-c", crash_code, str(receipts)],
                               cwd=pathlib.Path(__file__).resolve().parent,
                               input=json.dumps(retry), text=True, check=False)
        assert crash.returncode == 31 and call("outbox", state) == [initial]
        book(100, eth, age=-24)
        sync(state, "--retry-pending", ok=False)
        subprocess.check_call([sys.executable, str(pathlib.Path(__file__).with_name("consume_outbox.py")),
                               "--cli", binary, "--state", str(state), "--book", "eth-fixture",
                               "--receipts", str(receipts)])
        with closing(sqlite3.connect(receipts)) as db:
            assert db.execute("SELECT book,event_id FROM deliveries").fetchall() == [("eth-fixture", initial["id"])]
        assert call("outbox",state) == []
        book(100, eth)
        assert not sync(state,"--retry-pending")["notifications"]
        print("PASS transporte falhou, processo caiu entre entrega e ACK, retomada confirmou uma única entrega")

        def empty(path, cash, initial=1000):
            path.write_text(json.dumps(dict(initial_equity=initial,current_equity=cash,cash_balance=cash,
                allocated_margin=0,margin_per_trade=10,fee_rate=.0005,slippage=.0002,
                max_margin_pct=25,trend_margin_pct=18,positions={},closed_trades=[])))

        original = root / "original.json"
        empty(original, 1000)
        aliases = [original, str(root) + "/./" + original.name, root / "symlink.json", root / "hardlink.json"]
        aliases[2].symlink_to(original)
        os.link(original, aliases[3])
        for i, alias in enumerate(aliases):
            destination = root / f"duplicate-{i}.json"
            error = call("migrate", destination, "--sources", f"a={original},b={alias}",
                         "--disjoint-capital", ok=False)
            assert "arquivo de origem duplicado" in error and not destination.exists()
        print("PASS mesmo caminho, alias, symlink e hardlink rejeitados sem gravar destino")

        minus, plus, merged = [root / f"{label}.json" for label in ("minus", "plus", "merged")]
        empty(minus,990.48)
        empty(plus,1009.52)
        origins = f"a={minus},b={plus}"
        summary = call("migrate",merged,"--sources",origins,"--disjoint-capital")
        assert summary["unexplained_cash_difference"] == "0" and summary["requires_reconciliation"]
        risk = call("history",merged)
        assert risk["requires_reconciliation"]
        assert [r["unexplained_cash_difference"] for r in risk["source_reconciliations"].values()] == ["-9.52","9.52"]
        assert not risk["cash_events"]
        book(100,eth)
        blocked = sync(merged)["portfolio"]
        assert blocked["requires_reconciliation"] and not blocked["positions"]
        assert call("history",merged)["requires_reconciliation"]

        clean = root / "clean.json"
        empty(minus,1000)
        empty(plus,1000)
        call("migrate",clean,"--sources",origins,"--disjoint-capital")
        assert not call("history",clean)["requires_reconciliation"]
        assert symbol in sync(clean)["portfolio"]["positions"]
        print("PASS divergências compensadas bloqueiam após reabrir e livros limpos permitem entrada")

        fixture_path = pathlib.Path(__file__).resolve().parent.parent / "internal/papertrader/testdata/legacy_unreconciled.json"
        legacy_a = root / "legacy-a.json"
        legacy_b = root / "legacy-b.json"
        legacy_a.write_bytes(fixture_path.read_bytes())
        legacy = json.loads(legacy_a.read_bytes())
        legacy["cash_balance"] = 999.52
        legacy_b.write_text(json.dumps(legacy))
        legacy_sources = f"a={legacy_a},b={legacy_b}"
        legacy_merged = root / "legacy-merged.json"
        summary = call("migrate", legacy_merged, "--sources", legacy_sources, "--disjoint-capital")
        assert summary["unexplained_cash_difference"] == "0"
        assert summary["requires_reconciliation"]
        status = call("status", legacy_merged, "--json")
        assert status["requires_reconciliation"]
        assert set(status["positions"]) == {symbol, symbol + "@b"}
        assert status["migrated_books"]["a"]["unexplained_cash_difference"] == "-9.52"
        assert status["migrated_books"]["b"]["unexplained_cash_difference"] == "9.52"
        assert not status.get("cash_events") and not status["closed_trades"]

        btc = "BTC-USDT-SWAP"
        book(100, directional)
        payload["assets"][0]["symbol"] = btc
        payload["protection_quotes"][btc] = payload["protection_quotes"][symbol]
        held = sync(legacy_merged)["portfolio"]
        assert held["requires_reconciliation"] and set(held["positions"]) == set(status["positions"])
        assert call("status", legacy_merged, "--json")["requires_reconciliation"]

        # Same two legacy positions, quotes and signal, with explained balances.
        legacy["cash_balance"] = 990
        legacy["current_equity"] = 1000
        legacy_a.write_text(json.dumps(legacy))
        legacy_b.write_text(json.dumps(legacy))
        legacy_clean = root / "legacy-clean.json"
        call("migrate", legacy_clean, "--sources", legacy_sources, "--disjoint-capital")
        assert not call("status", legacy_clean, "--json").get("requires_reconciliation", False)
        assert btc in sync(legacy_clean)["portfolio"]["positions"]
        print("PASS fixture legada exata mantém bloqueio no status após reabrir e ressincronizar")

        regular, dedicated, unified = [root / f"{label}.json" for label in ("regular","dedicated","unified")]
        filter_eth = ("--symbols",symbol,"--strategy",eth)
        empty(unified,2000,initial=2000)
        book(100,directional)
        assert sync(regular)["portfolio"]["positions"][symbol]["strategy"] == directional
        assert sync(unified)["portfolio"]["positions"][symbol]["strategy"] == directional
        assert not sync(dedicated,*filter_eth)["portfolio"]["positions"]

        book(100,eth)
        a, b, one = (sync(regular)["portfolio"],sync(dedicated,*filter_eth)["portfolio"],
                     sync(unified,*filter_eth)["portfolio"])
        assert a["positions"][symbol]["strategy"] == directional
        assert b["positions"][symbol]["strategy"] == eth
        assert one["positions"][symbol]["strategy"] == directional
        assert a["initial_equity"] + b["initial_equity"] == one["initial_equity"] == 2000
        assert b["positions"][symbol]["leverage"] <= 5
        print("PASS duas entradas CLI com o mesmo capital agregado mantêm duas exposições em arquivos separados e uma em estado comum")
        server.shutdown()

if __name__ == "__main__":
    main()
