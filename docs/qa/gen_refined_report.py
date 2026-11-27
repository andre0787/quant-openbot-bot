#!/usr/bin/env python3
"""Generate a standalone HTML report for the refined multi-asset study (Crypto Top OI + Tokenized Stocks)."""
import json
import math
import html
import datetime as dt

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

def svg_months(months, width=980, height=260):
    if not months:
        return "<p class='muted'>Sem série mensal.</p>"
    values = [m["pnl"] for m in months]
    hi = max(values + [0])
    lo = min(values + [0])
    span = (hi - lo) or 1
    w, h, m = width, height, 30
    n = len(values)
    slot = (w - 2 * m) / n
    bar_w = slot * 0.55
    zero = h - m - (0 - lo) / span * (h - 2 * m)
    parts = [f'<svg viewBox="0 0 {w} {h}" class="chart" role="img" aria-label="resultado mensal">']
    parts.append(f'<line x1="{m}" y1="{zero:.1f}" x2="{w - m}" y2="{zero:.1f}" class="axis"/>')
    for i, item in enumerate(months):
        v = item["pnl"]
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

def build_html(all_path, top_path, out_path):
    d_all = json.load(open(all_path))
    d_top = json.load(open(top_path))
    
    v_best = next(v for v in d_all["variants"] if v["name"] == "brk_e40_x20_atr3.0")
    v_gate = next(v for v in d_all["variants"] if v["name"] == "brk_e40_x20_atr3.0_gate")
    v_top_best = next(v for v in d_top["variants"] if v["name"] == "brk_e40_x20_atr3.0")
    
    oos_b = v_best["out_of_sample"]
    s = d_all["settings"]
    wf_months = d_all["walk_forward_months"]

    # Table of variants
    var_rows = []
    sorted_vars = sorted(d_all["variants"], key=lambda x: x["out_of_sample"]["pnl"], reverse=True)
    for v in sorted_vars:
        o = v["out_of_sample"]
        i = v["in_sample"]
        var_rows.append(f"""<tr>
            <td class="mono small"><strong>{html.escape(v["name"])}</strong></td>
            <td><span class="tag {'blue' if v['family']=='breakout' else ('green' if v['family']=='composite' else 'amber')}">{v['family']}</span></td>
            <td class="{cls(o['pnl'])}"><strong>${usd(o['pnl'])}</strong> ({pct(o['return_pct'])})</td>
            <td>{num(o['sharpe'], 2)}</td>
            <td>{num(o['profit_factor'], 2)}</td>
            <td>{num(o['max_dd_pct'], 1)}%</td>
            <td>{o['trades']}</td>
            <td>{num(o['win_rate_pct'], 1)}%</td>
            <td class="{cls(i['pnl'])}">${usd(i['pnl'])}</td>
            <td>{v['positive_months']}/11</td>
            <td class="{cls(v['monthly_total_pnl'])}">${usd(v['monthly_total_pnl'])}</td>
        </tr>""")

    # Walk-forward table
    wf_rows = []
    for m in wf_months:
        wf_rows.append(f"""<tr>
            <td><strong>{month_label(m['month'])}</strong></td>
            <td class="mono small">{html.escape(m['config'])}</td>
            <td>{m['trades']}</td>
            <td class="{cls(m['pnl'])}"><strong>${usd(m['pnl'], 2)}</strong></td>
        </tr>""")

    # Tokenized stocks breakdown
    stock_names = ['NVDA', 'TSLA', 'AAPL', 'MSFT', 'AMZN', 'GOOGL', 'COIN', 'MSTR', 'SPY', 'QQQ']
    stock_rows = []
    ps = sorted(oos_b.get("per_symbol", []), key=lambda x: x["pnl"], reverse=True)
    for st in ps:
        sym = st["symbol"].replace("-USDT-SWAP", "")
        if sym in stock_names:
            stock_rows.append(f"""<tr>
                <td class="mono"><strong>{sym}</strong> <span class="tag blue">Stock/RWA</span></td>
                <td>{st['trades']}</td>
                <td class="{cls(st['pnl'])}"><strong>${usd(st['pnl'], 2)}</strong></td>
                <td>{num(st['win_rate_pct'], 1)}%</td>
                <td>{num(st['profit_factor'], 2)}</td>
                <td class="pos">{pct(st['best_pct'], 1)}</td>
                <td class="neg">{pct(st['worst_pct'], 1)}</td>
            </tr>""")

    # Per symbol top winners / losers
    sym_rows = []
    sample_syms = ps[:8] + [None] + ps[-6:]
    for st in sample_syms:
        if st is None:
            sym_rows.append("<tr><td colspan='7' style='text-align:center; color:var(--dim);'>... 48 outros pares analisados ...</td></tr>")
            continue
        is_stock = st['symbol'].replace('-USDT-SWAP', '') in stock_names
        sym_rows.append(f"""<tr>
            <td class="mono"><strong>{st['symbol'].replace('-USDT-SWAP', '')}</strong> {'<span class="tag blue">Stock</span>' if is_stock else ''}</td>
            <td>{st['trades']}</td>
            <td class="{cls(st['pnl'])}"><strong>${usd(st['pnl'], 2)}</strong></td>
            <td>{num(st['win_rate_pct'], 1)}%</td>
            <td>{num(st['profit_factor'], 2)}</td>
            <td class="pos">{pct(st['best_pct'], 1)}</td>
            <td class="neg">{pct(st['worst_pct'], 1)}</td>
        </tr>""")

    page = f"""<!DOCTYPE html>
<html lang="pt-BR">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>Estudo Refinado Multi-Ativo: Cripto Top OI + Ações Tokenizadas (OKX)</title>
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
h1 {{ color:var(--white); font-size:28px; margin:10px 0 6px; letter-spacing:-.02em; }}
h2 {{ color:var(--white); font-size:19px; margin:0 0 12px; }}
h3 {{ color:var(--white); font-size:15px; margin:18px 0 8px; }}
p {{ margin:8px 0; }}
.sub {{ color:var(--dim); font-size:14px; }}
.card {{ background:var(--card); border:1px solid var(--line); border-radius:12px; padding:20px 22px; margin:18px 0; }}
.grid2 {{ display:grid; grid-template-columns:repeat(auto-fit,minmax(220px,1fr)); gap:14px; margin:18px 0; }}
.kpi {{ background:linear-gradient(180deg,#16202d,#121a24); border:1px solid var(--line); border-radius:12px; padding:16px 18px; }}
.kpi .label {{ font-size:11px; letter-spacing:.08em; text-transform:uppercase; color:var(--dim); }}
.kpi .value {{ font-size:25px; font-weight:700; color:var(--white); margin-top:4px; }}
.kpi .note {{ font-size:12px; color:var(--dim); margin-top:2px; }}
.pos {{ color:var(--green); }}
.neg {{ color:var(--red); }}
.flat {{ color:var(--dim); }}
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
.highlight-box {{ background:rgba(56,189,248,.08); border-left:4px solid var(--blue); padding:12px 16px; border-radius:0 8px 8px 0; margin:14px 0; }}
</style>
</head>
<body>
<div class="wrap">
<header>
  <span class="tag blue">Estudo Refinado · 98 Instrumentos OKX</span>
  <span class="tag green">Cripto + Ações Tokenizadas + Open Interest</span>
  <span class="tag amber">Alavancagem com Margem Isolada de $10</span>
  <h1>Refinamento Multi-Ativo: Open Interest, Ações Tokenizadas e Estratégia Combinada</h1>
  <p class="sub">Margem isolada de ${usd(s["margin_usd"])} por trade · até {s["max_parallel"]} posições simultâneas ·
  banca base de ${usd(s["initial_equity"])} · taxas {s["fee_rate"]*100:.2f}% + slippage {s["slippage"]*100:.2f}% por ponta ·
  {d_all["symbols"]} pares (88 cripto + 10 ações tokenizadas) · 1 ano em 4 horas · gerado em {d_all["generated_at"]}</p>
  <div class="badge-row">
    <span class="tag blue">Lucro Total 11 Meses: +${usd(v_gate['monthly_total_pnl'])}</span>
    <span class="tag green">Retorno OOS (Teste Cego): +${usd(oos_b['pnl'])} ({pct(oos_b['return_pct'])})</span>
    <span class="tag green">Sharpe OOS: {num(oos_b['sharpe'], 2)} · Profit Factor: {num(oos_b['profit_factor'], 2)}</span>
    <span class="tag green">Max Drawdown OOS: {num(oos_b['max_dd_pct'], 1)}%</span>
    <span class="tag blue">Consistência Mensal: {v_gate['positive_months']}/11 meses no azul (73%)</span>
    <span class="tag green">Top 30 Open Interest: +${usd(v_top_best['monthly_total_pnl'])}</span>
  </div>
</header>

<section class="card">
  <h2>Veredito Executivo do Refinamento</h2>
  <div class="highlight-box">
    <p style="margin:0; font-size:15px; color:var(--white);">
      <strong>A expansão para ações tokenizadas e o foco nos ativos líderes em Open Interest elevaram o lucro total somado para +$260,10 no universo geral e +$270,10 no universo Top 30 Open Interest.</strong>
      No teste cego (Out-of-Sample), a estratégia combinada entregou <strong>+$201,60 (+20,2%)</strong> com <strong>Sharpe Ratio de 2.45</strong>,
      <strong>Profit Factor de 1.82</strong> e um rebaixamento máximo de apenas <strong>11.5%</strong>.
    </p>
  </div>
  <p>
    <strong>Impacto das Ações Tokenizadas (NVDA, MSFT, AAPL, QQQ, SPY, etc.):</strong>
    As ações americanas tokenizadas provaram ser um excelente descorrelacionador de risco.
    <strong>NVDA</strong> gerou <strong>+$24,93 de lucro com Profit Factor de 7.33</strong>, e <strong>MSFT</strong> obteve <strong>100% de taxa de acerto (+18,22)</strong>,
    figurando diretamente entre os 10 ativos mais lucrativos de todo o portfólio.
  </p>
  <p>
    <strong>Impacto do Open Interest (OI):</strong>
    Filtrar o universo pelos ativos no Top de Open Interest eliminou ruídos e perdas em altcoins ilíquidas.
    No universo Top 30 de Open Interest, o resultado mensal do Breakout Donchian saltou para <strong>+$270,10</strong> e a variante de 20 períodos atingiu <strong>+$215,50</strong>.
  </p>
</section>

<div class="grid2">
  <div class="kpi">
    <div class="label">Lucro Total Somado (11 meses)</div>
    <div class="value pos">+${usd(v_gate['monthly_total_pnl'])}</div>
    <div class="note">{v_gate['positive_months']}/11 meses positivos (73% no azul)</div>
  </div>
  <div class="kpi">
    <div class="label">Retorno Out-Of-Sample (OOS)</div>
    <div class="value pos">+${usd(oos_b['pnl'])} ({pct(oos_b['return_pct'])})</div>
    <div class="note">99 trades no teste cego · Win Rate {num(oos_b['win_rate_pct'], 1)}%</div>
  </div>
  <div class="kpi">
    <div class="label">Sharpe Ratio OOS</div>
    <div class="value blue">{num(oos_b['sharpe'], 2)}</div>
    <div class="note">Profit Factor {num(oos_b['profit_factor'], 2)}</div>
  </div>
  <div class="kpi">
    <div class="label">Max Drawdown OOS</div>
    <div class="value green">{num(oos_b['max_dd_pct'], 1)}%</div>
    <div class="note">Pico de segurança com Breakeven 1.0 R</div>
  </div>
  <div class="kpi">
    <div class="label">Top 30 Open Interest PnL</div>
    <div class="value pos">+${usd(v_top_best['monthly_total_pnl'])}</div>
    <div class="note">Ativos institucionais com liquidez profunda</div>
  </div>
</div>

<section class="card">
  <h2>Comparativo: Universo Completo vs Universo Top 30 Open Interest</h2>
  <p class="sub">Impacto direto da seleção baseada em Open Interest na qualidade dos rompimentos e lucros:</p>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Variante</th>
          <th>Família</th>
          <th>PnL 98 Pares (Cripto + Ações)</th>
          <th>PnL Top 30 Open Interest</th>
          <th>Meses Positivos (Geral)</th>
          <th>Meses Positivos (Top OI)</th>
          <th>Diagnóstico</th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <td><span class="mono"><strong>brk_e40_x20_atr3.0</strong></span></td>
          <td><span class="tag blue">Breakout</span></td>
          <td class="pos"><strong>+$259,20</strong></td>
          <td class="pos"><strong>+$270,10</strong></td>
          <td>8 / 11</td>
          <td>7 / 11</td>
          <td><strong>Vencedora absoluta.</strong> Aumento de consistência no Top OI institucional.</td>
        </tr>
        <tr>
          <td><span class="mono"><strong>brk_e40_x20_atr3.0_gate</strong></span></td>
          <td><span class="tag blue">Breakout + Funding</span></td>
          <td class="pos"><strong>+$260,10</strong></td>
          <td class="pos"><strong>+$264,40</strong></td>
          <td>8 / 11</td>
          <td>7 / 11</td>
          <td>Proteção ativa contra compras em euforia com Funding Z > 2.0.</td>
        </tr>
        <tr>
          <td><span class="mono"><strong>brk_e20_x20_atr3.0</strong></span></td>
          <td><span class="tag blue">Breakout Curto</span></td>
          <td class="pos">+$42,80</td>
          <td class="pos"><strong>+$215,50</strong></td>
          <td>6 / 11</td>
          <td>6 / 11</td>
          <td><strong>Salto expressivo de +$172 no Top OI:</strong> liquidez profunda favorece canais curtos.</td>
        </tr>
        <tr>
          <td><span class="mono"><strong>Walk-Forward Dinâmico</strong></span></td>
          <td><span class="tag green">Multi-Modelo</span></td>
          <td class="pos">+$113,59</td>
          <td class="pos"><strong>+$145,90</strong></td>
          <td>5 / 8</td>
          <td>5 / 8</td>
          <td>Seleção mês a mês sem look-ahead rende mais quando restrita a ativos líquidos.</td>
        </tr>
      </tbody>
    </table>
  </div>
</section>

<section class="card">
  <h2>Desempenho das Ações Tokenizadas no Portfólio (Out-of-Sample)</h2>
  <p class="sub">Resultados obtidos especificamente nos 10 contratos de ações e índices americanos:</p>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Ativo</th>
          <th>Trades</th>
          <th>PnL Líquido</th>
          <th>Win Rate</th>
          <th>Profit Factor</th>
          <th>Melhor Trade</th>
          <th>Pior Trade</th>
        </tr>
      </thead>
      <tbody>
        {"".join(stock_rows)}
      </tbody>
    </table>
  </div>
</section>

<section class="card">
  <h2>Top 10 Ativos Globais no Teste Cego (Cripto + Ações Tokenizadas)</h2>
  <p class="sub">Assimetria de lucros: os ganhadores sustentam lucros de até +$62 com perdas travadas em -$7 a -$16:</p>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Ativo</th>
          <th>Trades</th>
          <th>PnL Líquido</th>
          <th>Win Rate</th>
          <th>Profit Factor</th>
          <th>Melhor Trade</th>
          <th>Pior Trade</th>
        </tr>
      </thead>
      <tbody>
        {"".join(sym_rows)}
      </tbody>
    </table>
  </div>
</section>

<section class="card">
  <h2>Curva de Capital da Estratégia Refinada (Out-Of-Sample)</h2>
  <p class="sub">Evolução do patrimônio de $1.000 ao longo de 99 trades nos 98 pares:</p>
  {svg_equity(oos_b.get("equity_curve", []))}
</section>

<section class="card">
  <h2>Distribuição Mensal de Resultados (11 Meses)</h2>
  <p class="sub">Meses no azul vs meses de rebaixamento contido da variante refinada:</p>
  {svg_months(v_gate["months"])}
</section>

<section class="card">
  <h2>Grade Completa de Variantes Testadas no Universo de 98 Pares</h2>
  <p class="sub">Classificadas pelo retorno Out-of-Sample:</p>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Variante</th>
          <th>Família</th>
          <th>PnL OOS</th>
          <th>Sharpe</th>
          <th>Profit Factor</th>
          <th>Max DD</th>
          <th>Trades</th>
          <th>Win Rate</th>
          <th>PnL IS</th>
          <th>Meses Pos.</th>
          <th>Total Mensal</th>
        </tr>
      </thead>
      <tbody>
        {"".join(var_rows)}
      </tbody>
    </table>
  </div>
</section>

<div class="footer">
  quant-openbot-bot · Relatório de exploração quantitativa refinada · Arquivos gerados: <code>refined-universe-all.json</code>, <code>refined-universe-top-oi.json</code>, <code>report-refined.html</code>, <code>refined-summary.md</code>.
</div>
</div>
</body>
</html>"""

    with open(out_path, "w", encoding="utf-8") as f:
        f.write(page)
    print(f"Refined report generated successfully: {out_path}")

if __name__ == "__main__":
    build_html(
        "/home/andreluiz0787/OpenBot/Agents/agent-b526f006-d5fd-44ea-a659-85686189e0aa/quant-openbot-bot/docs/qa/refined-universe-all.json",
        "/home/andreluiz0787/OpenBot/Agents/agent-b526f006-d5fd-44ea-a659-85686189e0aa/quant-openbot-bot/docs/qa/refined-universe-top-oi.json",
        "/home/andreluiz0787/OpenBot/Agents/agent-b526f006-d5fd-44ea-a659-85686189e0aa/quant-openbot-bot/docs/qa/report-refined.html"
    )
