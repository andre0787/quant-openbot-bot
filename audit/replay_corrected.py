"""Exercise seven audit regressions through the normal PAPER CLI with a local feed."""
import concurrent.futures
import datetime as dt
import http.server
import json
import os
import pathlib
import subprocess
import tempfile
import threading

symbol = "ETH-USDT-SWAP"
eth = "ETH Alavancado"
directional = "Donchian 40/20"
payload = {}

def stamp(at):
    return at.isoformat()

class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(payload).encode())

    def log_message(self, *_):
        pass

def book(price, label=None, side="LONG", age=0, stop=95):
    now = dt.datetime.now(dt.timezone.utc) + dt.timedelta(hours=age)
    signals = [] if label is None else [dict(strategy=label, side=side, reference_price=100, reference_stop=stop)]
    payload.update(
        checked_at=stamp(now),
        protection_quotes={symbol: dict(bid=str(price), ask=str(price), at=stamp(now))},
        assets=[dict(
            symbol=symbol,
            instrument_spec=dict(tick="0.01", lot="0.0001", min_size="0.0001", funding_rate="0"),
            readings=[dict(status="Avaliado", timeframe="1H", close_price=100,
                           closed_at=stamp(now), regime="BULL_TREND", atr_fraction=0.01, signals=signals)],
        )],
    )

def main():
    with tempfile.TemporaryDirectory() as scratch, http.server.HTTPServer(("127.0.0.1", 0), Handler) as server:
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        path = pathlib.Path(scratch) / "portfolio.json"
        binary = os.environ["QUANT_REPLAY_BIN"]
        common = ["--state", str(path)]
        endpoint = f"http://127.0.0.1:{server.server_port}/fixture"

        def sync():
            return subprocess.run([binary, "papertrade", "sync", *common, "--monitor", endpoint, "--json"],
                                  capture_output=True, text=True, check=False)

        def portfolio():
            call = sync()
            assert call.returncode == 0, call.stderr
            return json.loads(call.stdout)["portfolio"]

        book(100, eth, age=-24)
        result = sync()
        assert result.returncode != 0 and "frescor" in result.stderr and not path.exists()
        print("PASS snapshot de 24h recusado")

        book(100, eth)
        opened = portfolio()
        position = opened["positions"][symbol]
        assert position.get("max_holding_hours", 0) == 0
        position["max_holding_hours"] = 72
        position["entry_time"] = stamp(dt.datetime.now(dt.timezone.utc) - dt.timedelta(hours=73))
        path.write_text(json.dumps(opened))
        book(100)
        held = portfolio()
        assert symbol in held["positions"] and not held["closed_trades"]
        print("PASS ETH sem time-stop")

        book(90)
        stopped = portfolio()["closed_trades"][-1]
        assert stopped["exit_price"] == 89.98 and stopped["reason"] == "Stop Loss Atingido", stopped
        print("PASS gap de stop executado a 89,98")

        path.unlink()
        book(100, eth)
        opened = portfolio()
        bookmark = payload["assets"][0]["readings"][0]["closed_at"]
        book(90, eth)
        payload["assets"][0]["readings"][0]["closed_at"] = bookmark
        replay = portfolio()
        assert symbol not in replay["positions"] and len(replay["closed_trades"]) == 1
        book(100, eth)
        payload["assets"][0]["readings"][0]["closed_at"] = bookmark
        assert symbol not in portfolio()["positions"]
        print("PASS candle consumido não reabre após reiniciar a CLI")

        path.unlink()
        book(100, directional)
        opened = portfolio()
        book(108)
        partial = portfolio()
        event, = partial["closed_trades"]
        assert event["partial"] and event["position_id"] == opened["positions"][symbol]["id"]
        delta = partial["cash_balance"] - opened["cash_balance"]
        assert abs(delta - event["margin"] - event["pnl"]) < 1e-9
        print("PASS parcial registrou caixa, margem liberada e taxas")

        book(108, "Outra estratégia", side="SHORT", stop=113)
        reversal = portfolio()
        assert len(reversal["closed_trades"]) == 1 and reversal["positions"][symbol]["side"] == "LONG"
        book(108, directional, side="SHORT", stop=113)
        reversal = portfolio()
        assert len(reversal["closed_trades"]) == 2 and reversal["positions"][symbol]["side"] == "SHORT"
        print("PASS só o sinal oposto da estratégia de origem reverte")

        path.unlink()
        book(100, eth)
        opened = portfolio()
        opened.update(positions={}, cash_balance=100, allocated_margin=0, current_equity=100,
                      initial_equity=100, day_equity_peak=100)
        path.write_text(json.dumps(opened))
        book(100, eth)
        position = portfolio()["positions"][symbol]
        entry = position["entry_price"]
        stop_fill = 94.98
        risk = position["size"] * (entry - stop_fill + (entry + stop_fill) * 0.0005)
        assert 0.74 < risk <= 0.75, risk
        print(f"PASS risco ao stop com taxas e slippage US$ {risk:.6f} de US$ 0,75")

        path.unlink()
        book(100, eth)
        with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
            responses = list(pool.map(lambda _: sync(), range(2)))
        assert all(result.returncode == 0 for result in responses)
        payloads = [json.loads(result.stdout) for result in responses]
        openings = [n for response in payloads for n in response["notifications"] or [] if n["type"] == "OPEN"]
        assert len(openings) == 1
        outbox = [binary, "papertrade", "outbox", *common]
        pending, = json.loads(subprocess.check_output(outbox))
        assert pending["id"] == openings[0]["id"]
        subprocess.check_call([binary, "papertrade", "ack", *common, "--id", pending["id"]])
        assert json.loads(subprocess.check_output(outbox)) == []
        assert not json.loads(sync().stdout)["notifications"]
        print("PASS concorrência, deduplicação, recuperação e confirmação da caixa de saída")
        server.shutdown()

if __name__ == "__main__":
    main()
