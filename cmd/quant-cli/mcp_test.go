package main

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/engine"
	"quant-openbot-bot/internal/exchange"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/web"
)

func TestMCPToolsThroughGuardian(t *testing.T) {
	store, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	api := httptest.NewServer(web.New(engine.New(config.Config{Symbol: "BTC-USDC"}, store, exchange.NewPaperAdapter())))
	defer api.Close()
	t.Setenv("QUANT_API_URL", api.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := mcpServer().Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	list, err := cs.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 3 {
		t.Fatal(list, err)
	}
	for _, name := range []string{"quant_snapshot", "quant_panic"} {
		result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil || result.IsError {
			t.Fatal(result, err)
		}
	}
	state, err := store.GetState()
	if err != nil || !state.KillSwitchActive {
		t.Fatal(state, err)
	}
}
