package config

import "testing"

func TestDefaults(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 8080 || c.DBPath != "./quant.db" || c.Symbol != "BTC-USDC" || c.InitialEquity != 1000 || c.MaxLeverage != 3 || c.MaxRiskPct != 0.75 || c.MaxDailyDDPct != 3 || c.MaxMarginAllocationPct != 25.0 {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}
func TestClampsAndRejectsInvalid(t *testing.T) {
	t.Setenv("MAX_LEVERAGE", "50")
	t.Setenv("MAX_RISK_PCT", "20")
	t.Setenv("MAX_DAILY_DD_PCT", "10")
	t.Setenv("MAX_MARGIN_ALLOCATION_PCT", "50")
	c, err := Load()
	if err != nil || c.MaxLeverage != 5 || c.MaxRiskPct != 0.75 || c.MaxDailyDDPct != 3 || c.MaxMarginAllocationPct != 25.0 {
		t.Fatalf("%+v %v", c, err)
	}
	for _, s := range []string{"NaN", "Inf", "0", "-1", "bad"} {
		t.Setenv("MAX_LEVERAGE", s)
		if _, err := Load(); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
