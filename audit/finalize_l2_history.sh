#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
workspace=audit/l2/work
trap 'code=$?; printf "%s\n" "$code" >"$workspace/finalize-exit-code"' EXIT
exec 9<"$workspace/runner.lock"
flock -s 9
test "$(cat "$workspace/exit-code")" = 0
python3 audit/l2_finalize.py
sha256sum -c --quiet audit/l2/CHECKPOINTS.sha256
python3 - <<'PY'
from pathlib import Path
import json

report = json.loads(Path("audit/l2/coverage-final.json").read_text())
summary = (
    f"A conferência final validou {report['verified_archives']}/{report['expected_archives']} arquivos. "
    f"Foram {report['counts']['quotes_30s']} cotações de 30 segundos e "
    f"{report['counts']['quotes_5m']} pontos usados na grade de cinco minutos. "
    f"O estudo estrito encontrou {report['verified_executable_points']} pontos com cadastro integral "
    f"e {sum(report['holdout_trades'])} trades na validação nominal e sob estresse."
)
derived = report.get("derived")
if derived:
    summary += (
        f" O cadastro derivado do livro liberou {derived['points']} pontos e "
        f"{sum(r['Trades'] for r in derived['holdout'])} trades no holdout, sem aprovação "
        f"(fator de lucro {derived['holdout'][0]['PF']:.3f} nominal e {derived['holdout'][1]['PF']:.3f} no estresse)."
    )
status = Path("STATUS.md")
entry = "- " + summary + " Evidência em `audit/l2/RELATORIO-FINAL.md`."
prior = status.read_text()
if entry not in prior:
    temp = status.with_suffix(".md.l2-part")
    temp.write_text(prior.rstrip() + "\n" + entry + "\n")
    temp.replace(status)
gates = Path("GATES.md")
prior = gates.read_text()
old = "- [ ] L2B: Coleta dos 945 dias/ativos processada e replays estritos consolidados\n  EVIDENCE: execução iniciada, com checkpoints por ativo e dia em audit/l2/observed."
new = "- [x] L2B: Coleta dos 945 dias/ativos processada e replays estritos consolidados\n  EVIDENCE: " + summary
if old in prior:
    temp = gates.with_suffix(".md.l2-part")
    temp.write_text(prior.replace(old, new, 1))
    temp.replace(gates)
PY
