#!/usr/bin/env python3
"""Render the leveraged portfolio study (1h and 4h) as a static HTML page.

Usage:
  python3 docs/qa/gen_leveraged_report.py --h1 docs/qa/leveraged-1h.json \
      --h4 docs/qa/leveraged-4h.json --out docs/qa/report-leveraged.html
"""
import argparse
import datetime as dt
import html
import json
import math

MONTHS_PT = ["jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"]


def usd(v, digits=0, sign=False):
    s = f"{v:+,.{digits}f}" if sign else f"{v:,.{digits}f}"
    return s.replace(",", "X").replace(".", ",").replace("X", ".")


def pct(v, digits=1, sign=True):
    return (f"{v:+.{digits}f}%" if sign else f"{v:.{digits}f}%").replace(".", ",")


def num(v, digits=1):
    return f"{v:.{digits}f}".replace(".", ",")


def day(ts):
    return dt.datetime.fromtimestamp(ts / 1000, dt.timezone.utc).strftime("%d/%m/%Y")


def month_label(key):
    y, m = key.split("-")
    return f"{MONTHS_PT[int(m) - 1]}/{y[2:]}"


def cls(v):
    return "pos" if v > 0 else ("neg" if v < 0 else "flat")


def binomial_at_least(k, n):
    return sum(math.comb(n, i) for i in range(k, n + 1)) / 2 ** n


def leverage_at(stop_pct, k):
    need = k * stop_pct / 100 + 0.005
    return math.floor(min(20.0, 1 / need) * 10) / 10


def leverage_rows():
    rows = []
    for stop in [1.0, 1.5, 2.0, 3.0, 4.0, 5.0, 8.0, 10.0]:
        lev15 = leverage_at(stop, 1.5)
        lev20 = leverage_at(stop, 2.0)
        notional = 10 * lev15
        loss = notional * stop / 100
        liq = (1 / lev15 - 0.005) * 100
        rows.append((stop, lev15, lev20, notional, loss, loss / 10 * 100, liq))
    return rows


def svg_equity(points, width=980, height=250):
    if not points or len(points) < 2:
        return "<p class='muted'>Sem curva de capital.</p>"
    xs = [p["time"] for p in points]
    ys = [p["equity"] for p in points]
    lo, hi = min(ys), max(ys)
    pad = (hi - lo) * 0.08 or 1
    lo, hi = lo - pad, hi + pad
    x0, x1 = min(xs), max(xs)
    w, h, m = width, height, 30
    path = []
    for x, y in zip(xs, ys):
        px = m + (x - x0) / (x1 - x0 or 1) * (w - 2 * m)
        py = h - m - (y - lo) / (hi - lo or 1) * (h - 2 * m)
        path.append(f"{px:.1f},{py:.1f}")
    base = h - m - (1000 - lo) / (hi - lo or 1) * (h - 2 * m)
    return "".join([
        f'<svg viewBox="0 0 {w} {h}" class="chart" role="img" aria-label="curva de capital">',
        f'<line x1="{m}" y1="{base:.1f}" x2="{w - m}" y2="{base:.1f}" class="axis"/>',
        f'<text x="{m}" y="{base - 5:.1f}" class="axis-label">$1.000</text>',
        f'<polyline points="{" ".join(path)}" class="equity-line"/>',
        f'<text x="{m}" y="{h - 8}" class="axis-label">{day(x0)}</text>',
        f'<text x="{w - m}" y="{h - 8}" class="axis-label" text-anchor="end">{day(x1)}</text>',
        f'<text x="{w - m}" y="{m - 10}" class="axis-label" text-anchor="end">máx ${usd(hi)} · mín ${usd(lo)}</text>',
        "</svg>",
    ])


def svg_months(months, key="pnl", width=980, height=260, label_cfg=False):
    if not months:
        return "<p class='muted'>Sem série mensal.</p>"
    values = [m[key] for m in months]
    hi = max(values + [0])
    lo = min(values + [0])
    span = (hi - lo) or 1
    w, h, m = width, height, 30
    n = len(values)
    slot = (w - 2 * m) / n
    bar_w = slot * 0.5
    zero = h - m - (0 - lo) / span * (h - 2 * m)
    parts = [f'<svg viewBox="0 0 {w} {h}" class="chart" role="img" aria-label="resultado mensal">']
    parts.append(f'<line x1="{m}" y1="{zero:.1f}" x2="{w - m}" y2="{zero:.1f}" class="axis"/>')
    for i, item in enumerate(months):
        v = item[key]
        y = h - m - (v - lo) / span * (h - 2 * m)
        x = m + i * slot + (slot - bar_w) / 2
        top = min(y, zero)
        height = abs(zero - y)
        kind = "pos" if v > 0 else "neg"
        parts.append(f'<rect x="{x:.1f}" y="{top:.1f}" width="{bar_w:.1f}" height="{max(height, 1):.1f}" class="bar-{kind}"/>')
        parts.append(f'<text x="{x + bar_w / 2:.1f}" y="{h - 8}" class="axis-label" text-anchor="middle">{month_label(item["month"])}</text>')
        ty = top - 5 if v >= 0 else min(top + height + 13, h - 26)
        parts.append(f'<text x="{x + bar_w / 2:.1f}" y="{ty:.1f}" class="bar-label {kind}" text-anchor="middle">{usd(v)}</text>')
    parts.append("</svg>")
    return "".join(parts)


def table(headers, rows, klass="data"):
    head = "".join(f"<th>{h}</th>" for h in headers)
    body = "".join("<tr>" + "".join(f"<td>{c}</td>" for c in r) + "</tr>" for r in rows)
    return f'<div class="table-wrap"><table class="{klass}"><thead><tr>{head}</tr></thead><tbody>{body}</tbody></table></div>'


def build(h1, h4, generated):
    h4c, h4s = h4["chosen"], h4["is_chosen"]
    h1c, h1s = h1["chosen"], h1["is_chosen"]
    s4, s1 = h4["settings"], h4["settings"]
    o4, i4 = h4c["out_of_sample"], h4c["in_sample"]
    o4s = h4s["out_of_sample"]
    wf4, wf1 = h4["walk_forward"], h1["walk_forward"]
    bench = h4["benchmark"]
    win_pairs = sum(1 for b in bench if b["pnl"] > 0)

    liq_rows = [[
        f"{num(stop, 1)}%", f"{num(lev15, 1)}x", f"{num(lev20, 1)}x", f"${usd(notional)}",
        f"${usd(loss, 2)}", f"{num(pm, 0)}%", f"{num(liq, 1)}%",
    ] for stop, lev15, lev20, notional, loss, pm, liq in leverage_rows()]

    tf_rows = []
    for label, strict, rec, wf in [("1 hora", h1s, h1c, wf1), ("4 horas", h4s, h4c, wf4)]:
        tf_rows.append([
            label,
            f'<span class="{cls(strict["in_sample"]["pnl"])}">${usd(strict["in_sample"]["pnl"])}</span> / '
            f'<span class="{cls(strict["out_of_sample"]["pnl"])}">${usd(strict["out_of_sample"]["pnl"])}</span>',
            pct(strict["out_of_sample"]["return_pct"]),
            f'{usd(strict["out_of_sample"]["max_dd_pct"], 1)}%',
            f'<span class="{cls(wf["total_pnl"])}">${usd(wf["total_pnl"])}</span>',
            f'{wf["positive_months"]}/{len(wf["months"])}',
            f'<span class="{cls(wf["worst_pnl"])}">${usd(wf["worst_pnl"])}</span>',
            f'<span class="{cls(rec["monthly_total_pnl"])}">${usd(rec["monthly_total_pnl"])}</span>',
        ])

    grid = sorted(h4["grid"], key=lambda r: (-r["positive_months"], -r["monthly_total_pnl"]))[:10]
    grid_rows = [[
        f'<span class="mono small">{html.escape(r["name"])}</span>',
        f'{r["positive_months"]}/{len(r["months"])}',
        f'<span class="{cls(r["monthly_total_pnl"])}">${usd(r["monthly_total_pnl"])}</span>',
        f'${usd(r["monthly_median_pnl"])}',
        f'${usd(r["monthly_worst_pnl"])}',
        f'<span class="{cls(r["is_first_half_pnl"])}">${usd(r["is_first_half_pnl"])}</span> / '
        f'<span class="{cls(r["is_second_half_pnl"])}">${usd(r["is_second_half_pnl"])}</span>',
        f'{r["is_trades"]}',
    ] for r in grid]

    lev_rows = [[
        row["name"], f'${usd(row["margin_usd"])}',
        f'<span class="{cls(row["outcome"]["pnl"])}">${usd(row["outcome"]["pnl"], 2)}</span>',
        pct(row["outcome"]["return_pct"]),
        pct(-row["outcome"]["max_dd_pct"], 1, sign=False),
        f'{row["outcome"]["trades"]}',
        f'{num(row["outcome"]["win_rate_pct"])}%',
        pct(row["outcome"]["avg_trade_pct"]),
    ] for row in h4["leverage_scenarios"]]

    per = h4["oos_per_symbol"]
    per_rows = [[
        st["symbol"].replace("-USDT-SWAP", ""), f'{st["trades"]}',
        f'<span class="{cls(st["pnl"])}">${usd(st["pnl"], 2)}</span>',
        f'{num(st["win_rate_pct"])}%', num(st["profit_factor"], 2),
        f'{num(st["avg_leverage"])}x', pct(st["best_pct"], 0), pct(st["worst_pct"], 0),
    ] for st in per[:10] + [None] + per[-6:] if st is not None]

    trades = h4["oos_trades"]
    best_trades = sorted(trades, key=lambda t: -t["return_on_margin_pct"])[:6]
    worst_trades = sorted(trades, key=lambda t: t["return_on_margin_pct"])[:6]
    trade_rows = [[
        html.escape(t["symbol"].replace("-USDT-SWAP", "")),
        "long" if t["dir"] > 0 else "short",
        dt.datetime.fromtimestamp(t["entry_time"] / 1000, dt.timezone.utc).strftime("%d/%m %H:%M"),
        f'{t["leverage"]:.1f}x', f'${usd(t["notional"], 0)}',
        f'<span class="{cls(t["pnl"])}">${usd(t["pnl"], 2)}</span>',
        f'<span class="{cls(t["return_on_margin_pct"])}">{pct(t["return_on_margin_pct"], 0)}</span>',
        {"stop": "stop", "liquidation": "liquidação", "signal": "sinal", "end": "fim"}.get(t["reason"], t["reason"]),
    ] for t in best_trades + worst_trades]

    wf_rows = [[
        month_label(m["month"]),
        f'<span class="mono small">{html.escape(m["config"])}</span>',
        f'{m["trades"]}',
        f'<span class="{cls(m["pnl"])}">${usd(m["pnl"], 2)}</span>',
    ] for m in wf4["months"]]

    best_pair = max(bench, key=lambda b: b["pnl"])
    worst_pair = min(bench, key=lambda b: b["pnl"])
    p_wf = binomial_at_least(wf4["positive_months"], len(wf4["months"]))
    p_rec = binomial_at_least(h4c["positive_months"], len(h4c["months"]))

    return f"""<!DOCTYPE html>
<html lang="pt-BR">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>Bullish Composite alavancado em 88 pares — backtest</title>
<style>
:root {{
  --bg:#0b0f17; --card:#131b26; --line:#233044; --text:#cbd5e1; --dim:#8b9bb4;
  --white:#f1f5f9; --green:#4ade80; --red:#f87171; --blue:#38bdf8; --amber:#facc15;
}}
* {{ box-sizing:border-box; }}
body {{ margin:0; background:var(--bg); color:var(--text); font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif; line-height:1.55; }}
.wrap {{ max-width:1180px; margin:0 auto; padding:32px 20px 72px; }}
header {{ border-bottom:1px solid var(--line); padding-bottom:22px; margin-bottom:28px; }}
.tag {{ display:inline-block; padding:3px 9px; border-radius:999px; font-size:11px; font-weight:700; letter-spacing:.04em; text-transform:uppercase; }}
.tag.green {{ background:rgba(34,197,94,.14); color:var(--green); border:1px solid rgba(34,197,94,.35); }}
.tag.blue {{ background:rgba(56,189,248,.12); color:var(--blue); border:1px solid rgba(56,189,248,.35); }}
.tag.amber {{ background:rgba(234,179,8,.12); color:var(--amber); border:1px solid rgba(234,179,8,.35); }}
h1 {{ color:var(--white); font-size:29px; margin:10px 0 6px; letter-spacing:-.02em; }}
h2 {{ color:var(--white); font-size:19px; margin:0 0 12px; }}
h3 {{ color:var(--white); font-size:15px; margin:18px 0 8px; }}
p {{ margin:8px 0; }}
.sub {{ color:var(--dim); font-size:14px; }}
.card {{ background:var(--card); border:1px solid var(--line); border-radius:12px; padding:20px 22px; margin:18px 0; }}
.grid2 {{ display:grid; grid-template-columns:repeat(auto-fit,minmax(250px,1fr)); gap:14px; }}
.kpi {{ background:linear-gradient(180deg,#16202d,#121a24); border:1px solid var(--line); border-radius:12px; padding:16px 18px; }}
.kpi .label {{ font-size:11px; letter-spacing:.08em; text-transform:uppercase; color:var(--dim); }}
.kpi .value {{ font-size:25px; font-weight:700; color:var(--white); margin-top:4px; }}
.kpi .note {{ font-size:12px; color:var(--dim); margin-top:2px; }}
.pos {{ color:var(--green); }}
.neg {{ color:var(--red); }}
.flat {{ color:var(--dim); }}
.warn {{ border-color:rgba(234,179,8,.35); background:rgba(234,179,8,.06); }}
.danger {{ border-color:rgba(239,68,68,.35); background:rgba(239,68,68,.06); }}
.ok {{ border-color:rgba(34,197,94,.35); background:rgba(34,197,94,.06); }}
.table-wrap {{ overflow-x:auto; margin:10px 0; }}
table {{ width:100%; border-collapse:collapse; font-size:13px; }}
th {{ text-align:left; font-weight:600; color:var(--dim); font-size:11px; text-transform:uppercase; letter-spacing:.05em; padding:8px 10px; border-bottom:1px solid var(--line); white-space:nowrap; }}
td {{ padding:8px 10px; border-bottom:1px solid rgba(35,48,68,.55); white-space:nowrap; }}
tbody tr:hover {{ background:rgba(56,189,248,.04); }}
.mono {{ font-family:ui-monospace,SFMono-Regular,Menlo,monospace; }}
.small {{ font-size:12px; }}
.chart {{ width:100%; height:auto; display:block; margin-top:8px; }}
.axis {{ stroke:#2b3b52; stroke-width:1; }}
.axis-label {{ fill:#7b8ba5; font-size:11px; font-family:ui-monospace,monospace; }}
.equity-line {{ fill:none; stroke:#38bdf8; stroke-width:2; }}
.bar-pos {{ fill:rgba(74,222,128,.75); }}
.bar-neg {{ fill:rgba(248,113,113,.75); }}
.bar-label {{ font-size:10px; font-family:ui-monospace,monospace; }}
ol, ul {{ margin:8px 0 8px 20px; padding:0; }}
li {{ margin:5px 0; }}
code {{ background:rgba(56,189,248,.1); color:#bae6fd; padding:1px 5px; border-radius:4px; font-size:12px; }}
.footer {{ color:var(--dim); font-size:12px; border-top:1px solid var(--line); margin-top:34px; padding-top:16px; }}
.badge-row {{ display:flex; flex-wrap:wrap; gap:8px; margin-top:12px; }}
</style>
</head>
<body>
<div class="wrap">
<header>
  <span class="tag blue">Estudo alavancado · margem isolada de $10</span>
  <span class="tag amber">não validado para capital real</span>
  <h1>Bullish Composite em 88 pares: alavancagem dimensionada pelo stop</h1>
  <p class="sub">Margem de ${usd(s4["margin_usd"])} por operação · até {s4["max_parallel"]} posições simultâneas ·
  caixa de ${usd(s4["initial_equity"])} · taxas {s4["fee_rate"]*100:.2f}% + slippage {s4["slippage"]*100:.2f}% por ponta ·
  {len(h4["symbols"])} pares · candles de 1h e 4h · gerado em {generated}</p>
  <div class="badge-row">
    <span class="tag green">4h: walk-forward {wf4["positive_months"]}/{len(wf4["months"])} meses positivos</span>
    <span class="tag blue">4h estrito OOS: {pct(o4s["return_pct"])}</span>
    <span class="tag amber">1h: reprovado em todos os cortes</span>
  </div>
</header>

<section class="card">
  <h2>Veredito em uma linha</h2>
  <p><strong>No gráfico de 4 horas a estratégia sobrevive aos custos; no de 1 hora ela não sobrevive ao giro.</strong>
  Com 88 pares, o protocolo estrito (escolher nos primeiros 70%, testar nos 30% finais) fez
  <span class="{cls(h4s["in_sample"]["pnl"])}">${usd(h4s["in_sample"]["pnl"])}</span> no treino e
  <span class="{cls(o4s["pnl"])}">${usd(o4s["pnl"])}</span> no teste (sobre $1.000), com drawdown de {num(o4s["max_dd_pct"])}%.
  No walk-forward — o teste mais honesto, em que cada mês só conhece os meses anteriores —
  foram <strong>{wf4["positive_months"]} de {len(wf4["months"])} meses positivos</strong>,
  somando <span class="{cls(wf4["total_pnl"])}">${usd(wf4["total_pnl"])}</span>, com pior mês em
  <span class="neg">−${usd(abs(wf4["worst_pnl"]))}</span>.</p>
  <p class="sub">Isso é promissor, não comprovado: {wf4["positive_months"]}/{len(wf4["months"])} meses tem
  p ≈ {num(p_wf, 2)} num teste binomial, ou seja, aproximadamente uma em cada três séries de moedas justas
  produziria algo assim. A alavancagem não criou o resultado — ela apenas amplificou um sinal que já existia no 4h.</p>
</section>

<div class="grid2">
  <div class="kpi"><div class="label">Walk-forward 4h</div><div class="value {cls(wf4["total_pnl"])}">${usd(wf4["total_pnl"])}</div><div class="note">{wf4["positive_months"]}/{len(wf4["months"])} meses · mediana ${usd(wf4["median_pnl"])} · pior ${usd(wf4["worst_pnl"])}</div></div>
  <div class="kpi"><div class="label">Protocolo estrito 4h (OOS)</div><div class="value {cls(o4s["pnl"])}">{pct(o4s["return_pct"])}</div><div class="note">${usd(o4s["pnl"])} em {o4s["trades"]} trades · DD {num(o4s["max_dd_pct"])}% · PF {num(o4s["profit_factor"], 2)}</div></div>
  <div class="kpi"><div class="label">Por operação (4h, OOS)</div><div class="value {cls(o4["avg_trade_pct"])}">{pct(o4["avg_trade_pct"])}</div><div class="note">sobre a margem · acerto {num(o4["win_rate_pct"])}% · alavancagem média {num(o4["avg_leverage"])}x</div></div>
  <div class="kpi"><div class="label">Walk-forward 1h</div><div class="value {cls(wf1["total_pnl"])}">${usd(wf1["total_pnl"])}</div><div class="note">{wf1["positive_months"]}/{len(wf1["months"])} meses · pior ${usd(wf1["worst_pnl"])}</div></div>
</div>

<section class="card">
  <h2>Como o tamanho da posição é calculado</h2>
  <p>A margem é isolada e fixa em $10. A alavancagem é a <strong>maior</strong> que ainda deixa o stop
  <strong>antes</strong> do preço de liquidação:</p>
  <p class="mono">alavancagem = 1 / (k × stop% + margem de manutenção de 0,5%) &nbsp;&nbsp;|&nbsp;&nbsp; teto de 20x</p>
  <p><code>k</code> é a folga de segurança: com k = 2 a liquidação fica a duas vezes a distância do stop
  (perda no stop ≈ 50% da margem); com k = 1,5 ela fica a uma vez e meia (perda ≈ 67%). A configuração
  recomendada usa <strong>k = 1,5</strong>; a tabela mostra as duas.</p>
  <p>Se o preço abrir um gap além da liquidação, a perda é limitada à margem. Entradas cujo stop cairia
  depois do preço de liquidação são descartadas pelo motor.</p>
  {table(["Distância do stop", "Alavancagem (k=1,5)", "Alavancagem (k=2)", "Notional com $10", "Perda no stop", "% da margem", "Distância até a liquidação"], liq_rows)}
  <p class="sub">Stops entre 1% e 10% do preço. Sem funding, sem impacto de mercado, sem rejeição de ordem.</p>
</section>

<section class="card">
  <h2>Resultado por tempo gráfico</h2>
  {table(["Timeframe", "Estrito: IS / OOS", "Retorno OOS", "DD OOS", "Walk-forward", "Meses +", "Pior mês WF", "Config. por persistência"], tf_rows)}
  <h3>1 hora: o custo de girar come o sinal</h3>
  <p>São {h1c["out_of_sample"]["trades"]} operações no trecho de teste, notional médio de
  ${usd(h1c["out_of_sample"]["avg_notional"])} e <strong>${usd(h1c["out_of_sample"]["total_fees"], 2)} só de taxas e slippage</strong>
  — {num(h1c["out_of_sample"]["total_fees"]/10)}% do caixa. O resultado por operação é
  {pct(h1c["out_of_sample"]["avg_trade_pct"])} da margem. Nenhuma das 128 combinações fechou o
  primeiro semestre no positivo, e 78 delas perderam nos dois semestres.</p>
  <h3>4 horas: menos giro, sinal sobrevive</h3>
  <p>A recomendada faz {o4["trades"]} operações no OOS, acerta {num(o4["win_rate_pct"])}% e tem
  profit factor {num(o4["profit_factor"], 2)} com foco em poucas pernas grandes: a melhor fez
  {pct(o4["best_trade_pct"], 0)} da margem, a pior {pct(o4["worst_trade_pct"], 0)}.
  Exposição média de {num(o4["avg_concurrent"])} posições simultâneas em 5 vagas.</p>
</section>

<section class="card">
  <h2>Curva de capital — janela de teste (4h)</h2>
  <p class="sub">Configuração recomendada, caixa de ${usd(s4["initial_equity"])}, {o4["trades"]} operações,
  drawdown máximo de {num(o4["max_dd_pct"])}%.</p>
  {svg_equity(h4["oos_equity"])}
</section>

<section class="card">
  <h2>Walk-forward: a única curva sem olhar o futuro</h2>
  <p class="sub">A cada mês, a configuração é escolhida usando apenas os meses anteriores. O mês seguinte
  é simulado com caixa novo de ${usd(s4["initial_equity"])} e a configuração escolhida <em>antes</em> de conhecê-lo.
  Nenhum parâmetro vê o próprio resultado.</p>
  {svg_months(wf4["months"])}
  {table(["Mês testado", "Configuração escolhida antes do mês", "Trades", "PnL do mês"], wf_rows)}
  <p>Total: <span class="{cls(wf4["total_pnl"])}">${usd(wf4["total_pnl"])}</span> em
  {len(wf4["months"])} meses, mediana de ${usd(wf4["median_pnl"])}. Os meses negativos foram
  {", ".join(f'{month_label(m["month"])} (${usd(m["pnl"])})' for m in wf4["months"] if m["pnl"] < 0)}:
  um tombo concentrado em jul/26 e dois meses apenas levemente negativos. O melhor foi
  {month_label(max(wf4["months"], key=lambda m: m["pnl"])["month"])}, com
  <span class="pos">${usd(max(m["pnl"] for m in wf4["months"]))}</span>.</p>
</section>

<section class="card">
  <h2>Persistência mês a mês — configuração recomendada (4h)</h2>
  <p class="sub">Aqui cada mês é simulado sozinho, mas a escolha da configuração usou todos os meses —
  por isso este gráfico é <strong>otimista</strong> e serve para descrever o comportamento, não como prova.</p>
  {svg_months(h4c["months"])}
  <p>{h4c["positive_months"]} de {len(h4c["months"])} meses positivos (p ≈ {num(p_rec, 3)}), mas a configuração foi
  escolhida entre 128 justamente por esse critério — o p-valor não corrige o multiple testing.</p>
</section>

<section class="card">
  <h2>Top 10 da grade por persistência (4h)</h2>
  {table(["Configuração", "Meses +", "PnL somado", "Mediana", "Pior mês", "1º / 2º semestre IS", "Trades IS"], grid_rows)}
  <p class="sub">Quase todas usam <code>ema200</code> e <code>long_short</code>: o filtro de tendência de 200 barras
  e o lado vendido fizeram diferença no período, que teve mediana de buy &amp; hold de {pct(h4["median_buy_hold_pct"])}.</p>
</section>

<section class="card">
  <h2>Alavancagem: mesma estratégia, exposições diferentes (OOS 4h)</h2>
  {table(["Cenário", "Margem", "PnL", "Retorno", "Drawdown", "Trades", "Acerto", "Média/trade"], lev_rows)}
  <p class="sub">Observe que 10x fixo não é simplesmente “2x melhor que 5x”: com stop obrigatoriamente antes da
  liquidação, alavancagens altas descartam entradas e mudam a amostra. A alavancagem pelo stop é a que mantém
  a perda por stop sob controle e, aqui, a que produziu o melhor retorno ajustado ao risco.</p>
</section>

<section class="card">
  <h2>Onde o dinheiro foi feito e perdido (por par, OOS 4h)</h2>
  <p class="sub">{win_pairs} de {len(bench)} pares fecharam positivos. Melhor: {html.escape(best_pair["symbol"].replace("-USDT-SWAP",""))}
  com ${usd(best_pair["pnl"], 2)}; pior: {html.escape(worst_pair["symbol"].replace("-USDT-SWAP",""))}
  com ${usd(worst_pair["pnl"], 2)}. Buy &amp; hold mediano no mesmo período: {pct(h4["median_buy_hold_pct"])}
  ({num(h4["buy_hold_positive_pct"])}% dos pares positivos).</p>
  {table(["Par", "Trades", "PnL", "Acerto", "PF", "Alav. média", "Melhor trade", "Pior trade"], per_rows)}
</section>

<section class="card">
  <h2>Melhores e piores operações (OOS 4h)</h2>
  {table(["Par", "Lado", "Entrada", "Alav.", "Notional", "PnL", "Retorno/margem", "Saída por"], trade_rows)}
</section>

<section class="card warn">
  <h2>O que este estudo NÃO prova</h2>
  <ul>
    <li><strong>Significância:</strong> {wf4["positive_months"]}/{len(wf4["months"])} meses positivos dá p ≈ {num(p_wf, 2)}.
    É sugestivo, não conclusivo.</li>
    <li><strong>Período curto:</strong> um ano de candles, {h4["window"]["oos_bars"]} barras de 4h no teste.
    Um único regime de mercado domina a amostra.</li>
    <li><strong>Funding fora do modelo:</strong> perpétuos cobram a cada 8h; posições de vários dias podem pagar
    ou receber, e isso não está aqui.</li>
    <li><strong>Custos simplificados:</strong> 0,05% taker + 0,02% slippage por ponta, sem impacto nem rejeições.</li>
    <li><strong>Seleção:</strong> a configuração “recomendada” foi escolhida com todos os meses na tela. O walk-forward
    e o corte 70/30 são as leituras válidas; a recomendada é a candidata ao paper.</li>
    <li><strong>Liquidação:</strong> modelada só para gaps que atravessam o preço de liquidação, com perda limitada à margem.</li>
    <li><strong>Sem correlação explícita:</strong> 5 posições em cripto tendem a cair juntas; o drawdown real pode ser
    pior que o medido em barras isoladas.</li>
  </ul>
</section>

<section class="card ok">
  <h2>Recomendação prática</h2>
  <ol>
    <li><strong>Usar apenas o 4h.</strong> O 1h perde em todos os cortes por custo de giro; não há ajuste de
    parâmetro que conserte isso.</li>
    <li><strong>Candidata para paper:</strong> <code>{html.escape(h4c["name"])}</code> — mas com sizing conservador:
    $10 de margem, 5 vagas, kill-switch ativo.</li>
    <li><strong>Não aumentar alavancagem para recuperar perdas.</strong> O desenho é: stop antes da liquidação,
    perda por stop ≈ metade da margem.</li>
    <li><strong>Validar 4 a 8 semanas em paper</strong> e comparar mês a mês com esta tabela de walk-forward.
    Se o mês real sair fora da faixa ${usd(wf4["worst_pnl"])} a ${usd(max(m["pnl"] for m in wf4["months"]))}, parar.</li>
    <li><strong>Próximo teste com valor:</strong> incluir funding e walk-forward rolante de 3 meses de treino,
    além de um filtro de correlação entre posições simultâneas.</li>
  </ol>
</section>

<div class="footer">
  Gerado por <code>quant-cli leveraged</code> a partir de candles públicos da OKX (1 ano; 1h e 4h agregado de 1h).
  {len(h4["symbols"])} pares. Dados reproduzíveis em <code>docs/qa/leveraged-4h.json</code> e
  <code>docs/qa/leveraged-1h.json</code>. Nenhuma ordem real foi criada e nada foi enviado a corretoras.
</div>
</div>
</body>
</html>
"""


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--h1", required=True)
    ap.add_argument("--h4", required=True)
    ap.add_argument("--out", required=True)
    args = ap.parse_args()
    with open(args.h1) as f:
        h1 = json.load(f)
    with open(args.h4) as f:
        h4 = json.load(f)
    generated = dt.datetime.now(dt.timezone.utc).strftime("%d/%m/%Y %H:%M UTC")
    page = build(h1, h4, generated)
    with open(args.out, "w") as f:
        f.write(page)
    print(f"wrote {args.out} ({len(page)} bytes)")


if __name__ == "__main__":
    main()
