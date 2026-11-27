package config

import (
	"fmt"
	"math"
	"os"
	"strconv"
)

const MaxLeverage = 5.0
const MaxRiskPct = 0.75
const MaxDailyDrawdownPct = 3.0
const MaxTotalMarginAllocationPct = 25.0
const MaxTrendMarginPct = 18.0
const MaxDCAMarginPct = 7.0
const MaxDCAParallel = 2
const MaxDCAMarginPerStructurePct = 3.5
const MaxCorrelatedExposurePct = 15.0

// Dynamic Margin Regime constants (3-Regime Deterministic Allocation)
const (
	DynamicMarginDefensivePct = 20.0
	DynamicMarginNeutralPct   = 35.0
	DynamicMarginExpansionPct = 45.0
	DynamicRiskPerTradePct    = 0.75

	DynamicTrendDefensivePct = 15.0
	DynamicDCADefensivePct   = 5.0

	DynamicTrendNeutralPct = 25.0
	DynamicDCANeutralPct   = 10.0

	DynamicTrendExpansionPct = 32.0
	DynamicDCAExpansionPct   = 13.0
)

type Config struct {
	Port                   int
	DBPath                 string
	Symbol                 string
	InitialEquity          float64
	MaxLeverage            float64
	MaxRiskPct             float64
	MaxDailyDDPct          float64
	MaxMarginAllocationPct float64
	MaxTrendMarginPct      float64
	MaxDCAMarginPct        float64
	ExecutionMode          string
	CredentialsFile        string
	ExecutionTimeout       float64
}

func number(key string, fallback, ceiling float64) (float64, error) {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return 0, fmt.Errorf("%s must be finite and positive", key)
	}
	return math.Min(value, ceiling), nil
}
func text(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func Load() (Config, error) {
	c := Config{DBPath: text("DB_PATH", "./quant.db"), Symbol: text("SYMBOL", "BTC-USDC")}
	port, err := number("PORT", 8080, 65535)
	if err != nil || port != math.Trunc(port) {
		return Config{}, fmt.Errorf("invalid PORT")
	}
	c.Port = int(port)
	if c.InitialEquity, err = number("INITIAL_EQUITY", 1000, math.MaxFloat64); err != nil {
		return Config{}, err
	}
	if c.MaxLeverage, err = number("MAX_LEVERAGE", 3, MaxLeverage); err != nil {
		return Config{}, err
	}
	if c.MaxRiskPct, err = number("MAX_RISK_PCT", 0.75, MaxRiskPct); err != nil {
		return Config{}, err
	}
	if c.MaxDailyDDPct, err = number("MAX_DAILY_DD_PCT", 3, MaxDailyDrawdownPct); err != nil {
		return Config{}, err
	}
	if c.MaxMarginAllocationPct, err = number("MAX_MARGIN_ALLOCATION_PCT", 25.0, MaxTotalMarginAllocationPct); err != nil {
		return Config{}, err
	}
	if c.MaxTrendMarginPct, err = number("MAX_TREND_MARGIN_PCT", 18.0, MaxTrendMarginPct); err != nil {
		return Config{}, err
	}
	if c.MaxDCAMarginPct, err = number("MAX_DCA_MARGIN_PCT", 7.0, MaxDCAMarginPct); err != nil {
		return Config{}, err
	}
	c.ExecutionMode = text("EXECUTION_MODE", "paper")
	switch c.ExecutionMode {
	case "paper":
	case "okx-demo", "lighter-testnet":
		// Two explicit switches are required: selecting the mode is not enough
		// to authorize an authenticated mutation.
		if os.Getenv("VENUE_EXECUTION_CONFIRM") != c.ExecutionMode {
			return Config{}, fmt.Errorf("VENUE_EXECUTION_CONFIRM must equal %s", c.ExecutionMode)
		}
		c.CredentialsFile = text("VENUE_CREDENTIALS_FILE", "")
		if c.CredentialsFile == "" {
			return Config{}, fmt.Errorf("VENUE_CREDENTIALS_FILE is required")
		}
	default:
		return Config{}, fmt.Errorf("unsupported EXECUTION_MODE")
	}
	if c.ExecutionTimeout, err = number("EXECUTION_TIMEOUT_SECONDS", 12, 60); err != nil {
		return Config{}, err
	}
	return c, nil
}
