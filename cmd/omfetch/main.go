package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"quant-openbot-bot/internal/backtest"
)

// omfetch downloads OKX candles for one instrument/bar into the CandleFile
// cache format used by the study commands.
func main() {
	inst := flag.String("inst", "ETH-USDT-SWAP", "OKX instrument id")
	bar := flag.String("bar", "15m", "OKX bar size")
	days := flag.Int("days", 365, "history window in days")
	dir := flag.String("dir", "", "output directory")
	delay := flag.Duration("delay", 150*time.Millisecond, "pause between pages")
	flag.Parse()
	if *dir == "" {
		*dir = "/tmp/om_candles"
	}
	bars, err := backtest.FetchOKX(context.Background(), *inst, *days, backtest.FetchOptions{Bar: *bar, Delay: *delay})
	if err != nil {
		fmt.Fprintln(os.Stderr, "fetch:", err)
		os.Exit(1)
	}
	if len(bars) == 0 {
		fmt.Fprintln(os.Stderr, "no bars")
		os.Exit(1)
	}
	path := filepath.Join(*dir, fmt.Sprintf("%s-%s.json", *inst, *bar))
	if err := backtest.SaveFile(path, backtest.CandleFile{
		Symbol: *inst, TF: *bar,
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Bars:      bars,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "save:", err)
		os.Exit(1)
	}
	fmt.Printf("%s bars=%d first=%s last=%s -> %s\n", *inst, len(bars),
		time.UnixMilli(bars[0].Timestamp).UTC().Format("2006-01-02"),
		time.UnixMilli(bars[len(bars)-1].Timestamp).UTC().Format("2006-01-02 15:04"), path)
}
