// Command flashalpha is a command-line tool for the FlashAlpha options
// analytics API: gamma exposure (GEX) by strike, key dealer positioning levels
// (call wall, put wall, gamma flip) and Black-Scholes-Merton option Greeks.
//
// Install:
//
//	go install github.com/FlashAlpha-lab/flashalpha-go/cmd/flashalpha@latest
//
// Usage:
//
//	export FLASHALPHA_API_KEY=YOUR_API_KEY
//	flashalpha levels AAPL [--json]
//	flashalpha gex AAPL [--expiration next|YYYY-MM-DD] [--top N] [--json]
//	flashalpha greeks --spot S --strike K --dte D --sigma V [--type call|put] [--json]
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
