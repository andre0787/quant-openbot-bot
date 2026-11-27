package venues_test

import (
	"github.com/shopspring/decimal"
	"context"
	"os"
	"testing"
	"time"

	sdk "github.com/elliottech/lighter-go/client"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/venues/lighter"
	"quant-openbot-bot/internal/venues/okx"
)

// These tests read public endpoints only. They are opt-in so CI stays offline.
func live(t *testing.T) {
	if os.Getenv("QUANT_LIVE_CONTRACT") != "1" {
		t.Skip("set QUANT_LIVE_CONTRACT=1 to read public venue endpoints")
	}
}

func TestOKXPublicContracts(t *testing.T) {
	live(t)
	c := okx.NewDemo(okx.Credentials{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	spec, err := c.Instrument(ctx, "BTC-USDT-SWAP")
	if err != nil || spec.State != "live" || spec.Type != "linear" {
		t.Fatalf("instrument=%+v err=%v", spec, err)
	}
	candles, err := c.FetchCandles(ctx, "BTC-USDT", 3)
	if err != nil || len(candles) != 3 {
		t.Fatalf("candles=%d err=%v", len(candles), err)
	}
	for i := 1; i < len(candles); i++ {
		if candles[i].Timestamp <= candles[i-1].Timestamp {
			t.Fatal("candles not ascending")
		}
	}
	if candles[len(candles)-1].Close <= 0 {
		t.Fatal("invalid close")
	}
	if f := c.FetchFundingRate(ctx, "BTC-USDT"); f == 0 {
		t.Fatal("missing funding")
	}
	var pnl = c.CalcUnrealizedPnL(models.Position{Side: "LONG", Size: decimal.NewFromInt(1), EntryPrice: decimal.NewFromInt(100)}, 101)
	if pnl != 1 {
		t.Fatalf("pnl=%v", pnl)
	}
}

func TestLighterPublicContracts(t *testing.T) {
	live(t)
	key, _, err := sdk.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	c, err := lighter.NewTestnet(lighter.Credentials{PrivateKey: key, AccountIndex: 1, APIKeyIndex: 3})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	markets, err := c.Markets(ctx)
	if err != nil || len(markets) == 0 {
		t.Fatalf("markets=%d err=%v", len(markets), err)
	}
	candles, err := c.FetchCandles(ctx, "BTC-USDC", 3)
	if err != nil || len(candles) != 3 {
		t.Fatalf("candles=%d err=%v", len(candles), err)
	}
	if candles[len(candles)-1].Close <= 0 {
		t.Fatal("invalid close")
	}
	if f := c.FetchFundingRate(ctx, "BTC-USDC"); f == 0 {
		t.Fatal("missing funding")
	}
}
