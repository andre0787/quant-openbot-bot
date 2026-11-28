package web

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"quant-openbot-bot/internal/papertrader"

	"quant-openbot-bot/internal/engine"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/monitor"
)

//go:embed templates/index.html static/*
var files embed.FS

// gate2PromoteRequest is the JSON payload for POST /api/v1/gate2/promote.
type gate2PromoteRequest struct {
	StrategyID    string                  `json:"strategy_id"`
	PaperState    models.SystemState      `json:"paper_state"`
	LiveState     models.SystemState      `json:"live_state"`
	Executions    []models.ExecutionRecord `json:"executions"`
	Violations    []models.RiskViolation   `json:"violations"`
	PaperCurve    []models.DailyReturn     `json:"paper_curve"`
	BacktestCurve []models.DailyReturn     `json:"backtest_curve"`
}

func New(o *engine.Orchestrator) http.Handler {
	return NewWithMonitor(o, func() monitor.Snapshot { return monitor.Snapshot{} })
}

func NewWithMonitor(o *engine.Orchestrator, scan func() monitor.Snapshot) http.Handler {
	return NewWithPaperHistory(o, scan, "")
}

// decFmt safely formats a decimal.Decimal for templates. Zero-value decimals
// (nil internal big.Int) return 0.0 instead of panicking with printf.
func decFmt(d interface{ Float64() (float64, bool) }) float64 {
	if d == nil {
		return 0
	}
	f, ok := d.Float64()
	if !ok {
		return 0
	}
	return f
}

func NewWithPaperHistory(o *engine.Orchestrator, scan func() monitor.Snapshot, paperPath string) http.Handler {
	funcMap := template.FuncMap{"dec": decFmt}
	t := template.Must(template.New("").Funcs(funcMap).ParseFS(files, "templates/index.html"))
	type page struct {
		Snapshot         models.MarketSnapshot
		Decisions        []models.AgentDecisionRecord
		Grid             *models.GridPlan
		Monitor          monitor.Snapshot
		Paper            *papertrader.HistoryView
		PaperUnavailable bool
	}
	paper := func() (*papertrader.HistoryView, error) {
		if _, err := os.Stat(paperPath); err != nil {
			return nil, err
		}
		p, err := papertrader.LoadPortfolio(paperPath)
		if err != nil {
			return nil, err
		}
		h := p.History()
		return &h, nil
	}
	load := func() (page, error) {
		decisions, err := o.Store.RecentDecisions(20)
		if err != nil {
			return page{}, err
		}
		grid, err := o.Grid()
		data := page{Snapshot: o.Snapshot(), Decisions: decisions, Grid: grid, Monitor: scan()}
		if paperPath != "" {
			history, paperErr := paper()
			data.PaperUnavailable = paperErr != nil
			if history != nil && len(history.Trades) > 25 {
				history.Trades = history.Trades[len(history.Trades)-25:]
			}
			data.Paper = history
		}
		return data, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.FileServer(http.FS(files)))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		data, err := load()
		if err != nil {
			http.Error(w, "storage unavailable", 500)
			return
		}
		if err := t.ExecuteTemplate(w, "index.html", data); err != nil {
			http.Error(w, "render error", 500)
		}
	})
	mux.HandleFunc("GET /ui/state", func(w http.ResponseWriter, r *http.Request) {
		data, err := load()
		if err != nil {
			http.Error(w, "storage unavailable", 500)
			return
		}
		if err := t.ExecuteTemplate(w, "state", data); err != nil {
			http.Error(w, "render error", 500)
		}
	})
	mux.HandleFunc("GET /api/v1/snapshot", func(w http.ResponseWriter, r *http.Request) { write(w, o.Snapshot()) })
	mux.HandleFunc("GET /api/v1/monitor", func(w http.ResponseWriter, r *http.Request) { write(w, scan()) })
	if paperPath != "" {
		mux.HandleFunc("GET /api/v1/paper/history", func(w http.ResponseWriter, r *http.Request) {
			history, err := paper()
			if err != nil {
				http.Error(w, "paper history unavailable", http.StatusServiceUnavailable)
				return
			}
			write(w, history)
		})
	}
	mux.HandleFunc("POST /api/v1/propose", func(w http.ResponseWriter, r *http.Request) {
		if !allowed(r) {
			http.Error(w, "forbidden", 403)
			return
		}
		defer r.Body.Close()
		dec := json.NewDecoder(io.LimitReader(r.Body, 65536))
		dec.DisallowUnknownFields()
		var p models.AgentProposal
		if dec.Decode(&p) != nil {
			http.Error(w, "invalid JSON", 400)
			return
		}
		if dec.Decode(new(any)) != io.EOF {
			http.Error(w, "expected one JSON object", 400)
			return
		}
		result, err := o.ApplyProposalWithContext(r.Context(), p)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		write(w, result)
	})
	mux.HandleFunc("POST /api/v1/killswitch", func(w http.ResponseWriter, r *http.Request) {
		if !allowed(r) {
			http.Error(w, "forbidden", 403)
			return
		}
		if err := o.KillWithContext(r.Context()); err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		write(w, map[string]bool{"kill_switch_active": true})
	})
	// Gate 2 (Paper → Live) promotion validation endpoint — AGENTS.md §5.
	mux.HandleFunc("POST /api/v1/gate2/promote", func(w http.ResponseWriter, r *http.Request) {
		if !allowed(r) {
			http.Error(w, "forbidden", 403)
			return
		}
		defer r.Body.Close()
		dec := json.NewDecoder(io.LimitReader(r.Body, 65536))
		dec.DisallowUnknownFields()
		var req gate2PromoteRequest
		if dec.Decode(&req) != nil {
			http.Error(w, "invalid JSON", 400)
			return
		}
		validator := engine.NewGate2Validator()
		result, err := validator.PromoteToLive(
			r.Context(),
			req.StrategyID,
			req.PaperState,
			req.LiveState,
			req.Executions,
			req.Violations,
			req.PaperCurve,
			req.BacktestCurve,
		)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		write(w, result)
	})
	return mux
}
func allowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, e := url.Parse(origin)
	return e == nil && u.Host == r.Host && (u.Scheme == "http" || u.Scheme == "https")
}
func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
