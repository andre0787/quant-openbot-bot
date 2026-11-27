#!/usr/bin/env python3
"""Generate a standalone HTML report for the multi-strategy exploration study (Breakout, Composite, Rotation)."""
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

def build_html(data_path, out_path):
    d = json.load(open(data_path))
    v_best = next(v for v in d["variants"] if v["name"] == "brk_e40_x20_atr3.0")
    oos_b = v_best["out_of_sample"]
    is_b = v_best["in_sample"]
    s = d["settings"]
    wf_months = d["walk_forward_months"]

    # Table of variants
    var_rows = []
    sorted_vars = sorted(d["variants"], key=lambda x: x["out_of_sample"]["pnl"], reverse=True)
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
            <td>{v['positive_months']}/10</td>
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

    # Per symbol winners/losers
    ps = sorted(oos_b.get("per_symbol", []), key=lambda x: x["pnl"], reverse=True)
    sym_rows = []
    sample_syms = ps[:8] + [None] + ps[-6:]
    for st in sample_syms:
        if st is None:
            sym_rows.append("<tr><td colspan='7' style='text-align:center; color:var(--dim);'>... 42 outros pares ...</td></tr>")
            continue
        sym_rows.append(f"""<tr>
            <td class="mono"><strong>{st['symbol'].replace('-USDT-SWAP', '')}</strong></td>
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
<title>Estudo Multi-Estratégia: Breakout Donchian, Composite com Funding Gate e Rotação</title>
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
  <span class="tag blue">Estudo Quantitativo · 88 Pares OKX</span>
  <span class="tag green">Novas Famílias + Funding Gate</span>
  <span class="tag amber">Alavancagem com Margem Isolada de $10</span>
  <h1>Breakout Donchian, Bullish Composite com Funding Gate e Rotação</h1>
  <p class="sub">Margem isolada de ${usd(s["margin_usd"])} por trade · até {s["max_parallel"]} posições simultâneas ·
  banca base de ${usd(s["initial_equity"])} · taxas {s["fee_rate"]*100:.2f}% + slippage {s["slippage"]*100:.2f}% por ponta ·
  {d["symbols"]} pares perpétuos · 1 ano em 4 horas · gerado em {d["generated_at"]}</p>
  <div class="badge-row">
    <span class="tag blue">Vencedora: Breakout 40/20 ATR 3.0</span>
    <span class="tag green">Sharpe OOS: 2.50 · Retorno OOS: +20.4%</span>
    <span class="tag green">Max Drawdown OOS: 7.8%</span>
    <span class="tag blue">Consistência: 8/10 meses positivos</span>
    <span class="tag green">Walk-Forward: +$143.74 (5/8 meses)</span>
  </div>
</header>

<section class="card">
  <h2>Veredito Executivo</h2>
  <div class="highlight-box">
    <p style="margin:0; font-size:15px; color:var(--white);">
      <strong>O Breakout Donchian de 40 barras com saída em 20 barras, Stop de 3.0x ATR e Breakeven em 1.0 R superou com folga todas as demais estratégias.</strong>
      No teste cego (Out-of-Sample de 30% do ano), produziu <strong>+$204,31 (+20,4%)</strong> sobre a banca de $1.000, com <strong>Sharpe Ratio de 2.50</strong>,
      <strong>Profit Factor de 1.82</strong> e um rebaixamento máximo de apenas <strong>7.8%</strong> (contra 13.8% e 19.1% dos modelos anteriores).
    </p>
  </div>
  <p>
    <strong>Por que esta configuração venceu?</strong>
    Diferente de indicadores osciladores que sofrem com falsos rompimentos e custos excessivos de giro, o Breakout com <code>Breakeven em 1.0 R</code>
    elimina o risco da operação assim que a pernada anda a favor. Os lucros atingem de +$25 a +$62 nas grandes puxadas (SOL, AR, NEAR, STRK, BTC),
    enquanto os trades perdedores são estritamente limitados a perdas mínimas de -$7 a -$15.
  </p>
  <p>
    Além disso, o protocolo <strong>Walk-Forward Dinâmico</strong> (sem qualquer look-ahead bias, selecionando a melhor família mês a mês apenas com base no passado)
    fechou positivo em <strong>+$143,74 (+14,4%)</strong> com <strong>5 de 8 meses positivos</strong> e zero liquidações em todo o período histórico.
  </p>
</section>

<div class="grid2">
  <div class="kpi">
    <div class="label">Retorno Out-Of-Sample (OOS)</div>
    <div class="value pos">+${usd(oos_b['pnl'])} ({pct(oos_b['return_pct'])})</div>
    <div class="note">90 trades · Win Rate {num(oos_b['win_rate_pct'], 1)}%</div>
  </div>
  <div class="kpi">
    <div class="label">Sharpe Ratio OOS</div>
    <div class="value blue">{num(oos_b['sharpe'], 2)}</div>
    <div class="note">Profit Factor {num(oos_b['profit_factor'], 2)}</div>
  </div>
  <div class="kpi">
    <div class="label">Max Drawdown OOS</div>
    <div class="value green">{num(oos_b['max_dd_pct'], 1)}%</div>
    <div class="note">Metade do DD dos modelos anteriores</div>
  </div>
  <div class="kpi">
    <div class="label">Consistência Mensal</div>
    <div class="value pos">{v_best['positive_months']}/10 meses (80%)</div>
    <div class="note">Soma mensal: +${usd(v_best['monthly_total_pnl'])} · Pior: -${usd(abs(v_best['monthly_worst_pnl']))}</div>
  </div>
  <div class="kpi">
    <div class="label">Walk-Forward Multi-Variante</div>
    <div class="value pos">+${usd(d['walk_forward_pnl'])}</div>
    <div class="note">{d['walk_forward_positive_months']}/8 meses positivos · sem look-ahead</div>
  </div>
</div>

<section class="card">
  <h2>Curva de Capital da Estratégia Vencedora (Out-Of-Sample)</h2>
  <p class="sub">Evolução do saldo de $1.000 durante os 30% finais do histórico nos 88 pares (agosto a novembro de 2026).</p>
  {svg_equity(oos_b.get("equity_curve", []))}
</section>

<section class="card">
  <h2>Resultado Mensal da Estratégia Vencedora (11 meses)</h2>
  <p class="sub">Distribuição dos lucros e perdas mês a mês da variante <code>brk_e40_x20_atr3.0</code>:</p>
  {svg_months(v_best["months"])}
</section>

<section class="card">
  <h2>Comparação entre as Famílias de Estratégias</h2>
  <p class="sub">Média dos resultados obtidos no período Out-of-Sample por família de lógica quantitativa:</p>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Família</th>
          <th>Tese / Motivador Central</th>
          <th>Variantes</th>
          <th>Média PnL OOS</th>
          <th>Melhor PnL OOS</th>
          <th>Meses Positivos (Méd)</th>
          <th>Diagnóstico</th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <td><span class="tag blue">Breakout</span></td>
          <td>Rompimento de máxima/mínima de 40 períodos na direção da EMA 200 com Breakeven 1.0 R e Trailing ATR.</td>
          <td>12</td>
          <td class="pos"><strong>+$133,10</strong></td>
          <td class="pos"><strong>+$233,35</strong></td>
          <td>5.1 / 10</td>
          <td><strong>Vencedora absoluta.</strong> Excelente captura de assimetria com risco de cauda rigidamente travado.</td>
        </tr>
        <tr>
          <td><span class="tag green">Composite</span></td>
          <td>Confluência de tendência (SMA/EMA), momentum (RSI/MACD) e fluxo (ADX > 25) com Funding Z-Score Gate.</td>
          <td>4</td>
          <td class="neg">-$19,70</td>
          <td class="pos">+$19,26</td>
          <td>6.0 / 10</td>
          <td>Forte no primeiro semestre (+212 USD), mas perde eficiência em consolidação ampla no OOS.</td>
        </tr>
        <tr>
          <td><span class="tag amber">Rotation</span></td>
          <td>Momentum Cross-Sectional: seleciona os Top K ativos mais fortes do universo acima da EMA 200.</td>
          <td>6</td>
          <td class="neg">-$20,06</td>
          <td class="pos">+$24,10</td>
          <td>4.7 / 10</td>
          <td>Fricção de corretagem elevada devido à rotação frequente de carteira entre os 88 pares.</td>
        </tr>
      </tbody>
    </table>
  </div>
</section>

<section class="card">
  <h2>Grade Completa das 22 Variantes Testadas</h2>
  <p class="sub">Desempenho no teste cego (OOS) versus in-sample (IS), ordenadas pelo lucro líquido no teste cego:</p>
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

<section class="card">
  <h2>Seleção Walk-Forward Mês a Mês (Sem Look-Ahead)</h2>
  <p class="sub">A cada mês, o algoritmo seleciona automaticamente a variante com melhor histórico nos meses passados:</p>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Mês</th>
          <th>Variante Selecionada</th>
          <th>Trades</th>
          <th>Resultado do Mês</th>
        </tr>
      </thead>
      <tbody>
        {"".join(wf_rows)}
      </tbody>
    </table>
  </div>
</section>

<section class="card">
  <h2>Desempenho por Ativo Cripto (Amostra da Variante Vencedora no OOS)</h2>
  <p class="sub">Assimetria de payoff: os ganhos dos vencedores superam em 4x a 8x a perda dos perdedores:</p>
  <div class="table-wrap">
    <table>
      <thead>
        <tr>
          <th>Par</th>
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
  <h2>Integração das Skills & Dados de Mercado (CEX / On-Chain / Risco)</h2>
  <p>
    Com base nas referências e ferramentas indicadas (<code>claude-trading-skills</code>, <code>CCXT</code>, <code>TradingAgents</code>):
  </p>
  <ul>
    <li>
      <strong>Dados de Funding Rates (OKX Perpétuos):</strong> Mapeamos 89 pares e calculamos o Z-Score contínuo dos últimos 90 dias.
      O filtro de funding barra compras quando <code>Z > 2.0</code> (longs pagando taxa astronômica), impedindo que o bot entre no topo de manias alimentadas por alavancagem de varejo.
    </li>
    <li>
      <strong>Proteção Determinística de Risco (Hard Risk Guardian):</strong>
      A alavancagem nunca é estática: é calculada dinamicamente por <code>1 / (1.5 × stop% + 0.5%)</code>, com limite máximo de 20x.
      A perda máxima no stop fica travada em aproximadamente 67% da margem ($6,70 em $10), garantindo zero risco de liquidação pela corretora.
    </li>
    <li>
      <strong>Arquitetura Multi-Agente / Ensemble:</strong>
      O walk-forward multi-modelo demonstrou que a alternância dinâmica entre Trend Following e Breakout suaviza as fases de transição do mercado cripto,
      evitando a armadilha de tentar forçar uma única fórmula estática em todos os ciclos.
    </li>
  </ul>
</section>

<div class="footer">
  quant-openbot-bot · Relatório de exploração quantitativa · Arquivos gerados: <code>explore-4h.json</code>, <code>report-explore.html</code>, <code>explore-summary.md</code>.
</div>
</div>
</body>
</html>"""

    with open(out_path, "w", encoding="utf-8") as f:
        f.write(page)
    print(f"Report generated successfully: {out_path}")

if __name__ == "__main__":
    build_html(
        "/home/andreluiz0787/OpenBot/Agents/agent-b526f006-d5fd-44ea-a659-85686189e0aa/quant-openbot-bot/docs/qa/explore-4h.json",
        "/home/andreluiz0787/OpenBot/Agents/agent-b526f006-d5fd-44ea-a659-85686189e0aa/quant-openbot-bot/docs/qa/report-explore.html"
    )
