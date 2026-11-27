package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/execution"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/venues"
)

// probeTimeout bounds every authenticated read of one diagnostic run.
const probeTimeout = 15 * time.Second

// venueProbe is the read-only authenticated check of one venue account. It
// never submits, cancels or closes anything: the daemon owns those mutations.
type venueProbe struct {
	Venue          string            `json:"venue"`
	Mode           string            `json:"mode"`
	Symbol         string            `json:"symbol"`
	Equity         float64           `json:"equity"`
	Available      float64           `json:"available"`
	Positions      []venues.Position `json:"positions"`
	OpenOrders     []venues.Order    `json:"open_orders"`
	LocalPosition  bool              `json:"local_position_tracked"`
	Reconciliation venues.Report     `json:"reconciliation"`
}

// runVenueProbe builds the configured venue, verifies credentials, reads the
// account and the open orders, and reconciles them against the paper ledger.
func runVenueProbe(ctx context.Context, cfg config.Config, local *models.Position, build func(config.Config) (venues.Venue, error)) (venueProbe, error) {
	return runVenueProbeTimed(ctx, cfg, local, build, probeTimeout)
}

func runVenueProbeTimed(ctx context.Context, cfg config.Config, local *models.Position, build func(config.Config) (venues.Venue, error), timeout time.Duration) (venueProbe, error) {
	if cfg.ExecutionMode == "" || cfg.ExecutionMode == "paper" {
		return venueProbe{}, errors.New("EXECUTION_MODE=paper has no authenticated venue; set okx-demo or lighter-testnet")
	}
	venue, err := build(cfg)
	if err != nil {
		return venueProbe{}, err
	}
	if venue == nil {
		return venueProbe{}, errors.New("venue is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := venue.Probe(ctx); err != nil {
		return venueProbe{}, fmt.Errorf("authentication probe: %w", err)
	}
	acct, err := venue.Account(ctx)
	if err != nil {
		return venueProbe{}, fmt.Errorf("account: %w", err)
	}
	orders, err := venue.OpenOrders(ctx, cfg.Symbol)
	if err != nil {
		return venueProbe{}, fmt.Errorf("open orders: %w", err)
	}
	tracked := local
	if tracked != nil && tracked.Status != "OPEN" {
		tracked = nil
	}
	return venueProbe{
		Venue:          venue.Name(),
		Mode:           cfg.ExecutionMode,
		Symbol:         cfg.Symbol,
		Equity:         acct.Equity,
		Available:      acct.Available,
		Positions:      acct.Positions,
		OpenOrders:     orders,
		LocalPosition:  tracked != nil,
		Reconciliation: venues.Reconcile(tracked, acct, orders),
	}, nil
}

// venueProbeCommand reads the same configuration as the daemon, so a passing
// probe proves the daemon will authenticate with the same credentials file.
func venueProbeCommand(ctx context.Context, out io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var local *models.Position
	if _, statErr := os.Stat(cfg.DBPath); statErr == nil {
		store, err := storage.Open(cfg.DBPath, cfg.InitialEquity)
		if err != nil {
			return err
		}
		defer store.Close()
		local, err = store.GetOpenPosition(cfg.Symbol)
		if err != nil {
			return err
		}
	}
	probe, err := runVenueProbe(ctx, cfg, local, execution.Build)
	if err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(probe, "", "  ")
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, string(encoded)); err != nil {
		return err
	}
	if !probe.Reconciliation.Healthy() {
		return fmt.Errorf("reconciliation %s: %v", probe.Reconciliation.Status, probe.Reconciliation.Issues)
	}
	return nil
}
