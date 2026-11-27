package execution

import "github.com/shopspring/decimal"

// dec converts a float64 to decimal.Decimal for precise financial arithmetic.
func dec(f float64) decimal.Decimal { return decimal.NewFromFloat(f) }

// number converts a decimal.Decimal back to float64 for API compatibility.
func number(d decimal.Decimal) float64 { return d.InexactFloat64() }