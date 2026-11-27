package main

import (
	"github.com/shopspring/decimal"
	"context"
	"errors"
	"testing"
	"time"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/venues"
)

type fakeVenue struct {
	probeErr   error
	account    venues.Account
	accountErr error
	orders     []venues.Order
	ordersErr  error
	name       string
	mutations  int
}

func (f *fakeVenue) Name() string {
	if f.name == "" {
		return "fake-demo"
	}
	return f.name
}
func (f *fakeVenue) Probe(context.Context) error { return f.probeErr }
func (f *fakeVenue) Account(context.Context) (venues.Account, error) {
	return f.account, f.accountErr
}
func (f *fakeVenue) OpenOrders(context.Context, string) ([]venues.Order, error) {
	return f.orders, f.ordersErr
}
func (f *fakeVenue) OrderByClientID(context.Context, string, string) (venues.Order, error) {
	return venues.Order{}, venues.ErrNoOrder
}
func (f *fakeVenue) Submit(context.Context, config.Config, models.SystemState, models.DailyMetrics, models.MarketSnapshot, models.AgentProposal, string) (venues.Ack, error) {
	f.mutations++
	return venues.Ack{}, errors.New("probe must not submit")
}
func (f *fakeVenue) CancelOrders(context.Context, string, []string) error {
	f.mutations++
	return nil
}
func (f *fakeVenue) ReducePosition(context.Context, models.Position) error {
	f.mutations++
	return nil
}
func (f *fakeVenue) ClosePosition(context.Context, models.Position) error {
	f.mutations++
	return nil
}

func builder(v venues.Venue, err error) func(config.Config) (venues.Venue, error) {
	return func(config.Config) (venues.Venue, error) { return v, err }
}

func demoConfig() config.Config {
	return config.Config{ExecutionMode: "okx-demo", Symbol: "BTC-USDT"}
}

func TestVenueProbeRejectsPaperMode(t *testing.T) {
	for _, mode := range []string{"", "paper"} {
		cfg := demoConfig()
		cfg.ExecutionMode = mode
		if _, err := runVenueProbe(context.Background(), cfg, nil, builder(&fakeVenue{}, nil)); err == nil {
			t.Fatalf("mode %q accepted", mode)
		}
	}
}

func TestVenueProbePropagatesFailures(t *testing.T) {
	cases := []struct {
		name string
		v    *fakeVenue
	}{
		{"build", &fakeVenue{}},
		{"probe", &fakeVenue{probeErr: errors.New("bad signature")}},
		{"account", &fakeVenue{accountErr: errors.New("balance down")}},
		{"orders", &fakeVenue{ordersErr: errors.New("orders down")}},
	}
	for _, tc := range cases {
		build := builder(tc.v, nil)
		if tc.name == "build" {
			build = builder(nil, errors.New("credential file must be owner-only (0600)"))
		}
		if _, err := runVenueProbe(context.Background(), demoConfig(), nil, build); err == nil {
			t.Fatalf("%s: error not propagated", tc.name)
		}
	}
}

func TestVenueProbeMatchesTrackedPosition(t *testing.T) {
	local := &models.Position{Symbol: "BTC-USDT", Side: "LONG", Size: decimal.RequireFromString("0.01"), EntryPrice: decimal.NewFromInt(100), StopLoss: decimal.NewFromInt(95), Status: "OPEN"}
	v := &fakeVenue{
		account: venues.Account{Equity: 1000, Available: 900, Positions: []venues.Position{{Symbol: "BTC-USDT", Side: "LONG", Size: 0.01, EntryPrice: 100}}},
		orders:  []venues.Order{{ID: "sl1", Symbol: "BTC-USDT", State: "OPEN", StopPrice: 95}},
	}
	probe, err := runVenueProbe(context.Background(), demoConfig(), local, builder(v, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !probe.Reconciliation.Healthy() || probe.Reconciliation.Status != "OK" {
		t.Fatalf("unexpected reconciliation: %+v", probe.Reconciliation)
	}
	if !probe.LocalPosition || probe.Equity != 1000 || len(probe.Positions) != 1 || len(probe.OpenOrders) != 1 {
		t.Fatalf("unexpected probe: %+v", probe)
	}
	if v.mutations != 0 {
		t.Fatalf("probe performed %d mutations", v.mutations)
	}
}

func TestVenueProbeFlagsUntrackedExposure(t *testing.T) {
	v := &fakeVenue{account: venues.Account{Equity: 1000, Positions: []venues.Position{{Symbol: "BTC-USDT", Side: "SHORT", Size: 0.02}}}}
	probe, err := runVenueProbe(context.Background(), demoConfig(), nil, builder(v, nil))
	if err != nil {
		t.Fatal(err)
	}
	if probe.Reconciliation.Healthy() || probe.Reconciliation.Status != "DRIFT" {
		t.Fatalf("untracked exposure not flagged: %+v", probe.Reconciliation)
	}
	if probe.LocalPosition {
		t.Fatal("reported a local position that does not exist")
	}
}

func TestVenueProbeEmptyAccount(t *testing.T) {
	v := &fakeVenue{account: venues.Account{Equity: 500}}
	probe, err := runVenueProbe(context.Background(), demoConfig(), nil, builder(v, nil))
	if err != nil {
		t.Fatal(err)
	}
	if probe.Reconciliation.Status != "EMPTY" || !probe.Reconciliation.Healthy() {
		t.Fatalf("unexpected reconciliation: %+v", probe.Reconciliation)
	}
}

func TestVenueProbeHonoursContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	v := &fakeVenue{probeErr: context.Canceled}
	if _, err := runVenueProbe(ctx, demoConfig(), nil, builder(v, nil)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation not propagated: %v", err)
	}
	if _, err := runVenueProbeTimed(context.Background(), demoConfig(), nil, builder(v, nil), time.Millisecond); err == nil {
		t.Fatal("timeout probe reported success")
	}
}
