#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
workspace=audit/l2/work
mkdir -p "$workspace"
exec 9>"$workspace/runner.lock"
flock -n 9
date -u +'%FT%TZ' >"$workspace/started"
trap 'code=$?; printf "%s\n" "$code" >"$workspace/exit-code"; date -u +%FT%TZ >"$workspace/finished"' EXIT
go build -o "$workspace/l2quote" ./cmd/l2quote
go build -o "$workspace/paperstudy" ./cmd/paperstudy
sha256sum "$workspace/l2quote" "$workspace/paperstudy"
export PYTHONDONTWRITEBYTECODE=1
ingestion=0
python3 audit/l2_ingest.py --inventory audit/okx-l2-inventory.json --binary "$workspace/l2quote" \
  --output audit/l2/observed --scratch "$workspace" --start 2026-09-19 --end 2026-11-21 --workers 2 || ingestion=$?
"$workspace/paperstudy" observed audit/study.json audit/data audit/l2/observed audit/marks \
  audit/spreads_before_dev.json.gz audit/l2/dated-specs.json | gzip -n >audit/l2/strict-complete.json.gz.part
mv audit/l2/strict-complete.json.gz.part audit/l2/strict-complete.json.gz
"$workspace/paperstudy" compare-observed audit/study.json audit/data audit/l2/observed audit/marks \
  audit/spreads_before_dev.json.gz audit/l2/dated-specs.json | gzip -n >audit/l2/strict-topology-complete.json.gz.part
mv audit/l2/strict-topology-complete.json.gz.part audit/l2/strict-topology-complete.json.gz
python3 audit/l2_derive_specs.py
"$workspace/paperstudy" observed audit/study.json audit/data audit/l2/observed audit/marks \
  audit/spreads_before_dev.json.gz audit/l2/derived-specs.json | gzip -n >audit/l2/strict-derived.json.gz.part
mv audit/l2/strict-derived.json.gz.part audit/l2/strict-derived.json.gz
"$workspace/paperstudy" compare-observed audit/study.json audit/data audit/l2/observed audit/marks \
  audit/spreads_before_dev.json.gz audit/l2/derived-specs.json | gzip -n >audit/l2/strict-topology-derived.json.gz.part
mv audit/l2/strict-topology-derived.json.gz.part audit/l2/strict-topology-derived.json.gz
python3 audit/l2_derive_specs.py --lot-multiplier 2 --output audit/l2/derived-specs-lot2x.json \
  --report audit/l2/DERIVACAO-lot2x.md
"$workspace/paperstudy" observed audit/study.json audit/data audit/l2/observed audit/marks \
  audit/spreads_before_dev.json.gz audit/l2/derived-specs-lot2x.json | gzip -n >audit/l2/strict-derived-lot2x.json.gz.part
mv audit/l2/strict-derived-lot2x.json.gz.part audit/l2/strict-derived-lot2x.json.gz
sha256sum audit/l2/strict-complete.json.gz audit/l2/strict-topology-complete.json.gz \
  audit/l2/strict-derived.json.gz audit/l2/strict-topology-derived.json.gz audit/l2/strict-derived-lot2x.json.gz
exit "$ingestion"
