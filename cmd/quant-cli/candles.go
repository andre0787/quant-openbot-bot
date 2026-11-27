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

// DefaultSymbols is the liquid crypto set used by the study. Stock tokens and
// stablecoins are intentionally excluded.
const defaultSymbols = "BTC,ETH,SOL,XRP,DOGE,ADA,AVAX,LINK,LTC,BCH,TON,SUI,BNB,DOT,TRX,ATOM,NEAR,APT,ARB,OP,INJ,TIA,SEI,PEPE"

func candlesCommand(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("candles", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("dir", "", "cache directory")
	days := fs.Int("days", 365, "history window in days")
	symbols := fs.String("symbols", defaultSymbols, "comma separated symbols")
	base := fs.String("base", "https://www.okx.com", "OKX base URL")
	delay := fs.Duration("delay", 130*time.Millisecond, "pause between pages")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*dir = filepath.Join(home, ".config", "quant", "candles")
	}
	if *days < 7 || *days > 1500 {
		return fmt.Errorf("days out of range")
	}
	list := splitSymbols(*symbols)
	if len(list) == 0 {
		return fmt.Errorf("no symbols")
	}
	ok := 0
	for _, sym := range list {
		inst := backtest.Instrument(sym)
		bars, err := backtest.FetchOKX(ctx, inst, *days, backtest.FetchOptions{BaseURL: *base, Delay: *delay})
		if err != nil {
			fmt.Fprintf(out, "%s SKIP %v\n", inst, err)
			continue
		}
		if len(bars) < 1000 {
			fmt.Fprintf(out, "%s SKIP only %d bars\n", inst, len(bars))
			continue
		}
		path := filepath.Join(*dir, strings.TrimSuffix(inst, "-SWAP")+".json")
		if err := backtest.SaveFile(path, backtest.CandleFile{
			Symbol: inst, TF: "1h",
			FetchedAt: time.Now().UTC().Format(time.RFC3339),
			Bars:      bars,
		}); err != nil {
			return err
		}
		ok++
		fmt.Fprintf(out, "%s bars=%d gaps=%d first=%s last=%s\n", inst, len(bars),
			backtest.Gaps(bars, 3600_000),
			time.UnixMilli(bars[0].Timestamp).UTC().Format("2006-01-02"),
			time.UnixMilli(bars[len(bars)-1].Timestamp).UTC().Format("2006-01-02"))
	}
	if ok == 0 {
		return fmt.Errorf("no symbol could be fetched")
	}
	return nil
}

func splitSymbols(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		s := strings.ToUpper(strings.TrimSpace(part))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
