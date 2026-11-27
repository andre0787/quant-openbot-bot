package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"quant-openbot-bot/internal/papertrader"
)

// WatchdogStatus reports the health of the engine process.
type WatchdogStatus struct {
	Timestamp      time.Time `json:"timestamp"`
	EngineURL      string    `json:"engine_url"`
	IsAlive        bool      `json:"is_alive"`
	HTTPStatus     int       `json:"http_status"`
	ResponseTimeMs int64     `json:"response_time_ms"`
	ErrorMessage   string    `json:"error_message,omitempty"`
}

// FeedFreshness reports the freshness of the market feed.
type FeedFreshness struct {
	Symbol       string        `json:"symbol"`
	LastUpdate   time.Time     `json:"last_update"`
	AgeSeconds   float64       `json:"age_seconds"`
	MaxAllowed   time.Duration `json:"max_allowed"`
	IsFresh      bool          `json:"is_fresh"`
}

// DrawdownAlert holds drawdown risk threshold status.
type DrawdownAlert struct {
	Date            string  `json:"date"`
	CurrentDD       float64 `json:"current_dd_pct"`
	MaxAllowedDD    float64 `json:"max_allowed_dd_pct"`
	ThresholdWarn   float64 `json:"threshold_warn_pct"`
	IsWarning       bool    `json:"is_warning"`
	IsBreached      bool    `json:"is_breached"`
	ActionSuggested string  `json:"action_suggested"`
}

// Manager orchestrates ops monitoring, health watchdog, backups and drawdown monitoring.
type Manager struct {
	mu           sync.RWMutex
	engineURL    string
	backupDir    string
	stateFiles   []string
	httpClient   *http.Client
}

// NewManager creates a production-grade Ops Manager.
func NewManager(engineURL, backupDir string, stateFiles []string) *Manager {
	if engineURL == "" {
		engineURL = "http://127.0.0.1:8080"
	}
	if backupDir == "" {
		backupDir = "/home/andreluiz0787/OpenBot/Agents/agent-b526f006-d5fd-44ea-a659-85686189e0aa/quant-openbot-bot/.unlazy/backups"
	}
	return &Manager{
		engineURL:  engineURL,
		backupDir:  backupDir,
		stateFiles: stateFiles,
		httpClient: &http.Client{Timeout: 3 * time.Second},
	}
}

// CheckWatchdog polls the daemon endpoint and verifies responsiveness.
func (m *Manager) CheckWatchdog(ctx context.Context) WatchdogStatus {
	st := WatchdogStatus{
		Timestamp: time.Now().UTC(),
		EngineURL: m.engineURL,
	}

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, "GET", m.engineURL+"/api/v1/snapshot", nil)
	if err != nil {
		st.ErrorMessage = fmt.Sprintf("invalid request: %v", err)
		return st
	}

	resp, err := m.httpClient.Do(req)
	st.ResponseTimeMs = time.Since(start).Milliseconds()
	if err != nil {
		st.ErrorMessage = fmt.Sprintf("engine unreachable: %v", err)
		st.IsAlive = false
		return st
	}
	defer resp.Body.Close()

	st.HTTPStatus = resp.StatusCode
	st.IsAlive = (resp.StatusCode == http.StatusOK)
	return st
}

// CheckFeedFreshness verifies that the state or feed was updated within the acceptable threshold.
func (m *Manager) CheckFeedFreshness(lastUpdated time.Time, maxAge time.Duration, symbol string) FeedFreshness {
	now := time.Now().UTC()
	age := now.Sub(lastUpdated)
	return FeedFreshness{
		Symbol:     symbol,
		LastUpdate: lastUpdated,
		AgeSeconds: age.Seconds(),
		MaxAllowed: maxAge,
		IsFresh:    age <= maxAge,
	}
}

// CheckDrawdown evaluates current drawdown against warn and hard breach thresholds.
func (m *Manager) CheckDrawdown(p *papertrader.Portfolio, maxAllowedDDPct float64) DrawdownAlert {
	if p == nil {
		return DrawdownAlert{IsBreached: true, ActionSuggested: "State indisponível (Fail-Closed)"}
	}
	if maxAllowedDDPct <= 0 {
		maxAllowedDDPct = 3.0 // 3.0% daily hard limit
	}

	// Calculate drawdown relative to starting equity
	start := p.DailyStats.StartingEquity
	if start <= 0 {
		start = p.InitialEquity
	}
	realized := p.DailyStats.RealizedPnL
	unrealized := 0.0
	for _, pos := range p.Positions {
		unrealized += pos.UnrealizedPnL
	}

	totalPnL := realized + unrealized
	ddPct := 0.0
	if totalPnL < 0 && start > 0 {
		ddPct = (mathAbs(totalPnL) / start) * 100.0
	}

	warnThresh := maxAllowedDDPct * 0.70 // Warning at 70% of max limit (e.g. 2.1%)
	isWarn := ddPct >= warnThresh
	isBreached := ddPct >= maxAllowedDDPct

	action := "NORMAL: Risco sob controle"
	if isBreached {
		action = "KILL-SWITCH / BLOQUEIO: Limite diário de drawdown atingido. Bloquear novas entradas."
	} else if isWarn {
		action = "THROTTLE: Reduzir tamanho de novas posições em 50%."
	}

	return DrawdownAlert{
		Date:            p.DailyStats.Date,
		CurrentDD:       ddPct,
		MaxAllowedDD:    maxAllowedDDPct,
		ThresholdWarn:   warnThresh,
		IsWarning:       isWarn,
		IsBreached:      isBreached,
		ActionSuggested: action,
	}
}

// BackupDailyState creates a timestamped copy of all active portfolio state files.
func (m *Manager) BackupDailyState() ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := os.MkdirAll(m.backupDir, 0755); err != nil {
		return nil, fmt.Errorf("creating backup dir: %w", err)
	}

	nowStr := time.Now().UTC().Format("2006-01-02_150405")
	var backedUp []string

	for _, file := range m.stateFiles {
		data, err := os.ReadFile(file)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return backedUp, fmt.Errorf("reading state %s: %w", file, err)
		}

		base := filepath.Base(file)
		dest := filepath.Join(m.backupDir, fmt.Sprintf("%s.%s.bak", base, nowStr))
		if err := os.WriteFile(dest, data, 0644); err != nil {
			return backedUp, fmt.Errorf("writing backup %s: %w", dest, err)
		}
		backedUp = append(backedUp, dest)
	}

	return backedUp, nil
}

// ToJSON converts any struct into clean JSON.
func ToJSON(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func mathAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
