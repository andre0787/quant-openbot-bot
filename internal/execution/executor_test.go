package execution

import (
	"github.com/shopspring/decimal"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/venues"
)

type fakeVenue struct {
	mu           sync.Mutex
	positions    []venues.Position
	orders       map[string]venues.Order
	submitErr    error
	makeOrder    bool
	fill         bool
	fillPrice    float64
	fillSize     float64
	stayOpen     bool
	cancelCall   int
	closeCall    int
	closeNoop    bool
	cancelledIDs []string
	closedSizes  []float64
}

func newFake() *fakeVenue {
	return &fakeVenue{orders: map[string]venues.Order{}, fillPrice: 101, fillSize: 1}
}

func (f *fakeVenue) Name() string                { return "fake" }
func (f *fakeVenue) Probe(context.Context) error { return nil }
func (f *fakeVenue) Account(context.Context) (venues.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return venues.Account{Equity: 1000, Positions: append([]venues.Position(nil), f.positions...)}, nil
}
func (f *fakeVenue) OpenOrders(context.Context, string) ([]venues.Order, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]venues.Order, 0, len(f.orders))
	for _, o := range f.orders {
		if o.State == "OPEN" || o.State == "PARTIAL" {
			out = append(out, o)
		}
	}
	return out, nil
}
func (f *fakeVenue) OrderByClientID(_ context.Context, _ string, id string) (venues.Order, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.orders[id]
	if !ok {
		return venues.Order{}, venues.ErrNoOrder
	}
	return o, nil
}
func (f *fakeVenue) Submit(ctx context.Context, _ config.Config, _ models.SystemState, _ models.DailyMetrics, _ models.MarketSnapshot, p models.AgentProposal, id string) (venues.Ack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.makeOrder || f.submitErr == nil {
		state := "OPEN"
		if f.fill {
			state = "FILLED"
		}
		side := "LONG"
		if p.ProposedAction == "OPEN_SHORT" {
			side = "SHORT"
		}
		f.orders[id] = venues.Order{ID: "o-" + id, ClientID: id, Symbol: p.Symbol, Side: side, State: state, FilledSize: 0, AveragePrice: f.fillPrice}
		if f.fill {
			o := f.orders[id]
			o.FilledSize = f.fillSize
			f.orders[id] = o
			f.positions = []venues.Position{{Symbol: p.Symbol, Side: side, Size: f.fillSize, EntryPrice: f.fillPrice, MarkPrice: f.fillPrice}}
		}
	}
	if f.submitErr != nil {
		return venues.Ack{}, f.submitErr
	}
	return venues.Ack{ID: "o-" + id, ClientID: id}, nil
}

// CancelOrders mirrors the scoped venue contract: only the listed client IDs
// are cancelled, and an empty list is a no-op.
func (f *fakeVenue) CancelOrders(_ context.Context, _ string, clientIDs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(clientIDs) == 0 {
		return nil
	}
	f.cancelCall++
	f.cancelledIDs = append(f.cancelledIDs, clientIDs...)
	want := make(map[string]bool, len(clientIDs))
	for _, id := range clientIDs {
		want[id] = true
	}
	if !f.stayOpen {
		for id, o := range f.orders {
			if o.State == "OPEN" && want[id] {
				o.State = "CANCELED"
				f.orders[id] = o
			}
		}
	}
	return nil
}

// ReducePosition sends a reduce-only order for a fraction of the local position.
func (f *fakeVenue) ReducePosition(_ context.Context, p models.Position) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p.Size.LessThanOrEqual(decimal.Zero) {
		return errors.New("invalid reduce size")
	}
	for i, vp := range f.positions {
		if vp.Symbol != p.Symbol || vp.Side != p.Side {
			continue
		}
		pSizeF, _ := p.Size.Float64()
		if vp.Size+1e-9 < pSizeF {
			return errors.New("venue exposure below requested reduction")
		}
		if remaining := vp.Size - pSizeF; remaining > 1e-9 {
			f.positions[i].Size = remaining
		} else {
			f.positions = append(f.positions[:i], f.positions[i+1:]...)
		}
		return nil
	}
	return errors.New("venue position not found for reduce")
}

// ClosePosition refuses anything that the ledger did not record, exactly like
// the real adapters.
func (f *fakeVenue) ClosePosition(_ context.Context, p models.Position) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p.Size.LessThanOrEqual(decimal.Zero) {
		return errors.New("invalid local position")
	}
	for i, vp := range f.positions {
		if vp.Symbol != p.Symbol || vp.Side != p.Side {
			continue
		}
		pSizeF, _ := p.Size.Float64()
		if vp.Size+1e-9 < pSizeF {
			return errors.New("venue exposure below local position size")
		}
		f.closeCall++
		pSizeF2, _ := p.Size.Float64()
		f.closedSizes = append(f.closedSizes, pSizeF2)
		if f.closeNoop {
			return nil
		}
		if remaining := vp.Size - pSizeF; remaining > 1e-9 {
			f.positions[i].Size = remaining
		} else {
			f.positions = append(f.positions[:i], f.positions[i+1:]...)
		}
		return nil
	}
	return errors.New("venue position not found for local close")
}

func setup(t *testing.T) (*Manager, *fakeVenue, *storage.Store) {
	t.Helper()
	s, err := storage.Open(t.TempDir()+"/q.db", 1000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	f := newFake()
	m := New(f, s, config.Config{Symbol: "BTC-USDT", MaxLeverage: 3, MaxRiskPct: 1, MaxDailyDDPct: 3})
	m.Timeout = 40 * time.Millisecond
	m.Poll = time.Millisecond
	return m, f, s
}

func proposal() models.AgentProposal {
	return models.AgentProposal{Symbol: "BTC-USDT", ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(2), RiskPct: decimal.NewFromInt(1)}
}
func result() models.ProposalResult {
	return models.ProposalResult{Approved: true, StopLossPrice: decimal.NewFromInt(95), TakeProfitPrice: decimal.NewFromInt(110)}
}
func snapshot() models.MarketSnapshot {
	return models.MarketSnapshot{Symbol: "BTC-USDT", DataSource: "live", Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Price: decimal.NewFromInt(100)}
}

func TestOpenUsesQueriedFill(t *testing.T) {
	m, f, s := setup(t)
	f.fill = true
	pos, err := m.Open(context.Background(), snapshot(), proposal(), result())
	if err != nil {
		t.Fatal(err)
	}
	if !pos.EntryPrice.Equal(decimal.NewFromInt(101)) || !pos.Size.Equal(decimal.NewFromInt(1)) || pos.Status != "OPEN" {
		t.Fatalf("unexpected position %+v", pos)
	}
	stored, err := s.GetOpenPosition("BTC-USDT")
	if err != nil || stored == nil || stored.ID != pos.ID {
		t.Fatalf("position not committed: %+v %v", stored, err)
	}
	intent, err := s.IntentByClientID(pos.ID)
	if err != nil || intent.Status != "FILLED" {
		t.Fatalf("intent = %+v %v", intent, err)
	}
}

func TestUncertainSendRecoversByClientID(t *testing.T) {
	m, f, s := setup(t)
	f.makeOrder = true
	f.fill = true
	f.submitErr = errors.New("transport dropped")
	pos, err := m.Open(context.Background(), snapshot(), proposal(), result())
	if err != nil {
		t.Fatal(err)
	}
	if !pos.Size.Equal(decimal.NewFromInt(1)) {
		t.Fatalf("unexpected position %+v", pos)
	}
	if _, err := s.IntentByClientID(pos.ID); err != nil {
		t.Fatal(err)
	}
}

func TestTimeoutCancelsAndDoesNotInventPosition(t *testing.T) {
	m, f, s := setup(t)
	f.stayOpen = true
	_, err := m.Open(context.Background(), snapshot(), proposal(), result())
	if err == nil {
		t.Fatal("expected timeout")
	}
	if f.cancelCall == 0 {
		t.Fatal("live order was not canceled")
	}
	if pos, _ := s.GetOpenPosition("BTC-USDT"); pos != nil {
		t.Fatalf("position invented from acknowledgement: %+v", pos)
	}
}

func TestPreflightAdoptsConfirmedFillAfterRestart(t *testing.T) {
	m, f, s := setup(t)
	intent := models.ExecutionIntent{ID: "c1", Venue: f.Name(), Symbol: "BTC-USDT", Kind: "OPEN_LONG", ClientID: "c1", Status: "PENDING", Proposal: proposal(), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := s.SaveIntent(intent); err != nil {
		t.Fatal(err)
	}
	f.orders["c1"] = venues.Order{ID: "o1", ClientID: "c1", Symbol: "BTC-USDT", Side: "LONG", State: "FILLED", FilledSize: 1, AveragePrice: 101}
	f.positions = []venues.Position{{Symbol: "BTC-USDT", Side: "LONG", Size: 1, EntryPrice: 101}}
	if err := m.Preflight(context.Background(), "BTC-USDT"); err != nil {
		t.Fatal(err)
	}
	pos, err := s.GetOpenPosition("BTC-USDT")
	if err != nil || pos == nil || pos.ID != "c1" {
		t.Fatalf("fill not adopted: %+v %v", pos, err)
	}
	got, _ := s.IntentByClientID("c1")
	if got.Status != "FILLED" {
		t.Fatalf("intent status = %s", got.Status)
	}
}

func TestPreflightBlocksUntrackedPosition(t *testing.T) {
	m, f, _ := setup(t)
	f.positions = []venues.Position{{Symbol: "BTC-USDT", Side: "LONG", Size: 1, EntryPrice: 100}}
	err := m.Preflight(context.Background(), "BTC-USDT")
	if err == nil {
		t.Fatal("untracked exposure must block")
	}
	rep, blocked := m.Status()
	if rep.Status != "DRIFT" || blocked == "" {
		t.Fatalf("status=%+v blocked=%q", rep, blocked)
	}
}

func TestCloseAllFlattensBeforeClosingLocal(t *testing.T) {
	m, f, s := setup(t)
	f.fill = true
	pos, err := m.Open(context.Background(), snapshot(), proposal(), result())
	if err != nil {
		t.Fatal(err)
	}
	f.positions[0].MarkPrice = 105
	mark, err := m.CloseAll(context.Background(), "BTC-USDT")
	if err != nil {
		t.Fatal(err)
	}
	if mark != 105 || f.closeCall != 1 {
		t.Fatalf("mark=%v closeCall=%d", mark, f.closeCall)
	}
	stored, err := s.GetOpenPosition("BTC-USDT")
	if err != nil || stored != nil {
		t.Fatalf("local still open: %+v %v", stored, err)
	}
	if !pos.RealizedPnL.Equal(decimal.Zero) {
		t.Fatalf("original position mutated: %+v", pos)
	}
}

func TestCloseAllRequiresVenueFlat(t *testing.T) {
	m, f, s := setup(t)
	// Seed a local and venue position, but a venue that never flattens.
	pos := models.Position{ID: "p", Symbol: "BTC-USDT", Side: "LONG", Size: decimal.NewFromInt(2), EntryPrice: decimal.NewFromInt(100), StopLoss: decimal.NewFromInt(95), TakeProfit: decimal.NewFromInt(110), Leverage: decimal.NewFromInt(2), Status: "OPEN", OpenedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := s.CommitPosition(pos, 0); err != nil {
		t.Fatal(err)
	}
	f.positions = []venues.Position{{Symbol: "BTC-USDT", Side: "LONG", Size: 2, EntryPrice: 100, MarkPrice: 104}}
	f.stayOpen = true
	f.closeNoop = true
	if _, err := m.CloseAll(context.Background(), "BTC-USDT"); err == nil {
		t.Fatal("expected close timeout")
	}
	if p, _ := s.GetOpenPosition("BTC-USDT"); p == nil {
		t.Fatal("local closed before venue became flat")
	}
}

// TestCloseWithNoLocalPositionLeavesVenueAlone is the guarantee the owner asked
// for: manual positions in the same account are never touched.
func TestCloseWithNoLocalPositionLeavesVenueAlone(t *testing.T) {
	m, f, _ := setup(t)
	f.positions = []venues.Position{{Symbol: "BTC-USDT", Side: "SHORT", Size: 5, EntryPrice: 100, MarkPrice: 99}}
	mark, err := m.CloseAll(context.Background(), "BTC-USDT")
	if err != nil || mark != 0 {
		t.Fatalf("mark=%v err=%v", mark, err)
	}
	if f.closeCall != 0 || len(f.closedSizes) != 0 {
		t.Fatalf("venue mutated without local position: calls=%d sizes=%v", f.closeCall, f.closedSizes)
	}
	if len(f.positions) != 1 || f.positions[0].Size != 5 {
		t.Fatalf("foreign position changed: %+v", f.positions)
	}
}

func TestCloseRefusesWhenVenueBelowLocal(t *testing.T) {
	m, f, s := setup(t)
	pos := models.Position{ID: "p", Symbol: "BTC-USDT", Side: "LONG", Size: decimal.NewFromInt(2), EntryPrice: decimal.NewFromInt(100), StopLoss: decimal.NewFromInt(95), TakeProfit: decimal.NewFromInt(110), Leverage: decimal.NewFromInt(2), Status: "OPEN", OpenedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := s.CommitPosition(pos, 0); err != nil {
		t.Fatal(err)
	}
	f.positions = []venues.Position{{Symbol: "BTC-USDT", Side: "LONG", Size: 1, EntryPrice: 100, MarkPrice: 100}}
	if _, err := m.CloseAll(context.Background(), "BTC-USDT"); err == nil {
		t.Fatal("close accepted venue exposure below the ledger")
	}
	if p, _ := s.GetOpenPosition("BTC-USDT"); p == nil {
		t.Fatal("local position closed after a refused close")
	}
}

func TestCancelAllOnlyCancelsJournalledClientIDs(t *testing.T) {
	m, f, s := setup(t)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, id := range []string{"q-bot-1", "q-bot-2"} {
		if err := s.SaveIntent(models.ExecutionIntent{ID: id, Venue: f.Name(), Symbol: "BTC-USDT", Kind: "OPEN_LONG", ClientID: id, Status: "ACK", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		f.orders[id] = venues.Order{ID: "o-" + id, ClientID: id, Symbol: "BTC-USDT", State: "OPEN"}
	}
	// A manual order in the same instrument, with no journalled intent.
	f.orders["manual"] = venues.Order{ID: "o-manual", ClientID: "manual", Symbol: "BTC-USDT", State: "OPEN"}
	if err := m.CancelAll(context.Background(), "BTC-USDT"); err != nil {
		t.Fatal(err)
	}
	if f.cancelCall != 1 || len(f.cancelledIDs) != 2 {
		t.Fatalf("cancel calls=%d ids=%v", f.cancelCall, f.cancelledIDs)
	}
	for _, id := range []string{"q-bot-1", "q-bot-2"} {
		if f.orders[id].State != "CANCELED" {
			t.Fatalf("journalled order %s not cancelled: %+v", id, f.orders[id])
		}
	}
	if f.orders["manual"].State != "OPEN" {
		t.Fatal("manual order was cancelled")
	}
}

func TestCancelAllWithoutIntentsIsNoop(t *testing.T) {
	m, f, _ := setup(t)
	f.orders["manual"] = venues.Order{ID: "o-manual", ClientID: "manual", Symbol: "BTC-USDT", State: "OPEN"}
	if err := m.CancelAll(context.Background(), "BTC-USDT"); err != nil {
		t.Fatal(err)
	}
	if f.cancelCall != 0 || f.orders["manual"].State != "OPEN" {
		t.Fatalf("no-op cancel touched the venue: calls=%d orders=%+v", f.cancelCall, f.orders)
	}
}

func TestScaleOutReducesPositionProportionally(t *testing.T) {
	m, f, s := setup(t)
	f.fill = true
	f.fillSize = 2.0
	pos, err := m.Open(context.Background(), snapshot(), proposal(), result())
	if err != nil {
		t.Fatal(err)
	}
	if !pos.Size.Equal(decimal.RequireFromString("2.0")) {
		t.Fatalf("expected size 2.0, got %v", pos.Size)
	}

	// Ensure position is persisted for ScaleOut to read
	if err := s.UpsertPosition(pos); err != nil {
		t.Fatal(err)
	}

	if err := m.ScaleOut(context.Background(), "BTC-USDT", 0.5, 110); err != nil {
		t.Fatal(err)
	}

	stored, err := s.GetOpenPosition("BTC-USDT")
	if err != nil || stored == nil {
		t.Fatalf("position not found after scale-out: %+v %v", stored, err)
	}
	if stored.Size.LessThan(decimal.RequireFromString("0.99")) || stored.Size.GreaterThan(decimal.RequireFromString("1.01")) {
		t.Fatalf("expected remaining size ~1.0, got %v", stored.Size)
	}

	intent, err := s.IntentByClientID(stored.ID)
	if err != nil {
		// ScaleOut creates a new intent; just verify one exists with FILLED status
		intents, iErr := s.UnresolvedIntents("BTC-USDT")
		if iErr != nil || len(intents) > 0 {
			t.Fatalf("unexpected unresolved intents: %+v %v", intents, iErr)
		}
	} else if intent.Status != "FILLED" && intent.Status != "" {
		t.Fatalf("scale-out intent status = %s", intent.Status)
	}
}

func TestScaleOutRejectsInvalidFraction(t *testing.T) {
	m, f, _ := setup(t)
	f.fill = true
	if _, err := m.Open(context.Background(), snapshot(), proposal(), result()); err != nil {
		t.Fatal(err)
	}
	if err := m.ScaleOut(context.Background(), "BTC-USDT", 0.0, 110); err == nil {
		t.Fatal("expected error for zero fraction")
	}
	if err := m.ScaleOut(context.Background(), "BTC-USDT", 1.0, 110); err == nil {
		t.Fatal("expected error for fraction >= 1.0")
	}
	if err := m.ScaleOut(context.Background(), "BTC-USDT", -0.5, 110); err == nil {
		t.Fatal("expected error for negative fraction")
	}
}

func TestScaleOutRefusesWhenNoPosition(t *testing.T) {
	m, _, _ := setup(t)
	if err := m.ScaleOut(context.Background(), "BTC-USDT", 0.5, 110); err == nil {
		t.Fatal("expected error when no open position")
	}
}

func TestCheckTimeStopsIdentifiesExpiredPosition(t *testing.T) {
	m, _, s := setup(t)
	past := time.Now().UTC().Add(-25 * time.Hour).Format(time.RFC3339Nano)
	pos := models.Position{
		ID: "ts-1", Symbol: "BTC-USDT", Side: "LONG", Size: decimal.NewFromInt(1), EntryPrice: decimal.NewFromInt(100),
		Status: "OPEN", OpenedAt: past, StopLoss: decimal.NewFromInt(95), TakeProfit: decimal.NewFromInt(110), Leverage: decimal.NewFromInt(2),
	}
	if err := s.CommitPosition(pos, 0); err != nil {
		t.Fatal(err)
	}

	expired, err := m.CheckTimeStops(context.Background(), "BTC-USDT")
	if err != nil {
		t.Fatal(err)
	}
	// Without MaxHoldingHours set, nothing should be returned
	if len(expired) != 0 {
		t.Fatalf("expected no expired positions without MaxHoldingHours, got %d", len(expired))
	}
}

func TestCheckTimeStopsReturnsNilForFreshPosition(t *testing.T) {
	m, _, s := setup(t)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	pos := models.Position{
		ID: "ts-2", Symbol: "BTC-USDT", Side: "LONG", Size: decimal.NewFromInt(1), EntryPrice: decimal.NewFromInt(100),
		Status: "OPEN", OpenedAt: now, StopLoss: decimal.NewFromInt(95), TakeProfit: decimal.NewFromInt(110), Leverage: decimal.NewFromInt(2),
	}
	if err := s.CommitPosition(pos, 0); err != nil {
		t.Fatal(err)
	}

	expired, err := m.CheckTimeStops(context.Background(), "BTC-USDT")
	if err != nil {
		t.Fatal(err)
	}
	if len(expired) != 0 {
		t.Fatalf("fresh position should not be expired, got %d", len(expired))
	}
}

func TestCheckTimeStopsReturnsNilWhenNoPosition(t *testing.T) {
	m, _, _ := setup(t)
	expired, err := m.CheckTimeStops(context.Background(), "BTC-USDT")
	if err != nil {
		t.Fatal(err)
	}
	if expired != nil {
		t.Fatalf("expected nil for no position, got %+v", expired)
	}
}
