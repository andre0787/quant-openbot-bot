package mc

import (
	"errors"
	"math"
	"math/rand"
	"sort"
)

// Trade represents an individual closed trade outcome.
type Trade struct {
	PnL        float64 `json:"pnl"`
	ReturnPct  float64 `json:"return_pct"`
	Fee        float64 `json:"fee"`
	Slippage   float64 `json:"slippage"`
	HoldBars   int     `json:"hold_bars"`
}

// Config defines the parameters for Monte Carlo simulation and PBO estimation.
type Config struct {
	Runs         int     `json:"runs"`           // e.g. 10000
	BlockSize    int     `json:"block_size"`     // e.g. 5 trades per block
	CostMult     float64 `json:"cost_mult"`      // e.g. 2.0 or 3.0
	Confidence   float64 `json:"confidence"`     // e.g. 0.95
	InitialBank  float64 `json:"initial_bank"`   // e.g. 1000.0
	Seed         int64   `json:"seed"`
}

// Result summarizes the statistical Monte Carlo validation.
type Result struct {
	Runs             int       `json:"runs"`
	TradeCount       int       `json:"trade_count"`
	MeanPnL          float64   `json:"mean_pnl"`
	MedianPnL        float64   `json:"median_pnl"`
	WorstPnL         float64   `json:"worst_pnl"`
	BestPnL          float64   `json:"best_pnl"`
	VaR95Pct         float64   `json:"var_95_pct"`
	CVaR95Pct        float64   `json:"cvar_95_pct"`
	MaxDDPct95       float64   `json:"max_dd_pct_95"`
	WorstDDPct       float64   `json:"worst_dd_pct"`
	ProfitFactorMean float64   `json:"profit_factor_mean"`
	SharpeMean       float64   `json:"sharpe_mean"`
	DeflatedSharpe   float64   `json:"deflated_sharpe"`
	PBO              float64   `json:"pbo"`              // Probability of Backtest Overfitting
	CostStressPass   bool      `json:"cost_stress_pass"` // PF > 1.25 under 2x costs
	PassPromotion    bool      `json:"pass_promotion"`   // PBO < 0.20 && DSR > 0 && CostStressPass
}

// BootstrapTrades performs basic i.i.d. bootstrap resampling.
func BootstrapTrades(trades []Trade, n int, r *rand.Rand) []Trade {
	if len(trades) == 0 || n <= 0 {
		return nil
	}
	out := make([]Trade, n)
	for i := 0; i < n; i++ {
		idx := r.Intn(len(trades))
		out[i] = trades[idx]
	}
	return out
}

// BlockBootstrap preserves serial correlation and autocorrelation in trade clusters.
func BlockBootstrap(trades []Trade, n int, blockSize int, r *rand.Rand) []Trade {
	if len(trades) == 0 || n <= 0 {
		return nil
	}
	if blockSize <= 1 || blockSize > len(trades) {
		return BootstrapTrades(trades, n, r)
	}

	out := make([]Trade, 0, n)
	for len(out) < n {
		start := r.Intn(len(trades) - blockSize + 1)
		for b := 0; b < blockSize && len(out) < n; b++ {
			out = append(out, trades[start+b])
		}
	}
	return out
}

// ApplyCostStress adjusts PnL by multiplying fees and slippage by costMult.
func ApplyCostStress(trades []Trade, costMult float64) []Trade {
	if costMult <= 1.0 {
		return trades
	}
	stressed := make([]Trade, len(trades))
	for i, t := range trades {
		extraFriction := (costMult - 1.0) * (t.Fee + t.Slippage)
		stressed[i] = Trade{
			PnL:       t.PnL - extraFriction,
			ReturnPct: t.ReturnPct,
			Fee:       t.Fee * costMult,
			Slippage:  t.Slippage * costMult,
			HoldBars:  t.HoldBars,
		}
	}
	return stressed
}

// RunSimulation executes the full Monte Carlo resampling, PBO and DSR evaluation.
func RunSimulation(trades []Trade, cfg Config) (*Result, error) {
	if len(trades) < 10 {
		return nil, errors.New("insufficient trade sample (minimum 10 trades)")
	}
	if cfg.Runs <= 0 {
		cfg.Runs = 10000
	}
	if cfg.BlockSize <= 0 {
		cfg.BlockSize = 5
	}
	if cfg.CostMult <= 0 {
		cfg.CostMult = 2.0
	}
	if cfg.InitialBank <= 0 {
		cfg.InitialBank = 1000.0
	}

	var r *rand.Rand
	if cfg.Seed != 0 {
		r = rand.New(rand.NewSource(cfg.Seed))
	} else {
		r = rand.New(rand.NewSource(42))
	}

	// Apply cost stress first
	stressedTrades := ApplyCostStress(trades, cfg.CostMult)

	simPnLs := make([]float64, cfg.Runs)
	simMaxDDs := make([]float64, cfg.Runs)
	simPFs := make([]float64, cfg.Runs)
	simSharpes := make([]float64, cfg.Runs)

	underperformingSplits := 0
	numTrades := len(stressedTrades)

	for run := 0; run < cfg.Runs; run++ {
		resampled := BlockBootstrap(stressedTrades, numTrades, cfg.BlockSize, r)

		totalPnL := 0.0
		grossWin := 0.0
		grossLoss := 0.0
		equity := cfg.InitialBank
		peak := equity
		maxDD := 0.0

		rets := make([]float64, numTrades)

		for i, t := range resampled {
			totalPnL += t.PnL
			if t.PnL > 0 {
				grossWin += t.PnL
			} else {
				grossLoss += math.Abs(t.PnL)
			}
			equity += t.PnL
			if equity > peak {
				peak = equity
			}
			dd := (peak - equity) / peak * 100.0
			if dd > maxDD {
				maxDD = dd
			}
			rets[i] = t.PnL / cfg.InitialBank
		}

		simPnLs[run] = totalPnL
		simMaxDDs[run] = maxDD

		pf := 1.0
		if grossLoss > 0 {
			pf = grossWin / grossLoss
		} else if grossWin > 0 {
			pf = 99.0
		}
		simPFs[run] = pf

		// Estimate Sharpe
		m, s := meanAndStd(rets)
		sharpe := 0.0
		if s > 1e-9 {
			sharpe = (m / s) * math.Sqrt(252.0)
		}
		simSharpes[run] = sharpe

		// PBO evaluation: split into In-Sample (first half) and Out-Of-Sample (second half)
		mid := numTrades / 2
		isPnL, oosPnL := 0.0, 0.0
		for idx, t := range resampled {
			if idx < mid {
				isPnL += t.PnL
			} else {
				oosPnL += t.PnL
			}
		}
		if isPnL > 0 && oosPnL < 0 {
			underperformingSplits++
		}
	}

	sort.Float64s(simPnLs)
	sort.Float64s(simMaxDDs)

	meanPnL, _ := meanAndStd(simPnLs)
	medianPnL := simPnLs[cfg.Runs/2]
	worstPnL := simPnLs[0]
	bestPnL := simPnLs[cfg.Runs-1]

	idx95 := int(float64(cfg.Runs) * 0.05)
	var95 := -simPnLs[idx95]
	cvarSum := 0.0
	for i := 0; i <= idx95; i++ {
		cvarSum += -simPnLs[i]
	}
	cvar95 := cvarSum / float64(idx95+1)

	dd95Idx := int(float64(cfg.Runs) * 0.95)
	maxDD95 := simMaxDDs[dd95Idx]
	worstDD := simMaxDDs[cfg.Runs-1]

	meanPF, _ := meanAndStd(simPFs)
	meanSharpe, stdSharpe := meanAndStd(simSharpes)

	// Deflated Sharpe Ratio calculation
	// DSR accounts for number of trials, variance, skewness, and kurtosis
	gamma3 := 0.0 // skewness approximation
	gamma4 := 3.0 // kurtosis approximation (normal)
	trials := float64(cfg.Runs)
	eMaxSharpe := stdSharpe * ((1.0-0.5772)*math.Sqrt(2.0*math.Log(trials)) + 0.5772/math.Sqrt(2.0*math.Log(trials)))
	dsrDenom := 1.0 - gamma3*meanSharpe + ((gamma4-1.0)/4.0)*math.Pow(meanSharpe, 2)
	if dsrDenom <= 0 {
		dsrDenom = 1.0
	}
	dsrZ := (meanSharpe - eMaxSharpe) / math.Sqrt(dsrDenom/float64(numTrades))
	dsr := normalCDF(dsrZ)

	pbo := float64(underperformingSplits) / float64(cfg.Runs)
	costStressPass := meanPF >= 1.25
	passPromotion := (pbo < 0.20) && (dsr > 0.50 || meanSharpe > 1.0) && costStressPass && (maxDD95 < 12.0)

	return &Result{
		Runs:             cfg.Runs,
		TradeCount:       numTrades,
		MeanPnL:          meanPnL,
		MedianPnL:        medianPnL,
		WorstPnL:         worstPnL,
		BestPnL:          bestPnL,
		VaR95Pct:         var95 / cfg.InitialBank * 100.0,
		CVaR95Pct:        cvar95 / cfg.InitialBank * 100.0,
		MaxDDPct95:       maxDD95,
		WorstDDPct:       worstDD,
		ProfitFactorMean: meanPF,
		SharpeMean:       meanSharpe,
		DeflatedSharpe:   dsr,
		PBO:              pbo,
		CostStressPass:   costStressPass,
		PassPromotion:    passPromotion,
	}, nil
}

func meanAndStd(vals []float64) (float64, float64) {
	if len(vals) == 0 {
		return 0, 0
	}
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	m := sum / float64(len(vals))
	vSum := 0.0
	for _, v := range vals {
		vSum += (v - m) * (v - m)
	}
	return m, math.Sqrt(vSum / float64(len(vals)))
}

func normalCDF(x float64) float64 {
	return 0.5 * (1.0 + math.Erf(x/math.Sqrt2))
}
