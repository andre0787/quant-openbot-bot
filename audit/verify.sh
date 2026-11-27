#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
scope=${1:?specify baseline, regressions, risk, accounting, study, topology, delivery, l2-pilot or suite}
case "$scope" in
  baseline|regressions)
    scratch=$(mktemp -d)
    trap 'rm -rf -- "$scratch"' EXIT
    if [[ "$scope" == baseline ]]; then
      git archive 35e4d8d16c47fbb2175c1b303e80fa3c098bfe00 | tar -xf - -C "$scratch"
      (cd "$scratch" && go build -o "$scratch/quant-cli" ./cmd/quant-cli)
      QUANT_REPLAY_DIR="$scratch" QUANT_REPLAY_BIN="$scratch/quant-cli" python3 audit/replay_baseline.py
    else
      go build -o "$scratch/quant-cli" ./cmd/quant-cli
      QUANT_REPLAY_BIN="$scratch/quant-cli" python3 audit/replay_corrected.py
    fi
    ;;
  delivery)
    scratch=$(mktemp -d)
    trap 'rm -rf -- "$scratch"' EXIT
    go build -o "$scratch/quant-cli" ./cmd/quant-cli
    PYTHONDONTWRITEBYTECODE=1 QUANT_REPLAY_BIN="$scratch/quant-cli" python3 audit/replay_review.py
    ;;
  risk)
    go test -race ./internal/papertrader ./internal/monitor
    ;;
  accounting)
    go test -race -run 'Test(Migration|Outbox|Funding|DashboardReadsPaperHistory)' ./internal/papertrader ./internal/web
    ;;
  study)
    scratch=$(mktemp -d)
    trap 'rm -rf -- "$scratch"' EXIT
    sha256sum -c audit/DATA.sha256
    go run ./cmd/paperstudy audit/study.json audit/data audit/protection audit/marks audit/spreads_before_dev.json.gz       | gzip -n >"$scratch/results.json.gz"
    cmp audit/final-results.json.gz "$scratch/results.json.gz"
    ;;
  topology)
    scratch=$(mktemp -d)
    trap 'rm -rf -- "$scratch"' EXIT
    sha256sum -c --quiet audit/DATA.sha256
    go run ./cmd/paperstudy compare audit/study.json audit/data audit/protection audit/marks audit/spreads_before_dev.json.gz \
      | gzip -n >"$scratch/topology.json.gz"
    cmp audit/topology-results.json.gz "$scratch/topology.json.gz"
    ;;
  l2-pilot)
    scratch=$(mktemp -d)
    trap 'rm -rf -- "$scratch"' EXIT
    go test -race ./cmd/l2quote ./cmd/paperstudy
    go run ./cmd/paperstudy observed audit/study.json audit/data audit/l2/pilot-ready audit/marks \
      audit/spreads_before_dev.json.gz audit/l2/dated-specs.json | gzip -n >"$scratch/strict.json.gz"
    cmp audit/l2/strict-pilot.json.gz "$scratch/strict.json.gz"
    go run ./cmd/paperstudy compare-observed audit/study.json audit/data audit/l2/pilot-ready audit/marks \
      audit/spreads_before_dev.json.gz audit/l2/dated-specs.json | gzip -n >"$scratch/topology.json.gz"
    cmp audit/l2/strict-topology-pilot.json.gz "$scratch/topology.json.gz"
    ;;
  suite)
    go test -race ./...
    ;;
  *) exit 2 ;;
esac
printf 'VERIFIED %s\n' "$scope"
