package main

import (
	"encoding/json"
	"os"
)

func compareTopologies(cfg config, timeline []point, inventory []coverage, observed bool) error {
	base := cfg.Cash
	cfg.Cash = 2 * base
	separate := func(historicalCap float64) []accountSpec {
		return []accountSpec{
			{Name: "15-ativos", Capital: base, HistoricalETHCeiling: historicalCap},
			{Name: "eth-filtrado", Capital: base, Symbols: []string{"ETH-USDT-SWAP"},
				Strategies: []string{"ETH Alavancado"}, HistoricalETHCeiling: historicalCap},
		}
	}
	models := []struct {
		name     string
		ceiling  float64
		accounts []accountSpec
	}{
		{"unificado 5x", 5, []accountSpec{{Name: "unificado", Capital: cfg.Cash}}},
		{"separados 5x", 5, separate(0)},
		{"separados teto histórico 20x", 0, separate(20)},
	}
	type scenario struct {
		Accounts []accountSpec
		ETHLimit float64
		Results  []result
	}
	entries := make([]scenario, 0, len(models))
	for _, model := range models {
		cap := model.ceiling
		if cap == 0 {
			cap = 20
		}
		entry := scenario{Accounts: model.accounts, ETHLimit: cap}
		for _, costs := range []int{1, 2} {
			r, err := replayAccounts(cfg, timeline, variant{Name: model.name, ETHCap: model.ceiling}, cfg.Selection, cfg.End, costs, model.accounts)
			if err != nil {
				return err
			}
			entry.Results = append(entry.Results, r)
		}
		entries = append(entries, entry)
	}
	var measured []coverage
	if observed {
		measured = inventory
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Coverage   []coverage `json:",omitempty"`
		Parameters config
		Scenarios  []scenario
	}{measured, cfg, entries})
}
