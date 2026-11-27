package main

import (
	"fmt"

	"quant-openbot-bot/internal/backtest"
)

func main() {
	cf, err := backtest.LoadFile("/tmp/om_candles/ETH-USDT-SWAP-1h-1y.json")
	if err != nil {
		panic(err)
	}
	p := backtest.PrepareSignals(cf.Symbol, cf.Bars)
	base := backtest.ScoreConfig{Threshold: 6.5, ExitScore: 3.5, ATRMult: 3.0, AllowShort: true}
	a := p.ApplyConfig(base)
	b := backtest.ScoreConfig{Threshold: 6.5, ExitScore: 3.5, ATRMult: 3.0, AllowShort: true, MinADX: 25}
	c := p.ApplyConfig(b)
	diff := 0
	for i := range a.Target {
		if a.Target[i] != c.Target[i] {
			diff++
		}
	}
	fmt.Println("target diffs:", diff, "ADX len:", len(p.ADX))
	cnt := 0
	for i := range a.Target {
		if i > 0 && a.Target[i] != 0 && a.Target[i] != a.Target[i-1] && cnt < 10 {
			fmt.Printf("bar %d adx=%.1f\n", i, p.ADX[i])
			cnt++
		}
	}
}
