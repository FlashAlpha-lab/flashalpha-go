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
const version = "1.6.0"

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
key dealer positioning levels (call wall, put wall, gamma flip) and BSM option Greeks.

Usage:
  flashalpha levels SYMBOL [--json]
  flashalpha gex SYMBOL [--expiration next|YYYY-MM-DD] [--top N] [--json]
  flashalpha greeks --spot S --strike K --dte D --sigma V [--type call|put] [--json]
  flashalpha version

Commands:
  levels   Key levels: spot, call wall, put wall, gamma flip, max positive and
           negative gamma, highest open interest strike. Free plan.
  gex      Gamma exposure for one expiry: net GEX, gamma flip and the top N
           strikes by |net GEX|. --expiration next (the default) picks the first
           listed expiry after today's New York date. Free plan for stocks.
  greeks   Black-Scholes-Merton price and Greeks for one option. Free plan.
  version  Print the version.

  --json prints the API response as indented JSON.

The API key is read from FLASHALPHA_API_KEY:
  export FLASHALPHA_API_KEY=YOUR_API_KEY
A Free key covers stocks such as AAPL. ETFs such as SPY and QQQ, and indexes, need Basic.
Get a key at https://flashalpha.com - docs at https://flashalpha.com/docs

Exit codes: 0 success, 1 API or network error, 2 usage error.
`

var commandUsage = map[string]string{
	"levels": "flashalpha levels SYMBOL [--json]",
	"gex":    "flashalpha gex SYMBOL [--expiration next|YYYY-MM-DD] [--top N] [--json]",
	"greeks": "flashalpha greeks --spot S --strike K --dte D --sigma V [--type call|put] [--json]",
}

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
	case "levels":
		act, err = parseLevels(rest)
	case "gex":
		act, err = parseGex(rest)
	case "greeks":
		act, err = parseGreeks(rest)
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
	if sym == "" || strings.ContainsAny(sym, " \t\r\n/?#") {
		return "", fmt.Errorf("invalid SYMBOL %q", positional[0])
	}
	return sym, nil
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

// ── commands ─────────────────────────────────────────────────────────────────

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
	if _, err := io.WriteString(r.w, strings.ReplaceAll(string(p), r.key, "***")); err != nil {
		r.err = err
		return 0, err
	}
	return len(p), nil
}
