package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/shopspring/decimal"
	_ "modernc.org/sqlite"
	"quant-openbot-bot/internal/models"
)

type Store struct{ db *sql.DB }

// Open serializes access on one connection, including in-memory databases and PRAGMA settings.
func Open(path string, initialEquity float64) (*Store, error) {
	if initialEquity <= 0 {
		return nil, fmt.Errorf("invalid initial equity")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS daily_lock (id INTEGER PRIMARY KEY CHECK(id=1), date TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS grid_plan (id INTEGER PRIMARY KEY CHECK(id=1), data BLOB NOT NULL)`,
		`PRAGMA journal_mode=WAL`, `PRAGMA busy_timeout=5000`, `PRAGMA synchronous=NORMAL`,
		`CREATE TABLE IF NOT EXISTS system_state (id INTEGER PRIMARY KEY CHECK(id=1), regime TEXT NOT NULL DEFAULT '', max_lev REAL NOT NULL DEFAULT 3, risk_pct REAL NOT NULL DEFAULT 1, grid_spread INTEGER NOT NULL DEFAULT 0, kill INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1, equity REAL NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS positions (id TEXT PRIMARY KEY, symbol TEXT NOT NULL, status TEXT NOT NULL, data BLOB NOT NULL)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS one_open_position_per_symbol ON positions(symbol) WHERE status='OPEN'`,
		`CREATE TABLE IF NOT EXISTS agent_decisions (id INTEGER PRIMARY KEY, timestamp TEXT NOT NULL, proposal BLOB NOT NULL, result BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS daily_metrics (date TEXT PRIMARY KEY, starting_equity REAL NOT NULL, max_drawdown_pct REAL NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS execution_intents (id TEXT PRIMARY KEY, venue TEXT NOT NULL, symbol TEXT NOT NULL, kind TEXT NOT NULL, client_id TEXT NOT NULL UNIQUE, status TEXT NOT NULL, ack_id TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', proposal BLOB NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS execution_intents_open ON execution_intents(symbol,status)`,
		`CREATE TABLE IF NOT EXISTS pending_signals (id TEXT PRIMARY KEY, symbol TEXT NOT NULL, reason TEXT NOT NULL, body BLOB NOT NULL, delivery_id TEXT NOT NULL, created_at TEXT NOT NULL, last_attempt TEXT NOT NULL DEFAULT '')`,
		`CREATE UNIQUE INDEX IF NOT EXISTS one_signal_per_symbol_reason ON pending_signals(symbol,reason)`,
	} {
		if _, err = db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	if _, err = db.Exec(`INSERT OR IGNORE INTO system_state(id,equity) VALUES(1,?)`, initialEquity); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) GetState() (models.SystemState, error) {
	var x models.SystemState
	err := s.db.QueryRow(`SELECT regime,max_lev,risk_pct,grid_spread,(kill OR EXISTS(SELECT 1 FROM daily_lock WHERE date=?)),enabled FROM system_state WHERE id=1`, time.Now().UTC().Format("2006-01-02")).Scan(&x.Regime, &x.MaxLeverage, &x.RiskPct, &x.GridSpreadBps, &x.KillSwitchActive, &x.TradingEnabled)
	return x, err
}
func (s *Store) UpdateState(regime string, maxLev, riskPct float64, gridSpread int) error {
	_, err := s.db.Exec(`UPDATE system_state SET regime=?,max_lev=?,risk_pct=?,grid_spread=? WHERE id=1`, regime, maxLev, riskPct, gridSpread)
	return err
}
func (s *Store) SetKillSwitch(active bool) error {
	_, err := s.db.Exec(`UPDATE system_state SET kill=? WHERE id=1`, active)
	return err
}
func (s *Store) GetOpenPosition(symbol string) (*models.Position, error) {
	var b []byte
	err := s.db.QueryRow(`SELECT data FROM positions WHERE symbol=? AND status='OPEN'`, symbol).Scan(&b)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p models.Position
	if err = json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	return &p, nil
}
func (s *Store) UpsertPosition(p models.Position) error {
	if p.ID == "" || p.Symbol == "" || (p.Status != "OPEN" && p.Status != "CLOSED") {
		return fmt.Errorf("invalid position")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO positions(id,symbol,status,data) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET symbol=excluded.symbol,status=excluded.status,data=excluded.data`, p.ID, p.Symbol, p.Status, b)
	return err
}
func (s *Store) ClosePosition(id string, pnl float64, closedAt string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var b []byte
	if err = tx.QueryRow(`SELECT data FROM positions WHERE id=? AND status='OPEN'`, id).Scan(&b); err != nil {
		return err
	}
	var p models.Position
	if err = json.Unmarshal(b, &p); err != nil {
		return err
	}
	p.Status = "CLOSED"
	p.RealizedPnL = decimal.NewFromFloat(pnl)
	p.ClosedAt = closedAt
	b, err = json.Marshal(p)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE positions SET status='CLOSED',data=? WHERE id=?`, b, id); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) RecordDecision(d models.AgentDecisionRecord) error {
	p, err := json.Marshal(d.Proposal)
	if err != nil {
		return err
	}
	r, err := json.Marshal(d.Result)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO agent_decisions(timestamp,proposal,result) VALUES(?,?,?)`, d.Timestamp, p, r)
	return err
}
func (s *Store) GetTodayMetrics() (models.DailyMetrics, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return models.DailyMetrics{}, err
	}
	defer tx.Rollback()
	date := time.Now().UTC().Format("2006-01-02")
	if _, err = tx.Exec(`INSERT OR IGNORE INTO daily_metrics(date,starting_equity) SELECT ?,equity FROM system_state WHERE id=1`, date); err != nil {
		return models.DailyMetrics{}, err
	}
	var m models.DailyMetrics
	m.Date = date
	err = tx.QueryRow(`SELECT d.starting_equity,s.equity,d.max_drawdown_pct FROM daily_metrics d CROSS JOIN system_state s WHERE d.date=? AND s.id=1`, date).Scan(&m.StartingEquity, &m.Equity, &m.MaxDrawdownPct)
	if err != nil {
		return m, err
	}
	return m, tx.Commit()
}
func (s *Store) UpdateEquity(delta float64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	date := time.Now().UTC().Format("2006-01-02")
	if _, err = tx.Exec(`INSERT OR IGNORE INTO daily_metrics(date,starting_equity) SELECT ?,equity FROM system_state WHERE id=1`, date); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE system_state SET equity=equity+? WHERE id=1`, delta); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE daily_metrics SET max_drawdown_pct=MAX(max_drawdown_pct,100*(starting_equity-(SELECT equity FROM system_state WHERE id=1))/starting_equity) WHERE date=?`, date); err != nil {
		return err
	}
	return tx.Commit()
}

// ObserveEquity persists the worst intraday decline, including unrealized losses.
func (s *Store) ObserveEquity(equity float64) error {
	if math.IsNaN(equity) || math.IsInf(equity, 0) {
		return fmt.Errorf("invalid equity")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	date := time.Now().UTC().Format("2006-01-02")
	if _, err = tx.Exec(`INSERT OR IGNORE INTO daily_metrics(date,starting_equity) SELECT ?,equity FROM system_state WHERE id=1`, date); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE daily_metrics SET max_drawdown_pct=MAX(max_drawdown_pct,100*(starting_equity-?)/starting_equity) WHERE date=?`, equity, date); err != nil {
		return err
	}
	return tx.Commit()
}

// CommitPosition atomically records a position and its cash change.
func (s *Store) CommitPosition(p models.Position, delta float64) error {
	if p.ID == "" || p.Symbol == "" || (p.Status != "OPEN" && p.Status != "CLOSED") || math.IsNaN(delta) || math.IsInf(delta, 0) {
		return fmt.Errorf("invalid position")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	date := time.Now().UTC().Format("2006-01-02")
	if _, err = tx.Exec(`INSERT OR IGNORE INTO daily_metrics(date,starting_equity) SELECT ?,equity FROM system_state WHERE id=1`, date); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO positions(id,symbol,status,data) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET symbol=excluded.symbol,status=excluded.status,data=excluded.data`, p.ID, p.Symbol, p.Status, b); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE system_state SET equity=equity+? WHERE id=1`, delta); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE daily_metrics SET max_drawdown_pct=MAX(max_drawdown_pct,100*(starting_equity-(SELECT equity FROM system_state WHERE id=1))/starting_equity) WHERE date=?`, date); err != nil {
		return err
	}
	return tx.Commit()
}

// SyncEquity replaces the local equity with the authenticated venue value.
// The daily starting equity is captured only once per UTC day.
func (s *Store) SyncEquity(equity float64) error {
	if equity < 0 || math.IsNaN(equity) || math.IsInf(equity, 0) {
		return fmt.Errorf("invalid equity")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	date := time.Now().UTC().Format("2006-01-02")
	if _, err = tx.Exec(`INSERT OR IGNORE INTO daily_metrics(date,starting_equity) VALUES(?,?)`, date, equity); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE system_state SET equity=? WHERE id=1`, equity); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE daily_metrics SET max_drawdown_pct=MAX(max_drawdown_pct,100*(starting_equity-?)/starting_equity) WHERE date=?`, equity, date); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SaveIntent(i models.ExecutionIntent) error {
	if i.ID == "" || i.ClientID == "" || i.Venue == "" || i.Symbol == "" || i.Kind == "" {
		return fmt.Errorf("invalid execution intent")
	}
	p, err := json.Marshal(i.Proposal)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO execution_intents(id,venue,symbol,kind,client_id,status,ack_id,error,proposal,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, i.ID, i.Venue, i.Symbol, i.Kind, i.ClientID, i.Status, i.AckID, i.Error, p, i.CreatedAt, i.UpdatedAt)
	return err
}

func (s *Store) UpdateIntent(id, status, ackID, reason, updatedAt string) error {
	if id == "" || status == "" {
		return fmt.Errorf("invalid intent update")
	}
	res, err := s.db.Exec(`UPDATE execution_intents SET status=?,ack_id=?,error=?,updated_at=? WHERE id=?`, status, ackID, reason, updatedAt, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("execution intent not found")
	}
	return nil
}

func (s *Store) Intent(id string) (models.ExecutionIntent, error) {
	return s.scanIntent(s.db.QueryRow(`SELECT id,venue,symbol,kind,client_id,status,ack_id,error,proposal,created_at,updated_at FROM execution_intents WHERE id=?`, id))
}

func (s *Store) IntentByClientID(clientID string) (models.ExecutionIntent, error) {
	return s.scanIntent(s.db.QueryRow(`SELECT id,venue,symbol,kind,client_id,status,ack_id,error,proposal,created_at,updated_at FROM execution_intents WHERE client_id=?`, clientID))
}

// UnresolvedIntents lists sends whose final venue state is not yet proven.
func (s *Store) UnresolvedIntents(symbol string) ([]models.ExecutionIntent, error) {
	rows, err := s.db.Query(`SELECT id,venue,symbol,kind,client_id,status,ack_id,error,proposal,created_at,updated_at FROM execution_intents WHERE symbol=? AND status IN ('PENDING','ACK','PARTIAL','UNKNOWN') ORDER BY created_at`, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.ExecutionIntent, 0)
	for rows.Next() {
		i, err := scanIntentRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

type rowScanner interface{ Scan(...any) error }

func (s *Store) scanIntent(row rowScanner) (models.ExecutionIntent, error) {
	return scanIntentRow(row)
}

func scanIntentRow(row rowScanner) (models.ExecutionIntent, error) {
	var i models.ExecutionIntent
	var p []byte
	err := row.Scan(&i.ID, &i.Venue, &i.Symbol, &i.Kind, &i.ClientID, &i.Status, &i.AckID, &i.Error, &p, &i.CreatedAt, &i.UpdatedAt)
	if err != nil {
		return i, err
	}
	if err = json.Unmarshal(p, &i.Proposal); err != nil {
		return i, err
	}
	return i, nil
}

func (s *Store) RecentDecisions(limit int) ([]models.AgentDecisionRecord, error) {
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("invalid limit")
	}
	rows, err := s.db.Query(`SELECT timestamp,proposal,result FROM agent_decisions ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.AgentDecisionRecord, 0)
	for rows.Next() {
		var d models.AgentDecisionRecord
		var p, r []byte
		if err = rows.Scan(&d.Timestamp, &p, &r); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(p, &d.Proposal); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(r, &d.Result); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SaveGrid durably replaces the single-symbol grid; nil cancels all pending levels.
func (s *Store) SaveGrid(grid *models.GridPlan) error {
	if grid == nil {
		_, err := s.db.Exec(`DELETE FROM grid_plan`)
		return err
	}
	data, err := json.Marshal(grid)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO grid_plan(id,data) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, data)
	return err
}
func (s *Store) Grid() (*models.GridPlan, error) {
	var data []byte
	err := s.db.QueryRow(`SELECT data FROM grid_plan WHERE id=1`).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var grid models.GridPlan
	if err := json.Unmarshal(data, &grid); err != nil {
		return nil, err
	}
	return &grid, nil
}

// SavePendingSignal persists a webhook signal for retry across restarts.
func (s *Store) SavePendingSignal(id, symbol, reason string, body []byte, deliveryID, createdAt string) error {
	if id == "" || symbol == "" || reason == "" || len(body) == 0 || deliveryID == "" {
		return fmt.Errorf("invalid pending signal")
	}
	_, err := s.db.Exec(`INSERT INTO pending_signals(id,symbol,reason,body,delivery_id,created_at,last_attempt) VALUES(?,?,?,?,?,?,?) ON CONFLICT(symbol,reason) DO UPDATE SET body=excluded.body,delivery_id=excluded.delivery_id,created_at=excluded.created_at`, id, symbol, reason, body, deliveryID, createdAt, "")
	return err
}

// GetPendingSignal retrieves the oldest unresolved signal for a symbol+reason pair.
func (s *Store) GetPendingSignal(symbol, reason string) (id string, body []byte, deliveryID string, err error) {
	err = s.db.QueryRow(`SELECT id,body,delivery_id FROM pending_signals WHERE symbol=? AND reason=?`, symbol, reason).Scan(&id, &body, &deliveryID)
	if err == sql.ErrNoRows {
		return "", nil, "", nil
	}
	return id, body, deliveryID, err
}

// DeletePendingSignal removes a successfully delivered signal.
func (s *Store) DeletePendingSignal(id string) error {
	_, err := s.db.Exec(`DELETE FROM pending_signals WHERE id=?`, id)
	return err
}

// UpdateSignalAttempt records the last attempt timestamp for a pending signal.
func (s *Store) UpdateSignalAttempt(id, attemptedAt string) error {
	_, err := s.db.Exec(`UPDATE pending_signals SET last_attempt=? WHERE id=?`, attemptedAt, id)
	return err
}

// SetDailyLock expires at the next UTC day; the manual Kill-Switch never expires.
func (s *Store) SetDailyLock() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO daily_lock(id,date) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET date=excluded.date`, time.Now().UTC().Format("2006-01-02")); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM grid_plan`); err != nil {
		return err
	}
	return tx.Commit()
}
