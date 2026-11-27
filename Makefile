.PHONY: build test run snapshot
build:
	go build -o bin/quant-engine ./cmd/engine
	go build -o bin/quant-cli ./cmd/quant-cli

test:
	go test -v ./...

run: build
	./bin/quant-engine

snapshot: build
	./bin/quant-cli snapshot

.PHONY: verify-core verify-engine verify
verify-core:
	go test -race ./internal/models ./internal/config ./internal/indicators ./internal/risk
	@echo "core verification passed"

verify-engine:
	go test -race ./internal/storage ./internal/exchange ./internal/engine
	@echo "engine verification passed"

verify: build
	go vet ./...
	go test -race -cover ./internal/...
	go test -race ./cmd/...
	@echo "verification passed"

.PHONY: verify-grid
verify-grid:
	go test -race ./internal/risk ./internal/engine ./internal/storage
	@echo "grid verification passed"

.PHONY: verify-performance verify-venues verify-mcp
verify-performance:
	go test -v -count=1 -run TestProcessingBudget ./internal/indicators
	@echo "performance verification passed"

verify-venues:
	go test -race -cover ./internal/venues/...
	@echo "venue contracts verification passed"

verify-mcp:
	go test -race -run TestMCPToolsThroughGuardian ./cmd/quant-cli
	@echo "mcp verification passed"

.PHONY: verify-backtest
verify-backtest:
	go test -race ./internal/backtest
	@echo "backtest verification passed"

.PHONY: verify-notify
verify-notify:
	go test -race ./internal/notify
	@echo "notification verification passed"

.PHONY: verify-execution
verify-execution:
	go test -race -cover ./internal/execution ./internal/venues/... ./internal/config
	go test -race -run TestVenueProbe ./cmd/quant-cli
	@echo "execution verification passed"
