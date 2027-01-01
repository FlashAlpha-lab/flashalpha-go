package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	flashalpha "github.com/FlashAlpha-lab/flashalpha-go"
)

// version is the flashalpha-go release this command ships in.
const version = "1.9.0"

// Exit codes.
const (
	exitOK    = 0 // success
	exitAPI   = 1 // API or network error
	exitUsage = 2 // usage error, including a missing API key
)

// keyEnv is the only place the command reads the API key from.
const keyEnv = "FLASHALPHA_API_KEY"

// now returns the current time. Tests replace it with a fixed clock.
var now = time.Now

const usageText = `flashalpha - options analytics from the command line: gamma exposure (GEX),
key dealer positioning levels (call wall, put wall, gamma flip), BSM option Greeks,
implied volatility (IV), max pain, stock quotes, option expirations (options chain
metadata) and your account's daily quota.

Usage:
  flashalpha quote SYMBOL [--json]
  flashalpha expirations SYMBOL [--all] [--json]
  flashalpha levels SYMBOL [--json]
  flashalpha gex SYMBOL [--expiration next|YYYY-MM-DD] [--top N] [--json]
  flashalpha greeks --spot S --strike K --dte D --sigma V [--type call|put] [--json]
  flashalpha iv --spot S --strike K --dte D --price P [--type call|put] [--json]
  flashalpha account [--json]
  flashalpha maxpain SYMBOL [--expiration YYYY-MM-DD] [--json]
  flashalpha version

Commands:
  quote    Stock quote: bid, ask, mid and last update. Free plan.
  expirations
           Listed option expirations, earliest first, with the strike count of
           each, the next expiration (the first listed expiry after today's New
           York date) and the count. Shows 10; --all shows every one. Free plan.
  levels   Key levels: spot, call wall, put wall, gamma flip, max positive and
           negative gamma, highest open interest strike. Free plan.
  gex      Gamma exposure for one expiry: net GEX, gamma flip and the top N
           strikes by |net GEX|. --expiration next (the default) picks the first
           listed expiry after today's New York date. Free plan for stocks.
  greeks   Black-Scholes-Merton price and Greeks for one option. Free plan.
  iv       Black-Scholes-Merton implied volatility from an option price, as a
           decimal and as a percent. Free plan.
  account  Your plan, daily request limit, requests used today, requests
           remaining and when the quota resets. Free plan.
  maxpain  Max pain strike, distance from spot, put/call open interest ratio,
           pin probability, dealer alignment with gamma flip, call wall and put
           wall, and up to 5 expiries. Basic plan.
  version  Print the version.

  --json prints the API response as indented JSON. account --json leaves out
  email and user_id; maxpain --json leaves out signal and the alignment
  description. expirations --json prints symbol, next_expiration (null when
  there is none), expirations (expiration and strike_count, earliest first) and
  expiration_count.

The API key is read from FLASHALPHA_API_KEY:
  export FLASHALPHA_API_KEY=YOUR_API_KEY
A Free key covers stocks such as AAPL. ETFs such as SPY and QQQ, and indexes, need Basic.
Get a key at https://flashalpha.com - docs at https://flashalpha.com/docs

Exit codes: 0 success, 1 API or network error, 2 usage error.
`

var commandUsage = map[string]string{
	"quote":       "flashalpha quote SYMBOL [--json]",
	"expirations": "flashalpha expirations SYMBOL [--all] [--json]",
	"levels":      "flashalpha levels SYMBOL [--json]",
	"gex":         "flashalpha gex SYMBOL [--expiration next|YYYY-MM-DD] [--top N] [--json]",
	"greeks":      "flashalpha greeks --spot S --strike K --dte D --sigma V [--type call|put] [--json]",
	"iv":          "flashalpha iv --spot S --strike K --dte D --price P [--type call|put] [--json]",
	"account":     "flashalpha account [--json]",
	"maxpain":     "flashalpha maxpain SYMBOL [--expiration YYYY-MM-DD] [--json]",
}

// symbolPlans names the plans that cover a symbol the Free plan does not, on
// an endpoint that is itself Free (quote, expirations). It is shown as the
// required plan when a 403 body does not name one.
const symbolPlans = "Basic or higher for ETF and index symbols, Growth or higher for futures (=F)"

// expirationsShown is how many expirations the expirations command prints
// without --all.
const expirationsShown = 10

// quoteNote explains the quote fields (from the API reference).
const quoteNote = "Note: mid is (bid + ask) / 2, and lastPrice equals mid on this path (it is not a last-trade price). Outside trading hours the quote can be from an earlier session."

// maxPainPlan is the plan GET /v1/maxpain/{symbol} needs (Basic or higher). It
// is shown as the required plan when a 403 body does not name one.
const maxPainPlan = "Basic"

// futuresPlan is the plan live CME futures data (symbols ending in =F) needs
// on every endpoint, max pain included.
const futuresPlan = "Growth"

// maxPainExpiries is the most per-expiry rows maxpain prints.
const maxPainExpiries = 5

// ivNotFound is printed when the API answers 422 to an IV request.
const ivNotFound = "the API could not determine IV: the price is outside the arbitrage-free range"

// action is a parsed command, ready to run against the API.
type action func(ctx context.Context, c *flashalpha.Client, w io.Writer) error

// run is the whole command-line program. It reads the API key through getenv,
// builds the client with newClient, writes to stdout and stderr, and returns
// the process exit code. Nothing it writes ever contains the API key.
func run(args []string, getenv func(string) string, newClient func(key string) *flashalpha.Client, stdout, stderr io.Writer) int {
	key := strings.TrimSpace(getenv(keyEnv))
	out := &redactWriter{w: stdout, key: key}
	errw := &redactWriter{w: stderr, key: key}

	if len(args) == 0 {
		fmt.Fprint(errw, usageText)
		return exitUsage
	}

	cmd, rest := args[0], args[1:]
	var act action
	var err error
	switch cmd {
	case "help", "-h", "-help", "--help":
		fmt.Fprint(out, usageText)
		return finish(out, errw)
	case "version", "-version", "--version":
		if len(rest) > 0 {
			fmt.Fprintf(errw, "flashalpha version: unexpected argument %q\n", rest[0])
			return exitUsage
		}
		fmt.Fprintf(out, "flashalpha %s (flashalpha-go)\n", version)
		return finish(out, errw)
	case "quote":
		act, err = parseQuote(rest)
	case "expirations":
		act, err = parseExpirations(rest)
	case "levels":
		act, err = parseLevels(rest)
	case "gex":
		act, err = parseGex(rest)
	case "greeks":
		act, err = parseGreeks(rest)
	case "iv":
		act, err = parseIV(rest)
	case "account":
		act, err = parseAccount(rest)
	case "maxpain":
		act, err = parseMaxPain(rest)
	default:
		fmt.Fprintf(errw, "flashalpha: unknown command %q\n\n%s", cmd, usageText)
		return exitUsage
	}

	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintf(out, "usage: %s\n", commandUsage[cmd])
		return finish(out, errw)
	}
	if err != nil {
		fmt.Fprintf(errw, "flashalpha %s: %v\nusage: %s\n", cmd, err, commandUsage[cmd])
		return exitUsage
	}

	if key == "" {
		fmt.Fprintf(errw, "flashalpha: %s is not set. Set it to your FlashAlpha API key:\n"+
			"  export %s=YOUR_API_KEY\n"+
			"Get a free key at https://flashalpha.com\n", keyEnv, keyEnv)
		return exitUsage
	}

	if err := act(context.Background(), newClient(key), out); err != nil {
		printError(errw, err)
		return exitAPI
	}
	return finish(out, errw)
}

// finish returns exitOK, or exitAPI when writing to stdout failed: a partial
// report must not look like a success to a script or cron job.
func finish(out, errw *redactWriter) int {
	if out.err != nil {
		fmt.Fprintf(errw, "flashalpha: write output: %v\n", out.err)
		return exitAPI
	}
	return exitOK
}

// ── argument parsing ─────────────────────────────────────────────────────────

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // run prints the errors itself
	fs.Usage = func() {}
	return fs
}

// parseArgs parses flags that may come before or after the positional
// arguments (for example both "levels --json AAPL" and "levels AAPL --json")
// and returns the positional arguments in order.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// oneSymbol checks that exactly one SYMBOL was given and returns it in upper case.
func oneSymbol(positional []string) (string, error) {
	if len(positional) == 0 {
		return "", errors.New("missing SYMBOL")
	}
	if len(positional) > 1 {
		return "", fmt.Errorf("expected one SYMBOL, got %d arguments", len(positional))
	}
	sym := strings.ToUpper(strings.TrimSpace(positional[0]))
	// "." and ".." are path segments, not symbols: they would change the
	// request path.
	if sym == "" || strings.ContainsAny(sym, " \t\r\n/?#") || strings.Trim(sym, ".") == "" {
		return "", fmt.Errorf("invalid SYMBOL %q", positional[0])
	}
	return sym, nil
}

func parseQuote(args []string) (action, error) {
	fs := newFlagSet("quote")
	asJSON := fs.Bool("json", false, "print the API response as JSON")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	sym, err := oneSymbol(positional)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, c *flashalpha.Client, w io.Writer) error {
		return runQuote(ctx, c, w, sym, *asJSON)
	}, nil
}

func parseExpirations(args []string) (action, error) {
	fs := newFlagSet("expirations")
	asJSON := fs.Bool("json", false, "print the expirations as JSON")
	all := fs.Bool("all", false, "list every expiration, not only the first 10")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	sym, err := oneSymbol(positional)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, c *flashalpha.Client, w io.Writer) error {
		return runExpirations(ctx, c, w, sym, *all, *asJSON)
	}, nil
}

func parseLevels(args []string) (action, error) {
	fs := newFlagSet("levels")
	asJSON := fs.Bool("json", false, "print the API response as JSON")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	sym, err := oneSymbol(positional)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, c *flashalpha.Client, w io.Writer) error {
		return runLevels(ctx, c, w, sym, *asJSON)
	}, nil
}

func parseGex(args []string) (action, error) {
	fs := newFlagSet("gex")
	asJSON := fs.Bool("json", false, "print the API response as JSON")
	expiration := fs.String("expiration", "next", "next or YYYY-MM-DD")
	top := fs.Int("top", 10, "number of strikes to show")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	sym, err := oneSymbol(positional)
	if err != nil {
		return nil, err
	}
	exp := strings.TrimSpace(*expiration)
	if exp != "next" {
		if _, err := time.Parse("2006-01-02", exp); err != nil {
			return nil, fmt.Errorf("--expiration must be next or a date as YYYY-MM-DD, got %q", *expiration)
		}
	}
	if *top < 1 {
		return nil, fmt.Errorf("--top must be 1 or more, got %d", *top)
	}
	n := *top
	return func(ctx context.Context, c *flashalpha.Client, w io.Writer) error {
		return runGex(ctx, c, w, sym, exp, n, *asJSON)
	}, nil
}

func parseGreeks(args []string) (action, error) {
	fs := newFlagSet("greeks")
	asJSON := fs.Bool("json", false, "print the API response as JSON")
	spot := fs.Float64("spot", 0, "underlying price")
	strike := fs.Float64("strike", 0, "strike price")
	dte := fs.Float64("dte", 0, "days to expiration")
	sigma := fs.Float64("sigma", 0, "annualized implied volatility as a decimal, 0.20 = 20%")
	typ := fs.String("type", "call", "call or put")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(positional) > 0 {
		return nil, fmt.Errorf("unexpected argument %q", positional[0])
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	for _, p := range []struct {
		name  string
		value float64
	}{{"spot", *spot}, {"strike", *strike}, {"dte", *dte}, {"sigma", *sigma}} {
		if !set[p.name] {
			return nil, fmt.Errorf("--%s is required", p.name)
		}
		if math.IsNaN(p.value) || math.IsInf(p.value, 0) || p.value <= 0 {
			return nil, fmt.Errorf("--%s must be a number above 0", p.name)
		}
	}
	t := strings.ToLower(strings.TrimSpace(*typ))
	if t != "call" && t != "put" {
		return nil, fmt.Errorf("--type must be call or put, got %q", *typ)
	}
	params := flashalpha.GreeksParams{Spot: *spot, Strike: *strike, DTE: *dte, Sigma: *sigma, Type: t}
	return func(ctx context.Context, c *flashalpha.Client, w io.Writer) error {
		return runGreeks(ctx, c, w, params, *asJSON)
	}, nil
}

func parseIV(args []string) (action, error) {
	fs := newFlagSet("iv")
	asJSON := fs.Bool("json", false, "print the API response as JSON")
	spot := fs.Float64("spot", 0, "underlying price")
	strike := fs.Float64("strike", 0, "strike price")
	dte := fs.Float64("dte", 0, "days to expiration")
	optPrice := fs.Float64("price", 0, "option price (mid)")
	typ := fs.String("type", "call", "call or put")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(positional) > 0 {
		return nil, fmt.Errorf("unexpected argument %q", positional[0])
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	for _, p := range []struct {
		name    string
		value   float64
		zeroOK  bool
		message string
	}{
		{"spot", *spot, false, "a number above 0"},
		{"strike", *strike, false, "a number above 0"},
		{"dte", *dte, true, "a number of 0 or more"},
		{"price", *optPrice, false, "a number above 0"},
	} {
		if !set[p.name] {
			return nil, fmt.Errorf("--%s is required", p.name)
		}
		bad := math.IsNaN(p.value) || math.IsInf(p.value, 0) || p.value < 0 || (p.value == 0 && !p.zeroOK)
		if bad {
			return nil, fmt.Errorf("--%s must be %s", p.name, p.message)
		}
	}
	t := strings.ToLower(strings.TrimSpace(*typ))
	if t != "call" && t != "put" {
		return nil, fmt.Errorf("--type must be call or put, got %q", *typ)
	}
	params := flashalpha.IVParams{Spot: *spot, Strike: *strike, DTE: *dte, Price: *optPrice, Type: t}
	return func(ctx context.Context, c *flashalpha.Client, w io.Writer) error {
		return runIV(ctx, c, w, params, *asJSON)
	}, nil
}

func parseAccount(args []string) (action, error) {
	fs := newFlagSet("account")
	asJSON := fs.Bool("json", false, "print the API response as JSON, without email and user_id")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(positional) > 0 {
		return nil, fmt.Errorf("unexpected argument %q", positional[0])
	}
	return func(ctx context.Context, c *flashalpha.Client, w io.Writer) error {
		return runAccount(ctx, c, w, *asJSON)
	}, nil
}

func parseMaxPain(args []string) (action, error) {
	fs := newFlagSet("maxpain")
	asJSON := fs.Bool("json", false, "print the API response as JSON, without signal and the alignment description")
	expiration := fs.String("expiration", "", "one expiry as YYYY-MM-DD; omit for the full chain")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	sym, err := oneSymbol(positional)
	if err != nil {
		return nil, err
	}
	exp := strings.TrimSpace(*expiration)
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["expiration"] {
		if _, err := time.Parse("2006-01-02", exp); err != nil {
			return nil, fmt.Errorf("--expiration must be a date as YYYY-MM-DD, got %q", *expiration)
		}
	}
	return func(ctx context.Context, c *flashalpha.Client, w io.Writer) error {
		return runMaxPain(ctx, c, w, sym, exp, *asJSON)
	}, nil
}

// ── commands ─────────────────────────────────────────────────────────────────

// nameSymbolPlan fills in the required plan of a 403 from a Free endpoint
// (quote, expirations) when the API does not name one: there the symbol, not
// the endpoint, needs the higher plan.
func nameSymbolPlan(err error, sym string) {
	var tier *flashalpha.TierRestrictedError
	if errors.As(err, &tier) && tier.RequiredPlan == "" {
		tier.RequiredPlan = symbolPlans
		if strings.HasSuffix(sym, "=F") {
			tier.RequiredPlan = futuresPlan
		}
	}
}

// runQuote prints the stock quote of GET /stockquote/{ticker}. The text uses
// StockQuoteTyped; --json prints the API object as returned (StockQuote), so
// every field the API sends, endpoint_version and data_as_of included, is kept.
func runQuote(ctx context.Context, c *flashalpha.Client, w io.Writer, sym string, asJSON bool) error {
	if asJSON {
		raw, err := c.StockQuote(ctx, sym)
		nameSymbolPlan(err, sym)
		if err := checkResponse(raw, err); err != nil {
			return err
		}
		return writeJSON(w, raw)
	}
	q, err := c.StockQuoteTyped(ctx, sym)
	nameSymbolPlan(err, sym)
	if err != nil {
		return err
	}
	if q.Ticker == "" && q.Bid == nil && q.Ask == nil && q.Mid == nil && q.LastUpdate == nil {
		return errors.New("the API returned an empty or invalid response")
	}
	fmt.Fprintf(w, "Stock quote for %s\n", nonEmpty(q.Ticker, sym))
	row(w, "Bid", quotePrice(q.Bid))
	row(w, "Ask", quotePrice(q.Ask))
	row(w, "Mid", quotePrice(q.Mid))
	lastUpdate := "n/a"
	if q.LastUpdate != nil && *q.LastUpdate != "" {
		lastUpdate = *q.LastUpdate
	}
	row(w, "Last update", lastUpdate)
	fmt.Fprintln(w, quoteNote)
	return nil
}

// quotePrice formats a quote price with 2 to 4 decimals, e.g. 100.5 as
// "100.50" and 100.505 as "100.505".
func quotePrice(v *float64) string {
	if v == nil {
		return "n/a"
	}
	s := strings.TrimRight(strconv.FormatFloat(*v, 'f', 4, 64), "0")
	if decimals := len(s) - strings.IndexByte(s, '.') - 1; decimals < 2 {
		s += strings.Repeat("0", 2-decimals)
	}
	return s
}

// expirationRow is one listed expiration and how many strikes it lists.
type expirationRow struct {
	Expiration  string `json:"expiration"`
	StrikeCount int    `json:"strike_count"`
}

// expirationsView is what the expirations command prints, and its --json shape.
type expirationsView struct {
	Symbol string `json:"symbol"`
	// NextExpiration is the first listed expiry after today's New York date,
	// or nil (JSON null) when there is none.
	NextExpiration *string `json:"next_expiration"`
	// Expirations holds every listed expiration with a valid YYYY-MM-DD date,
	// earliest first.
	Expirations     []expirationRow `json:"expirations"`
	ExpirationCount int             `json:"expiration_count"`
}

// summarizeExpirations sorts the listed expirations (dropping any that is not
// a YYYY-MM-DD date) and picks the next one with nextExpiration, the same
// choice the gex command makes for --expiration next.
func summarizeExpirations(chain *flashalpha.OptionsResponse, sym, today string) expirationsView {
	rows := make([]expirationRow, 0, len(chain.Expirations))
	for _, e := range chain.Expirations {
		d := strings.TrimSpace(e.Expiration)
		if _, err := time.Parse("2006-01-02", d); err != nil {
			continue
		}
		rows = append(rows, expirationRow{Expiration: d, StrikeCount: len(e.Strikes)})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Expiration < rows[j].Expiration })
	view := expirationsView{Symbol: nonEmpty(chain.Symbol, sym), Expirations: rows, ExpirationCount: len(rows)}
	if next := nextExpiration(chain.Expirations, today); next != "" {
		view.NextExpiration = &next
	}
	return view
}

// runExpirations lists the option expirations of GET /v1/options/{ticker}.
func runExpirations(ctx context.Context, c *flashalpha.Client, w io.Writer, sym string, all, asJSON bool) error {
	chain, err := c.OptionsTyped(ctx, sym)
	nameSymbolPlan(err, sym)
	if err != nil {
		return err
	}
	if chain.Symbol == "" && chain.Expirations == nil {
		return errors.New("the API returned an empty or invalid response")
	}
	today, err := newYorkToday()
	if err != nil {
		return err
	}
	view := summarizeExpirations(chain, sym, today)
	if asJSON {
		return writeJSON(w, view)
	}

	fmt.Fprintf(w, "Option expirations for %s\n", view.Symbol)
	next := "none after " + today + " (New York date)"
	if view.NextExpiration != nil {
		next = *view.NextExpiration + " (first after " + today + ", New York date)"
	}
	row(w, "Next expiration", next)
	row(w, "Expirations", strconv.Itoa(view.ExpirationCount))
	if view.ExpirationCount == 0 {
		return nil
	}
	shown := view.Expirations
	if !all && len(shown) > expirationsShown {
		shown = shown[:expirationsShown]
	}
	fmt.Fprintf(w, "\nExpirations (%d of %d, earliest first)\n", len(shown), view.ExpirationCount)
	fmt.Fprintf(w, "  %10s %8s\n", "Expiration", "Strikes")
	for _, r := range shown {
		fmt.Fprintf(w, "  %10s %8d\n", r.Expiration, r.StrikeCount)
	}
	if len(shown) < view.ExpirationCount {
		fmt.Fprintln(w, "  --all lists every expiration.")
	}
	return nil
}

func runLevels(ctx context.Context, c *flashalpha.Client, w io.Writer, sym string, asJSON bool) error {
	raw, err := c.ExposureLevels(ctx, sym)
	if err := checkResponse(raw, err); err != nil {
		return err
	}
	if asJSON {
		return writeJSON(w, raw)
	}
	var resp flashalpha.LevelsResponse
	if err := decode(raw, &resp); err != nil {
		return err
	}
	lv := resp.Levels
	if lv == nil {
		lv = &flashalpha.LevelsBlock{}
	}
	fmt.Fprintf(w, "Key levels for %s%s\n", nonEmpty(resp.Symbol, sym), asOf(resp.AsOf))
	row(w, "Spot", price(resp.UnderlyingPrice))
	row(w, "Call wall", price(lv.CallWall))
	row(w, "Put wall", price(lv.PutWall))
	row(w, "Gamma flip", flip(lv.GammaFlip, lv.GammaFlipStatus))
	row(w, "Max positive gamma", price(lv.MaxPositiveGamma))
	row(w, "Max negative gamma", price(lv.MaxNegativeGamma))
	row(w, "Highest OI strike", price(lv.HighestOiStrike))
	return nil
}

func runGex(ctx context.Context, c *flashalpha.Client, w io.Writer, sym, expiration string, top int, asJSON bool) error {
	if expiration == "next" {
		chain, err := c.OptionsTyped(ctx, sym)
		if err != nil {
			return err
		}
		today, err := newYorkToday()
		if err != nil {
			return err
		}
		expiration = nextExpiration(chain.Expirations, today)
		if expiration == "" {
			return fmt.Errorf("no listed %s expiration after %s (America/New_York)", sym, today)
		}
	}

	raw, err := c.Gex(ctx, sym, flashalpha.WithExpiration(expiration))
	if err := checkResponse(raw, err); err != nil {
		return err
	}
	if asJSON {
		return writeJSON(w, raw)
	}
	var resp flashalpha.GexResponse
	if err := decode(raw, &resp); err != nil {
		return err
	}

	fmt.Fprintf(w, "Gamma exposure for %s, expiration %s%s\n", nonEmpty(resp.Symbol, sym), expiration, asOf(resp.AsOf))
	row(w, "Spot", price(resp.UnderlyingPrice))
	netGex := "n/a"
	if resp.NetGex != nil {
		netGex = dollars(*resp.NetGex)
		if resp.NetGexLabel != nil && *resp.NetGexLabel != "" {
			netGex += " (" + *resp.NetGexLabel + ")"
		}
	}
	row(w, "Net GEX", netGex)
	row(w, "Gamma flip", flip(resp.GammaFlip, resp.GammaFlipStatus))

	strikes := topStrikes(resp.Strikes, top)
	if len(strikes) == 0 {
		fmt.Fprintln(w, "\nNo strikes in the response.")
		return nil
	}
	fmt.Fprintf(w, "\nTop %d strikes by |net GEX|\n", len(strikes))
	fmt.Fprintf(w, "  %10s %16s %16s %16s\n", "Strike", "Net GEX", "Call GEX", "Put GEX")
	for _, s := range strikes {
		fmt.Fprintf(w, "  %10s %16s %16s %16s\n", price(s.Strike), dollarsPtr(s.NetGex), dollarsPtr(s.CallGex), dollarsPtr(s.PutGex))
	}
	return nil
}

func runGreeks(ctx context.Context, c *flashalpha.Client, w io.Writer, p flashalpha.GreeksParams, asJSON bool) error {
	raw, err := c.Greeks(ctx, p)
	if err := checkResponse(raw, err); err != nil {
		return err
	}
	if asJSON {
		return writeJSON(w, raw)
	}
	var resp flashalpha.PricingGreeksResponse
	if err := decode(raw, &resp); err != nil {
		return err
	}
	fmt.Fprintf(w, "BSM Greeks for a %s: spot %s, strike %s, %s days, sigma %s\n",
		p.Type, num(p.Spot), num(p.Strike), num(p.DTE), num(p.Sigma))
	row(w, "Theoretical price", fixed(resp.TheoreticalPrice, 4))
	first := resp.FirstOrder
	if first == nil {
		first = &flashalpha.PricingFirstOrderGreeks{}
	}
	second := resp.SecondOrder
	if second == nil {
		second = &flashalpha.PricingSecondOrderGreeks{}
	}
	row(w, "Delta", fixed(first.Delta, 6))
	row(w, "Gamma", fixed(first.Gamma, 6))
	row(w, "Theta (per day)", fixed(first.Theta, 6))
	row(w, "Vega", fixed(first.Vega, 6))
	row(w, "Rho", fixed(first.Rho, 6))
	row(w, "Vanna", fixed(second.Vanna, 6))
	row(w, "Charm", fixed(second.Charm, 6))
	row(w, "Vomma", fixed(second.Vomma, 6))
	return nil
}

func runIV(ctx context.Context, c *flashalpha.Client, w io.Writer, p flashalpha.IVParams, asJSON bool) error {
	raw, err := c.IV(ctx, p)
	var apiErr *flashalpha.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == 422 {
		if apiErr.Message != "" {
			return fmt.Errorf("%s (HTTP 422): %s", ivNotFound, apiErr.Message)
		}
		return fmt.Errorf("%s (HTTP 422)", ivNotFound)
	}
	if err := checkResponse(raw, err); err != nil {
		return err
	}
	var resp flashalpha.PricingIvResponse
	if err := decode(raw, &resp); err != nil {
		return err
	}
	if resp.ImpliedVolatility == nil {
		return errors.New("the API response has no implied_volatility")
	}
	if asJSON {
		return writeJSON(w, raw)
	}
	// The percent comes from the decimal: the API's implied_volatility_pct is
	// rounded (18.0 for 0.180042), so two decimals of it could disagree with
	// the decimal line above it.
	pct := *resp.ImpliedVolatility * 100
	fmt.Fprintf(w, "Implied volatility for a %s: spot %s, strike %s, %s days, price %s\n",
		p.Type, num(p.Spot), num(p.Strike), num(p.DTE), num(p.Price))
	row(w, "Implied volatility", fixed(resp.ImpliedVolatility, 6))
	row(w, "As a percent", fixed(&pct, 2)+"%")
	return nil
}

// isPersonalField reports whether an account field identifies the person
// (email, user_id), which the account command never prints.
func isPersonalField(name string) bool {
	n := strings.ToLower(strings.ReplaceAll(name, "_", ""))
	return n == "email" || n == "userid"
}

func runAccount(ctx context.Context, c *flashalpha.Client, w io.Writer, asJSON bool) error {
	raw, err := c.Account(ctx)
	if err := checkResponse(raw, err); err != nil {
		return err
	}
	dropFields(raw, isPersonalField)
	if asJSON {
		return writeJSON(w, raw)
	}
	fmt.Fprintln(w, "FlashAlpha account")
	row(w, "Plan", scalar(raw["plan"]))
	row(w, "Daily limit", scalar(raw["daily_limit"]))
	row(w, "Used today", scalar(raw["usage_today"]))
	row(w, "Remaining", scalar(raw["remaining"]))
	row(w, "Resets at", scalar(raw["resets_at"]))
	return nil
}

// maxPainView is the part of the GET /v1/maxpain/{symbol} body the maxpain
// command prints. Numbers are float64 so any JSON number decodes. The API's
// signal field and the alignment description are deliberately not here.
type maxPainView struct {
	Symbol          string            `json:"symbol"`
	UnderlyingPrice *float64          `json:"underlying_price"`
	AsOf            string            `json:"as_of"`
	MaxPainStrike   *float64          `json:"max_pain_strike"`
	Distance        *maxPainDistance  `json:"distance"`
	Expiration      *string           `json:"expiration"`
	PutCallOiRatio  *float64          `json:"put_call_oi_ratio"`
	PinProbability  *float64          `json:"pin_probability"`
	DealerAlignment *maxPainAlignment `json:"dealer_alignment"`
	ByExpiration    []maxPainExpiry   `json:"max_pain_by_expiration"`
}

type maxPainDistance struct {
	Absolute  *float64 `json:"absolute"`
	Percent   *float64 `json:"percent"`
	Direction *string  `json:"direction"`
}

// maxPainAlignment is dealer_alignment without its description.
type maxPainAlignment struct {
	Alignment       *string  `json:"alignment"`
	GammaFlip       *float64 `json:"gamma_flip"`
	GammaFlipStatus *string  `json:"gamma_flip_status"`
	CallWall        *float64 `json:"call_wall"`
	PutWall         *float64 `json:"put_wall"`
}

type maxPainExpiry struct {
	Expiration    *string  `json:"expiration"`
	MaxPainStrike *float64 `json:"max_pain_strike"`
	Dte           *float64 `json:"dte"`
	TotalOi       *float64 `json:"total_oi"`
}

// stripMaxPain removes the API's signal field (at any depth) and the dealer
// alignment description, so --json output carries neither.
func stripMaxPain(m map[string]interface{}) {
	if da, ok := m["dealer_alignment"].(map[string]interface{}); ok {
		delete(da, "description")
	}
	dropFields(m, func(name string) bool { return name == "signal" })
}

// dropFields deletes every object property for which drop is true, at any
// depth, through nested objects and arrays (arrays of arrays included).
func dropFields(v interface{}, drop func(name string) bool) {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, e := range t {
			if drop(k) {
				delete(t, k)
				continue
			}
			dropFields(e, drop)
		}
	case []interface{}:
		for _, e := range t {
			dropFields(e, drop)
		}
	}
}

func runMaxPain(ctx context.Context, c *flashalpha.Client, w io.Writer, sym, expiration string, asJSON bool) error {
	var opts []flashalpha.MaxPainOption
	if expiration != "" {
		opts = append(opts, flashalpha.WithMaxPainExpiration(expiration))
	}
	raw, err := c.MaxPain(ctx, sym, opts...)
	var tier *flashalpha.TierRestrictedError
	if errors.As(err, &tier) && tier.RequiredPlan == "" {
		tier.RequiredPlan = maxPainPlan
		if strings.HasSuffix(sym, "=F") {
			tier.RequiredPlan = futuresPlan
		}
	}
	if err := checkResponse(raw, err); err != nil {
		return err
	}
	stripMaxPain(raw)
	if asJSON {
		return writeJSON(w, raw)
	}
	var resp maxPainView
	if err := decode(raw, &resp); err != nil {
		return err
	}

	fmt.Fprintf(w, "Max pain for %s%s\n", nonEmpty(resp.Symbol, sym), asOf(resp.AsOf))
	exp := "full chain"
	if resp.Expiration != nil && *resp.Expiration != "" {
		exp = *resp.Expiration
	}
	row(w, "Expiration", exp)
	row(w, "Max pain strike", price(resp.MaxPainStrike))
	row(w, "Spot", price(resp.UnderlyingPrice))
	row(w, "Distance", distance(resp))
	row(w, "Put/call OI ratio", fixed(resp.PutCallOiRatio, 2))
	pin := "n/a"
	if resp.PinProbability != nil {
		pin = fixed(resp.PinProbability, 0) + " of 100"
	}
	row(w, "Pin probability", pin)
	da := resp.DealerAlignment
	if da == nil {
		da = &maxPainAlignment{}
	}
	alignment := "n/a"
	if da.Alignment != nil && *da.Alignment != "" {
		alignment = *da.Alignment
	}
	row(w, "Dealer alignment", alignment)
	// The max pain body documents gamma_flip as a nullable price with no
	// status; a status is used only when the API sends one.
	gammaFlip := "not available"
	if da.GammaFlipStatus != nil {
		gammaFlip = flip(da.GammaFlip, da.GammaFlipStatus)
	} else if da.GammaFlip != nil {
		gammaFlip = price(da.GammaFlip)
	}
	row(w, "Gamma flip", gammaFlip)
	row(w, "Call wall", price(da.CallWall))
	row(w, "Put wall", price(da.PutWall))

	rows := sortedExpiries(resp.ByExpiration)
	if len(rows) == 0 {
		return nil
	}
	shown := rows
	if len(shown) > maxPainExpiries {
		shown = shown[:maxPainExpiries]
	}
	fmt.Fprintf(w, "\nMax pain by expiration (%d of %d, earliest first)\n", len(shown), len(rows))
	fmt.Fprintf(w, "  %10s %10s %6s %12s\n", "Expiration", "Max pain", "DTE", "Total OI")
	for _, r := range shown {
		fmt.Fprintf(w, "  %10s %10s %6s %12s\n", *r.Expiration, price(r.MaxPainStrike), fixed(r.Dte, 0), dollarsPtr(r.TotalOi))
	}
	return nil
}

// distance describes how far spot is from the max pain strike, e.g.
// "2.50 (1.00%), spot is above max pain".
func distance(r maxPainView) string {
	d := r.Distance
	if d == nil || (d.Absolute == nil && d.Percent == nil && d.Direction == nil) {
		return "n/a"
	}
	s := price(d.Absolute)
	if d.Percent != nil {
		s += " (" + fixed(d.Percent, 2) + "%)"
	}
	if d.Direction != nil && *d.Direction != "" {
		switch *d.Direction {
		case "above", "below", "at":
			s += ", spot is " + *d.Direction + " max pain"
		default:
			s += ", direction: " + *d.Direction
		}
	}
	return s
}

// sortedExpiries returns the per-expiry rows that have a valid date, ordered
// by expiration date, earliest first.
func sortedExpiries(rows []maxPainExpiry) []maxPainExpiry {
	kept := make([]maxPainExpiry, 0, len(rows))
	for _, r := range rows {
		if r.Expiration == nil {
			continue
		}
		if _, err := time.Parse("2006-01-02", *r.Expiration); err != nil {
			continue
		}
		kept = append(kept, r)
	}
	sort.SliceStable(kept, func(i, j int) bool { return *kept[i].Expiration < *kept[j].Expiration })
	return kept
}

// ── expiry choice and ranking ────────────────────────────────────────────────

// newYorkToday returns today's date in America/New_York as YYYY-MM-DD.
func newYorkToday() (string, error) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return "", fmt.Errorf("load America/New_York time zone: %w", err)
	}
	return now().In(loc).Format("2006-01-02"), nil
}

// nextExpiration returns the earliest listed expiration strictly after today
// (YYYY-MM-DD), or "" when there is none. Same-day and past dates are skipped,
// because a same-day (0DTE) expiry needs the Growth plan.
func nextExpiration(exps []flashalpha.OptionsExpiration, today string) string {
	best := ""
	for _, e := range exps {
		d := strings.TrimSpace(e.Expiration)
		if _, err := time.Parse("2006-01-02", d); err != nil {
			continue
		}
		if d > today && (best == "" || d < best) {
			best = d
		}
	}
	return best
}

// topStrikes returns up to n strikes ordered by |net GEX|, largest first.
// Rows without a strike or a net GEX value are left out.
func topStrikes(rows []flashalpha.GexStrike, n int) []flashalpha.GexStrike {
	kept := make([]flashalpha.GexStrike, 0, len(rows))
	for _, r := range rows {
		if r.Strike != nil && r.NetGex != nil {
			kept = append(kept, r)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		ai, aj := math.Abs(*kept[i].NetGex), math.Abs(*kept[j].NetGex)
		if ai != aj {
			return ai > aj
		}
		return *kept[i].Strike < *kept[j].Strike
	})
	if len(kept) > n {
		kept = kept[:n]
	}
	return kept
}

// ── output ───────────────────────────────────────────────────────────────────

// printError explains an API or network error on stderr.
func printError(w io.Writer, err error) {
	var auth *flashalpha.AuthenticationError
	var tier *flashalpha.TierRestrictedError
	var notFound *flashalpha.NotFoundError
	var rate *flashalpha.RateLimitError
	var server *flashalpha.ServerError
	var api *flashalpha.APIError
	switch {
	case errors.As(err, &auth):
		fmt.Fprintf(w, "flashalpha: the API key was not accepted (HTTP 401): %s\nCheck the key in %s.\n", auth.Message, keyEnv)
	case errors.As(err, &tier):
		fmt.Fprintf(w, "flashalpha: your plan does not cover this request (HTTP 403): %s\n", tier.Message)
		if tier.CurrentPlan != "" {
			fmt.Fprintf(w, "  current plan:  %s\n", tier.CurrentPlan)
		}
		if tier.RequiredPlan != "" {
			fmt.Fprintf(w, "  required plan: %s\n", tier.RequiredPlan)
		}
		if t := tryInstead(tier.Response); t != "" {
			fmt.Fprintf(w, "  try instead:   %s\n", t)
		}
		fmt.Fprintln(w, "Plans: https://flashalpha.com/docs")
	case errors.As(err, &rate):
		fmt.Fprintf(w, "flashalpha: rate limit or daily quota reached (HTTP 429): %s\n", rate.Message)
		if rate.RetryAfter > 0 {
			fmt.Fprintf(w, "  retry after %d seconds\n", rate.RetryAfter)
		}
	case errors.As(err, &notFound):
		fmt.Fprintf(w, "flashalpha: not found (HTTP 404): %s\n", notFound.Message)
	case errors.As(err, &server):
		fmt.Fprintf(w, "flashalpha: server error (HTTP %d): %s\n", server.StatusCode, server.Message)
	case errors.As(err, &api):
		fmt.Fprintf(w, "flashalpha: API error (HTTP %d): %s\n", api.StatusCode, api.Message)
	default:
		// Library errors already start with "flashalpha: ".
		fmt.Fprintf(w, "flashalpha: %s\n", strings.TrimPrefix(err.Error(), "flashalpha: "))
	}
}

// tryInstead returns the try_instead hint of a 403 body, or "".
func tryInstead(body map[string]interface{}) string {
	v, ok := body["try_instead"]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func writeJSON(w io.Writer, v interface{}) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode JSON: %w", err)
	}
	_, err = fmt.Fprintf(w, "%s\n", b)
	return err
}

// checkResponse passes on an API error, and turns an empty or non-JSON
// success body (which the library returns as an empty map) into an error,
// so the command never reports success without data.
func checkResponse(raw map[string]interface{}, err error) error {
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return errors.New("the API returned an empty or invalid response")
	}
	return nil
}

func decode(raw map[string]interface{}, out interface{}) error {
	b, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("re-encode response: %w", err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func row(w io.Writer, label, value string) {
	fmt.Fprintf(w, "  %-19s %s\n", label, value)
}

func asOf(s string) string {
	if s == "" {
		return ""
	}
	return " (as of " + s + ")"
}

func nonEmpty(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

// flip describes the gamma flip. It is a level only when its status is
// "available"; any other status with a number is an unverified level.
func flip(v *float64, status *string) string {
	st := ""
	if status != nil {
		st = *status
	}
	if v == nil {
		if st == "" || st == "available" {
			return "not available"
		}
		return "not available (status: " + st + ")"
	}
	if st == "available" {
		return price(v) + " (available)"
	}
	if st == "" {
		st = "unknown"
	}
	return price(v) + " (unverified level, status: " + st + ")"
}

func price(v *float64) string {
	return fixed(v, 2)
}

func fixed(v *float64, digits int) string {
	if v == nil {
		return "n/a"
	}
	return strconv.FormatFloat(*v, 'f', digits, 64)
}

func num(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// scalar formats one JSON value from a response: a string as it is, a number
// without trailing zeros, and a missing or empty value as "n/a".
func scalar(v interface{}) string {
	switch t := v.(type) {
	case nil:
		return "n/a"
	case string:
		if t == "" {
			return "n/a"
		}
		return t
	case float64:
		return num(t)
	case bool:
		return strconv.FormatBool(t)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return "n/a"
		}
		return string(b)
	}
}

func dollarsPtr(v *float64) string {
	if v == nil {
		return "n/a"
	}
	return dollars(*v)
}

// dollars formats a whole-dollar amount with thousands separators, e.g. -9,600,000.
func dollars(v float64) string {
	s := strconv.FormatFloat(math.Round(v), 'f', 0, 64)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	if s == "0" {
		sign = ""
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return sign + b.String()
}

// keyForms returns the API key as written, and as it appears once escaped by
// encoding/json (with and without HTML escaping) or quoted by %q, longest
// first, so a key with characters such as " \ < > & is masked in JSON output
// and quoted error text too.
func keyForms(key string) []string {
	forms := []string{key}
	add := func(s string) {
		for _, f := range forms {
			if f == s {
				return
			}
		}
		if s != "" {
			forms = append(forms, s)
		}
	}
	if b, err := json.Marshal(key); err == nil {
		add(strings.TrimSuffix(strings.TrimPrefix(string(b), `"`), `"`))
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(key); err == nil {
		add(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(buf.String()), `"`), `"`))
	}
	add(strings.TrimSuffix(strings.TrimPrefix(strconv.Quote(key), `"`), `"`))
	sort.SliceStable(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
	return forms
}

// redactWriter replaces the API key with "***" in everything written through it.
// It keeps the first write error in err, so run can report incomplete output.
type redactWriter struct {
	w   io.Writer
	key string
	err error
}

func (r *redactWriter) Write(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if r.key == "" {
		n, err := r.w.Write(p)
		r.err = err
		return n, err
	}
	s := string(p)
	for _, form := range keyForms(r.key) {
		s = strings.ReplaceAll(s, form, "***")
	}
	if _, err := io.WriteString(r.w, s); err != nil {
		r.err = err
		return 0, err
	}
	return len(p), nil
}
