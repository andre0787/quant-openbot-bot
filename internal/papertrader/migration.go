package papertrader

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

var validBookName = regexp.MustCompile("^[a-z0-9_-]+$")

// MergeIndependentBooks is for explicitly disjoint starting capital. If two
// files are snapshots of the same capital, they require manual reconciliation.
func MergeIndependentBooks(books map[string]*Portfolio, at time.Time) (*Portfolio, error) {
	if len(books) < 2 {
		return nil, fmt.Errorf("informe ao menos dois livros com capital independente")
	}
	merged := NewPortfolioAt(at)
	merged.InitialEquity, merged.CashBalance, merged.AllocatedMargin, merged.AllocatedDCAMargin = 0, 0, 0, 0
	merged.ConsumedSignals = make(map[string]time.Time)
	merged.MigratedBooks = make(map[string]Reconciliation)
	names := make([]string, 0, len(books))
	for name := range books {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		book := books[name]
		if !validBookName.MatchString(name) || book == nil || !positive(book.InitialEquity) {
			return nil, fmt.Errorf("livro inválido: %s", name)
		}
		if book.DeltaNeutral != nil {
			if merged.DeltaNeutral != nil {
				return nil, fmt.Errorf("mais de um livro delta-neutral exige reconciliação")
			}
			neutral := *book.DeltaNeutral
			merged.DeltaNeutral = &neutral
		}
		merged.InitialEquity = number(dec(merged.InitialEquity).Add(dec(book.InitialEquity)))
		merged.CashBalance = number(dec(merged.CashBalance).Add(dec(book.CashBalance)))
		merged.AllocatedMargin = number(dec(merged.AllocatedMargin).Add(dec(book.AllocatedMargin)))
		merged.AllocatedDCAMargin = number(dec(merged.AllocatedDCAMargin).Add(dec(book.AllocatedDCAMargin)))
		merged.KillSwitch = merged.KillSwitch || book.KillSwitch
		merged.MigratedBooks[name] = book.Reconcile()
		for origin, record := range book.MigratedBooks {
			merged.MigratedBooks[name+"/"+origin] = record
		}
		for key, ts := range book.ConsumedSignals {
			if ts.After(merged.ConsumedSignals[key]) {
				merged.ConsumedSignals[key] = ts.UTC()
			}
		}
		for key, pos := range book.Positions {
			if pos == nil {
				return nil, fmt.Errorf("posição inválida: %s/%s", name, key)
			}
			stored := *pos
			stored.ID = name + "/" + pos.ID
			stored.EntryTime = pos.EntryTime.UTC()
			positionKey := stored.Symbol
			if merged.Positions[positionKey] != nil {
				positionKey += "@" + name
			}
			if merged.Positions[positionKey] != nil {
				return nil, fmt.Errorf("colisão de posição: %s", positionKey)
			}
			merged.Positions[positionKey] = &stored
		}
		for _, trade := range book.ClosedTrades {
			if trade.PositionID == "" {
				trade.PositionID = trade.ID
			}
			trade.ID, trade.PositionID = name+"/"+trade.ID, name+"/"+trade.PositionID
			trade.EntryTime, trade.ExitTime = trade.EntryTime.UTC(), trade.ExitTime.UTC()
			merged.ClosedTrades = append(merged.ClosedTrades, trade)
		}
		for _, event := range book.CashEvents {
			event.ID = name + "/" + event.ID
			if event.PositionID != "" {
				event.PositionID = name + "/" + event.PositionID
			}
			merged.CashEvents = append(merged.CashEvents, event)
		}
		if len(book.Outbox) != 0 {
			return nil, fmt.Errorf("livro %s tem notificações pendentes; exporte ou conclua antes de migrar", name)
		}
	}
	sort.SliceStable(merged.ClosedTrades, func(i, j int) bool { return merged.ClosedTrades[i].ExitTime.Before(merged.ClosedTrades[j].ExitTime) })
	merged.markEquity()
	merged.DayEquityPeak = merged.CurrentEquity
	merged.DailyStats.StartingEquity = merged.CurrentEquity
	merged.rebuildDaily()
	merged.updateReconciliationFlag()
	return merged, nil
}

func MigrateIndependentFiles(destination string, sources map[string]string, at time.Time) (*Portfolio, error) {
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		return nil, fmt.Errorf("destino da migração deve ser um novo arquivo")
	}
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	books := make(map[string]*Portfolio, len(sources))
	var seen []os.FileInfo
	for _, book := range names {
		path := sources[book]
		data, info, err := readMigrationSource(path, seen)
		if err != nil {
			return nil, err
		}
		seen = append(seen, info)
		p, err := decodePortfolio(data, at)
		if err != nil {
			return nil, fmt.Errorf("origem %s: %w", book, err)
		}
		books[book] = p
	}
	merged, err := MergeIndependentBooks(books, at)
	if err != nil {
		return nil, err
	}
	if err := savePortfolioAt(destination, merged, at, true); err != nil {
		return nil, err
	}
	return merged, nil
}

func readMigrationSource(path string, seen []os.FileInfo) (data []byte, info os.FileInfo, err error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err = file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("origem não é arquivo regular: %s", path)
	}
	for _, previous := range seen {
		if os.SameFile(info, previous) {
			return nil, nil, fmt.Errorf("arquivo de origem duplicado: %s", path)
		}
	}
	data, err = io.ReadAll(file)
	return data, info, err
}

func (p *Portfolio) rebuildDaily() {
	stats := DailyStats{Date: p.DailyStats.Date, StartingEquity: p.DailyStats.StartingEquity}
	pnl := decimal.Zero
	for _, trade := range p.ClosedTrades {
		if trade.ExitTime.UTC().Format("2006-01-02") != stats.Date {
			continue
		}
		pnl = pnl.Add(dec(trade.PnL))
		stats.TradesCount++
		if trade.PnL > 0 {
			stats.Wins++
		} else {
			stats.Losses++
		}
	}
	for _, event := range p.CashEvents {
		if event.At.UTC().Format("2006-01-02") == stats.Date {
			pnl = pnl.Add(event.Amount)
		}
	}
	stats.RealizedPnL = number(pnl)
	p.DailyStats = stats
}
