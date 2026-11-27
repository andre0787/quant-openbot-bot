package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"quant-openbot-bot/internal/backtest"
)

// fundingCommand downloads settled perpetual funding rates for the cached
// universe. Public endpoint, no key, one file per instrument.
func fundingCommand(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("funding", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("dir", "", "cache directory")
	candles := fs.String("candles", "", "candle directory used to list symbols")
	days := fs.Int("days", 400, "history window in days")
	symbols := fs.String("symbols", "", "comma separated subset (default: every cached symbol)")
	base := fs.String("base", "https://www.okx.com", "OKX base URL")
	delay := fs.Duration("delay", 120*time.Millisecond, "pause between pages")
	if err := fs.Parse(args); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if *dir == "" {
		*dir = filepath.Join(home, ".config", "quant", "funding")
	}
	if *candles == "" {
		*candles = filepath.Join(home, ".config", "quant", "candles")
	}
	if *days < 30 || *days > 1500 {
		return fmt.Errorf("days out of range")
	}
	list := splitSymbols(*symbols)
	if len(list) == 0 {
		entries, err := os.ReadDir(*candles)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), "-USDT.json") {
				continue
			}
			list = append(list, strings.TrimSuffix(e.Name(), "-USDT.json"))
		}
	}
	if len(list) == 0 {
		return fmt.Errorf("no symbols")
	}
	ok, skipped := 0, 0
	for _, sym := range list {
		inst := backtest.Instrument(sym)
		points, err := backtest.FetchFunding(ctx, inst, *days, backtest.FetchOptions{BaseURL: *base, Delay: *delay})
		if err != nil {
			fmt.Fprintf(out, "%s SKIP %v\n", inst, err)
			skipped++
			continue
		}
		if len(points) < 200 {
			fmt.Fprintf(out, "%s SKIP only %d funding points\n", inst, len(points))
			skipped++
			continue
		}
		path := backtest.FundingPath(*dir, strings.TrimSuffix(inst, "-SWAP"))
		if err := backtest.SaveFunding(path, backtest.FundingFile{
			Symbol:    inst,
			FetchedAt: time.Now().UTC().Format(time.RFC3339),
			Points:    points,
		}); err != nil {
			return err
		}
		first := time.UnixMilli(points[0].Time).UTC().Format("2006-01-02")
		last := time.UnixMilli(points[len(points)-1].Time).UTC().Format("2006-01-02")
		fmt.Fprintf(out, "%s points=%d first=%s last=%s\n", inst, len(points), first, last)
		ok++
	}
	fmt.Fprintf(out, "funding: %d ok, %d skipped\n", ok, skipped)
	return nil
}
