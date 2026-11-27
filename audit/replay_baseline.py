import datetime as dt
import http.server, json, pathlib, subprocess, threading
import os
root = pathlib.Path(os.environ['QUANT_REPLAY_DIR'])
now = dt.datetime.now(dt.timezone.utc)
def stamp(hours):
    return (now + dt.timedelta(hours=hours)).isoformat()
symbol = 'ETH-USDT-SWAP'
strategy = 'ETH Alavancado'
snapshot = {}
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(snapshot).encode())
    def log_message(self, *_):
        pass
with http.server.HTTPServer(('127.0.0.1', 0), Handler) as server:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    path = root / 'fixture.json'
    path.unlink(missing_ok=True)
    def sync():
        return json.loads(subprocess.check_output([os.environ['QUANT_REPLAY_BIN'], 'papertrade', 'sync', '--state', str(path), '--monitor', f'http://127.0.0.1:{server.server_port}/fixture', '--symbols', symbol, '--strategy', strategy, '--json']))
    def feed(price, signals, age=0):
        snapshot.update(checked_at=stamp(age), assets=[dict(symbol=symbol, readings=[dict(status='Avaliado', timeframe='1H', close_price=price, closed_at=stamp(age), signals=signals)])])
    signal = dict(strategy=strategy, side='LONG', reference_price=100, reference_stop=95)
    feed(100, [signal], -24)
    opened = sync()['portfolio']
    assert symbol in opened['positions']
    print('snapshot de 24 horas abriu posição')
    position = opened['positions'][symbol]
    assert position['max_holding_hours'] == 72
    position['entry_time'] = stamp(-73)
    path.write_text(json.dumps(opened))
    feed(100, [])
    expired = sync()['portfolio']['closed_trades'][-1]
    assert 'Time-Stop' in expired['reason']
    print('ETH Alavancado foi encerrado por tempo')
    position['entry_time'] = stamp(-1)
    path.write_text(json.dumps(opened))
    feed(90, [])
    stopped = sync()['portfolio']['closed_trades'][-1]
    assert 94.9 < stopped['exit_price'] < 95
    print('stop 95, preço observado 90, saída simulada', stopped['exit_price'])
    path.unlink()
    feed(100, [signal])
    fresh = sync()['portfolio']
    assert symbol in fresh['positions']
    fresh['positions'][symbol]['stop_loss'] = 101
    path.write_text(json.dumps(fresh))
    replay = sync()['portfolio']
    assert symbol in replay['positions'] and len(replay['closed_trades']) == 1
    print('o mesmo snapshot fechou e reabriu a posição')
    def standard():
        return json.loads(subprocess.check_output([os.environ['QUANT_REPLAY_BIN'], 'papertrade', 'sync', '--state', str(path), '--monitor', f'http://127.0.0.1:{server.server_port}/fixture', '--symbols', symbol, '--json']))
    path.unlink(missing_ok=True)
    feed(100, [dict(strategy='Donchian 40/20', side='LONG', reference_price=100, reference_stop=95)])
    fresh = standard()['portfolio']
    feed(108, [])
    partial = standard()
    assert partial['portfolio']['positions'][symbol]['margin'] == 5
    assert partial['portfolio']['cash_balance'] > 995
    assert not partial['portfolio']['closed_trades']
    print('parcial alterou caixa sem lançamento em closed_trades')
    feed(108, [dict(strategy='Outra estratégia', side='SHORT', reference_price=108, reference_stop=113)])
    reverse = standard()['portfolio']
    assert reverse['closed_trades'][-1]['strategy'] == 'Donchian 40/20'
    assert reverse['positions'][symbol]['side'] == 'SHORT'
    print('sinal de outra estratégia reverteu a posição')
    path.unlink(missing_ok=True)
    feed(100, [signal])
    fresh = sync()['portfolio']
    fresh['positions'] = {}
    fresh.update(cash_balance=100, allocated_margin=0, current_equity=100)
    path.write_text(json.dumps(fresh))
    pos = sync()['portfolio']['positions'][symbol]
    risk = abs(pos['entry_price'] - pos['stop_loss']) * pos['size']
    assert risk > 0.75
    print(f'risco ao stop US$ {risk:.2f} com patrimônio US$ 100 e limite US$ 0,75')
