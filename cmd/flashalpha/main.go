// Command flashalpha is a command-line tool for the FlashAlpha options
// analytics API: gamma exposure (GEX) by strike, key dealer positioning levels
// (call wall, put wall, gamma flip), Black-Scholes-Merton option Greeks and
// implied volatility, max pain, stock quotes (bid, ask, mid), the listed option
// expirations of an options chain with their strike counts, and the account's
// daily request quota.
//
// Install:
//
//	go install github.com/FlashAlpha-lab/flashalpha-go/cmd/flashalpha@latest
//
// Usage:
//
//	export FLASHALPHA_API_KEY=YOUR_API_KEY
//	flashalpha quote AAPL [--json]
//	flashalpha expirations AAPL [--all] [--json]
//	flashalpha levels AAPL [--json]
//	flashalpha gex AAPL [--expiration next|YYYY-MM-DD] [--top N] [--json]
//	flashalpha greeks --spot S --strike K --dte D --sigma V [--type call|put] [--json]
//	flashalpha iv --spot S --strike K --dte D --price P [--type call|put] [--json]
//	flashalpha account [--json]
//	flashalpha maxpain AAPL [--expiration YYYY-MM-DD] [--json]   (Basic plan)
//	flashalpha version
//
// The API key is read only from the FLASHALPHA_API_KEY environment variable.
// Exit codes: 0 on success, 1 on an API or network error, 2 on a usage error.
//
// Docs: https://flashalpha.com/docs
package main

import (
	"os"
	// Embed the time zone database so the America/New_York date works on
	// systems without one (Windows).
	_ "time/tzdata"

	flashalpha "github.com/FlashAlpha-lab/flashalpha-go"
)

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, flashalpha.NewClient, os.Stdout, os.Stderr))
}
