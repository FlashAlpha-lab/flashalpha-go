# flashalpha-go

Official Go client for the [FlashAlpha](https://flashalpha.com/?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=intro) options analytics API.

The FlashAlpha API computes options analytics on demand: gamma exposure (GEX) by
strike, dealer positioning levels (call wall, put wall, gamma flip), delta exposure
(DEX), vanna and charm exposure, options Greeks, implied volatility surfaces, max
pain, 0DTE analytics, the options chain, and a **live options screener**
(filter/rank symbols by GEX, VRP, IV, greeks, harvest scores, and custom formulas).
This client calls it from Go with typed responses and no external dependencies.

The module also ships `flashalpha`, a command-line tool for gamma exposure (GEX), key
levels (call wall, put wall, gamma flip), option Greeks, implied volatility (IV), max pain,
stock quotes, the option expirations of an options chain, and your account's daily request
quota. See [Command line](#command-line).

For AI agents, the `ai` subpackage gives Go programs built on openai-go or anthropic-sdk-go
ready LLM tools (function calling) for gamma exposure (GEX), key levels, option expirations,
stock quotes, options Greeks and implied volatility on a Free key, plus max pain (Basic) and
the exposure summary (Growth). See [LLM tool calling](#llm-tool-calling-openai-anthropic-from-go).

> 🔑 **[Get a free API key at flashalpha.com →](https://flashalpha.com/?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=intro)** · 📚 [API documentation](https://flashalpha.com/docs/lab-api-overview?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=intro) · 💹 [FlashAlpha options analytics API](https://flashalpha.com/?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=intro)

## Installation

Requires Go 1.21 or later. No external dependencies.

```sh
go get github.com/FlashAlpha-lab/flashalpha-go
```

## Quick Start

```go
package main

import (
    "context"
    "fmt"
    "log"
    "time"

    flashalpha "github.com/FlashAlpha-lab/flashalpha-go"
)

func main() {
    client := flashalpha.NewClient("YOUR_API_KEY") // Get a free key at flashalpha.com
    ctx := context.Background()

    // A Free key covers stocks such as AAPL, with one later expiry per GEX call.
    // Pick the first AAPL expiry after today (a same-day expiry needs Growth).
    today := time.Now().UTC().Format("2006-01-02")
    chain, err := client.OptionsTyped(ctx, "AAPL")
    if err != nil {
        log.Fatal(err)
    }
    expiry := ""
    for _, e := range chain.Expirations {
        if e.Expiration > today && (expiry == "" || e.Expiration < expiry) {
            expiry = e.Expiration
        }
    }
    if expiry == "" {
        log.Fatal("no AAPL expiry after today")
    }

    // Gamma exposure by strike for that expiry
    gex, err := client.GexTyped(ctx, "AAPL", flashalpha.WithExpiration(expiry))
    if err != nil {
        log.Fatal(err)
    }
    if gex.NetGex != nil {
        fmt.Printf("Net GEX: %.0f\n", *gex.NetGex)
    }
    // Use GammaFlip as a level only when GammaFlipStatus is "available".
    // Any other status means the level is unverified or missing.
    if s := gex.GammaFlipStatus; s != nil && *s == "available" && gex.GammaFlip != nil {
        fmt.Printf("Gamma flip: %.2f\n", *gex.GammaFlip)
    }
}
```

> Sample response, trimmed. Values are illustrative, not market data. Your key returns live numbers in the same shape.

```json
{
  "symbol": "AAPL",
  "underlying_price": 250.0,
  "as_of": "2026-12-11T15:30:00Z",
  "gamma_flip": 246.5,
  "gamma_flip_status": "available",
  "net_gex": 412500000,
  "net_gex_label": "positive",
  "strikes": [
    {
      "strike": 245.0,
      "call_gex": 38200000,
      "put_gex": -51700000,
      "net_gex": -13500000,
      "call_oi": 8400,
      "put_oi": 11300,
      "call_volume": 1920,
      "put_volume": 2610,
      "call_oi_change": 350,
      "put_oi_change": -120
    },
    {
      "strike": 250.0,
      "call_gex": 96400000,
      "put_gex": -42100000,
      "net_gex": 54300000,
      "call_oi": 21500,
      "put_oi": 9200,
      "call_volume": 5480,
      "put_volume": 2050,
      "call_oi_change": 1210,
      "put_oi_change": 40
    },
    {
      "strike": 255.0,
      "call_gex": 71800000,
      "put_gex": -9600000,
      "net_gex": 62200000,
      "call_oi": 16900,
      "put_oi": 2300,
      "call_volume": 3870,
      "put_volume": 640,
      "call_oi_change": 880,
      "put_oi_change": -15
    }
  ],
  "endpoint_version": "2026.12.04",
  "data_as_of": {
    "equity_feed": "2026-12-11T15:30:00Z",
    "equity_options_feed": "2026-12-11T15:30:00Z"
  }
}
```

`GexTyped` decodes these fields into `GexResponse` (`NetGex`, `GammaFlip`, `Strikes` and so on). `Gex` returns the same JSON as a `map[string]interface{}`.

More calls. Run these inside `main` after the Quick Start:

```go
// 0DTE analytics (Growth+)
dte, err := client.ZeroDte(ctx, "SPY", flashalpha.WithStrikeRange(0.05))
if err != nil {
    log.Fatal(err)
}
fmt.Println(dte)

// BSM greeks
greeks, err := client.Greeks(ctx, flashalpha.GreeksParams{
    Spot:   450,
    Strike: 455,
    DTE:    30,
    Sigma:  0.20,
    Type:   "call",
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(greeks)

// Live options screener, harvestable VRP setups (Growth+)
limit := 10
screen, err := client.Screener(ctx, flashalpha.ScreenerRequest{
    Filters: flashalpha.ScreenerGroup{
        Op: "and",
        Conditions: []interface{}{
            flashalpha.ScreenerLeaf{Field: "regime", Operator: "eq", Value: "positive_gamma"},
            flashalpha.ScreenerLeaf{Field: "harvest_score", Operator: "gte", Value: 65},
        },
    },
    Sort:   []flashalpha.ScreenerSort{{Field: "harvest_score", Direction: "desc"}},
    Select: []string{"symbol", "price", "harvest_score", "dealer_flow_risk"},
    Limit:  &limit,
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(screen)
```

## Command line

`flashalpha` is an options CLI for the terminal, shell scripts and cron: a stock quote
(bid, ask, mid), the option expirations of an options chain with their strike counts, gamma
exposure (GEX) by strike, key dealer positioning levels (call wall, put wall, gamma flip),
Black-Scholes-Merton option Greeks, implied volatility (IV) from an option price, max pain
from the command line, and how many of today's API requests your key has left. It is one
binary built with the Go standard library. Every command except `maxpain` works on a Free
API key; `maxpain` needs the Basic plan.

```sh
go install github.com/FlashAlpha-lab/flashalpha-go/cmd/flashalpha@latest
export FLASHALPHA_API_KEY=YOUR_API_KEY

flashalpha quote AAPL
flashalpha expirations AAPL
flashalpha levels AAPL
flashalpha gex AAPL
flashalpha iv --spot 200 --strike 210 --dte 45 --price 4
flashalpha account
```

> Sample data: synthetic values, not market data. Your key prints the API's numbers in the same layout (a Free key gets delayed data, paid plans live data).

```text
$ flashalpha levels AAPL
Key levels for AAPL (as of 2026-12-11T15:30:00Z)
  Spot                250.00
  Call wall           260.00
  Put wall            240.00
  Gamma flip          246.50 (available)
  Max positive gamma  255.00
  Max negative gamma  245.00
  Highest OI strike   250.00

$ flashalpha gex AAPL --top 3
Gamma exposure for AAPL, expiration 2026-12-18 (as of 2026-12-11T15:30:00Z)
  Spot                250.00
  Net GEX             412,500,000 (positive)
  Gamma flip          246.50 (available)

Top 3 strikes by |net GEX|
      Strike          Net GEX         Call GEX          Put GEX
      255.00       62,200,000       71,800,000       -9,600,000
      250.00       54,300,000       96,400,000      -42,100,000
      245.00      -13,500,000       38,200,000      -51,700,000
```

### Stock quote and option expirations (Free)

`flashalpha quote SYMBOL` prints the stock quote of `GET /stockquote/{ticker}`: bid, ask,
mid and the last update time. `mid` is `(bid + ask) / 2`, and the API's `lastPrice` equals
`mid` on this path (it is not a last-trade price). Outside trading hours the quote can be
from an earlier session. `--json` prints the API object as returned, `endpoint_version` and
`data_as_of` included.

`flashalpha expirations SYMBOL` lists the option expirations of `GET /v1/options/{ticker}`
(options chain metadata), earliest first, with the number of strikes listed for each. It
also prints the next expiration, the first listed expiry after today's date in New York
(the same choice `gex --expiration next` makes, so a same-day expiry is skipped), and the
count. It shows the first 10 expirations; `--all` shows every one.

> Sample data: synthetic values and 2030 dates, not market data.

```text
$ flashalpha quote AAPL
Stock quote for AAPL
  Bid                 120.05
  Ask                 120.06
  Mid                 120.055
  Last update         2030-01-08T15:30:00Z
Note: mid is (bid + ask) / 2, and lastPrice equals mid on this path (it is not a last-trade price). Outside trading hours the quote can be from an earlier session.

$ flashalpha expirations AAPL
Option expirations for AAPL
  Next expiration     2030-01-11 (first after 2030-01-08, New York date)
  Expirations         4

Expirations (4 of 4, earliest first)
  Expiration  Strikes
  2030-01-08        2
  2030-01-11        3
  2030-01-18        4
  2030-02-15        5
```

`expirations --json` prints one object for `jq` and scripts. `next_expiration` is `null`
when no listed expiry is after today; `expirations` is in ascending date order and always
complete.

> Sample data: synthetic values and 2030 dates, not market data.

```json
{
  "symbol": "AAPL",
  "next_expiration": "2030-01-11",
  "expirations": [
    {"expiration": "2030-01-08", "strike_count": 2},
    {"expiration": "2030-01-11", "strike_count": 3},
    {"expiration": "2030-01-18", "strike_count": 4},
    {"expiration": "2030-02-15", "strike_count": 5}
  ],
  "expiration_count": 4
}
```

### Implied volatility and account quota (Free)

`flashalpha iv` solves the Black-Scholes-Merton model for the implied volatility that
matches an option price, and prints it as a decimal and as a percent. `flashalpha account`
shows your plan, the daily request limit, the requests used today, the requests remaining
and when the quota resets (midnight UTC). It never prints your email or user ID.

> Sample data: round illustrative numbers, not the result the API computes for these inputs.

```text
$ flashalpha iv --spot 200 --strike 210 --dte 45 --price 4
Implied volatility for a call: spot 200, strike 210, 45 days, price 4
  Implied volatility  0.300000
  As a percent        30.00%

$ flashalpha account
FlashAlpha account
  Plan                free
  Daily limit         5
  Used today          2
  Remaining           3
  Resets at           2027-01-01T00:00:00Z
```

### Max pain (Basic plan)

`flashalpha maxpain SYMBOL` prints the max pain strike (where the total intrinsic value
paid to option holders is lowest), spot and its distance from max pain, the expiration, the
put/call open interest ratio, the pin probability (a 0-100 score), the dealer alignment
with the gamma flip, call wall and put wall, and up to 5 expiries from the multi-expiry
calendar. `--expiration YYYY-MM-DD` scopes it to one expiry. On a Free key it exits 1 and
prints the current and required plan.

> Sample data: synthetic values, not market data.

```text
$ flashalpha maxpain AAPL
Max pain for AAPL (as of 2026-12-11T15:30:00Z)
  Expiration          2026-12-18
  Max pain strike     250.00
  Spot                252.50
  Distance            2.50 (0.99%), spot is above max pain
  Put/call OI ratio   1.20
  Pin probability     60 of 100
  Dealer alignment    converging
  Gamma flip          246.50
  Call wall           260.00
  Put wall            240.00

Max pain by expiration (5 of 12, earliest first)
  Expiration   Max pain    DTE     Total OI
  2026-12-18     250.00      7      300,000
  2027-01-15     245.00     35      600,000
  2027-02-19     245.00     70      200,000
  2027-03-19     240.00     98      400,000
  2027-04-16     240.00    126      100,000
```

| Command | What it prints | API call | Plan |
|---|---|---|---|
| `flashalpha quote SYMBOL [--json]` | Bid, ask, mid, last update, and a note on what mid and lastPrice mean | `GET /stockquote/{ticker}` | Free |
| `flashalpha expirations SYMBOL [--all] [--json]` | Next expiration (first after today's New York date), the count, and the first 10 expirations with their strike counts (all with `--all`) | `GET /v1/options/{ticker}` | Free |
| `flashalpha levels SYMBOL [--json]` | Spot, call wall, put wall, gamma flip with its status, max positive and negative gamma, highest open interest strike | `GET /v1/exposure/levels/{symbol}` | Free |
| `flashalpha gex SYMBOL [--expiration next\|YYYY-MM-DD] [--top N] [--json]` | Net GEX, gamma flip with its status, and the top N strikes by \|net GEX\| (default 10) | `GET /v1/options/{ticker}` for `next`, then `GET /v1/exposure/gex/{symbol}?expiration=...` | Free for one expiry after today on stocks |
| `flashalpha greeks --spot S --strike K --dte D --sigma V [--type call\|put] [--json]` | BSM price, delta, gamma, theta, vega, rho, vanna, charm, vomma | `GET /v1/pricing/greeks` | Free |
| `flashalpha iv --spot S --strike K --dte D --price P [--type call\|put] [--json]` | BSM implied volatility as a decimal and as a percent | `GET /v1/pricing/iv` | Free |
| `flashalpha account [--json]` | Plan, daily limit, used today, remaining, resets at | `GET /v1/account` | Free |
| `flashalpha maxpain SYMBOL [--expiration YYYY-MM-DD] [--json]` | Max pain strike, spot, distance and direction, expiration, put/call OI ratio, pin probability, dealer alignment, gamma flip, call wall, put wall, up to 5 expiries | `GET /v1/maxpain/{symbol}` | Basic |
| `flashalpha version` | The version | none | none |

- `--expiration next` (the default for `gex`) picks the first listed expiry after today's
  date in New York. A same-day (0DTE) expiry needs Growth.
- `--json` prints the API response as indented JSON, for `jq` and scripts. `quote --json`
  prints the API object as returned. `expirations --json` prints `symbol`,
  `next_expiration`, `expirations` (`expiration`, `strike_count`) and `expiration_count`.
  `account --json` removes `email` and `user_id`. `maxpain --json` removes the API's `signal` field and the
  dealer alignment `description`.
- `iv` checks its inputs before any request: spot, strike and price above 0, dte 0 or more.
  When the API answers 422, the command prints "the API could not determine IV: the price
  is outside the arbitrage-free range" and exits 1.
- The max pain, IV and account endpoints are described in the
  [FlashAlpha API docs](https://flashalpha.com/docs).
- The gamma flip is a level only when its status is `available`. Any other status is shown
  as an unverified level, or as not available when there is no number.
- A Free key covers stocks such as AAPL. ETFs such as SPY and QQQ, and indexes such as SPX,
  need Basic or higher. When a plan is too low, the command prints the current and required
  plan, and the API's `try_instead` suggestion when there is one. On `quote` and
  `expirations` (Free endpoints) a 403 is about the symbol: when the API names no required
  plan, the command says Basic or higher for ETF and index symbols and Growth or higher for
  futures (`=F`).
- Every command that takes a SYMBOL checks it before any request (one symbol, no spaces,
  `/`, `?` or `#`, not only dots) and exits 2 when it is wrong.
- The key is read only from `FLASHALPHA_API_KEY` and is never printed: it is replaced with
  `***` in any message, and the library masks it in every `APIError` too.
- Exit codes: `0` success, `1` API or network error, `2` usage error (including a missing
  `FLASHALPHA_API_KEY`).

## LLM tool calling (OpenAI, Anthropic) from Go

The `github.com/FlashAlpha-lab/flashalpha-go/ai` package turns the FlashAlpha options
analytics API into tools for LLM agents: tool schemas (JSON Schema function definitions) for
the OpenAI Chat Completions API, the OpenAI Responses API and the Anthropic Messages API, and a
`Runner` that executes the tool calls the model returns. It uses only the standard library, so
it works next to openai-go, anthropic-sdk-go or plain HTTP. The tool names are the same as in
the Python SDK's `flashalpha.ai`.

Free-key example: build a runner and call one tool yourself.

```go
package main

import (
    "context"
    "encoding/json"
    "fmt"
    "log"

    "github.com/FlashAlpha-lab/flashalpha-go/ai"
)

func main() {
    runner, err := ai.NewRunner("", ai.TierFree) // "" reads FLASHALPHA_API_KEY
    if err != nil {
        log.Fatal(err)
    }
    result := runner.Run(context.Background(), "flashalpha_key_levels", json.RawMessage(`{"symbol":"AAPL"}`))
    out, _ := json.MarshalIndent(result, "", "  ")
    fmt.Println(string(out))
}
```

> Sample data, trimmed: synthetic values, not market data. Your key returns the API's numbers in the same shape.

```json
{
  "as_of": "2026-12-11T15:30:00Z",
  "endpoint_version": "2026.12.04",
  "levels": {
    "call_wall": 260,
    "gamma_flip": 246.5,
    "gamma_flip_status": "available",
    "highest_oi_strike": 250,
    "max_negative_gamma": 245,
    "max_positive_gamma": 255,
    "put_wall": 240
  },
  "symbol": "AAPL",
  "underlying_price": 250
}
```

In an agent loop, send the schemas with the request and pass each tool call back to `Run`
with the tool name and the arguments JSON the model returned (a string in OpenAI tool calls,
the `input` object in Anthropic `tool_use` blocks). Send the JSON of the result back as the
tool result.

```go
// freeTools returns the 6 Free tool definitions to send with each model request.
func freeTools() []map[string]any {
    tools, err := ai.ToolSchemas(ai.FormatAnthropic, ai.TierFree) // or ai.FormatOpenAI, ai.FormatOpenAIResponses
    if err != nil {
        log.Fatal(err)
    }
    return tools
}

// toolResult runs one tool call of the model (its name and arguments JSON) and
// returns the JSON to send back as the tool result content.
func toolResult(ctx context.Context, runner *ai.Runner, name string, arguments []byte) []byte {
    content, _ := json.Marshal(runner.Run(ctx, name, json.RawMessage(arguments)))
    return content
}
```

| Tier | Tools | Endpoints |
|---|---|---|
| `ai.TierFree` (6 tools) | `flashalpha_key_levels`, `flashalpha_option_expirations`, `flashalpha_gex`, `flashalpha_stock_quote`, `flashalpha_bsm_greeks`, `flashalpha_implied_volatility` | `GET /v1/exposure/levels/{symbol}`, `GET /v1/options/{ticker}`, `GET /v1/exposure/gex/{symbol}?expiration=`, `GET /stockquote/{ticker}`, `GET /v1/pricing/greeks`, `GET /v1/pricing/iv` |
| `ai.TierBasic` (7 tools) | adds `flashalpha_max_pain` | `GET /v1/maxpain/{symbol}` |
| `ai.TierGrowth` (8 tools) | adds `flashalpha_exposure_summary` | `GET /v1/exposure/summary/{symbol}` |

- Shapes: `FormatOpenAI` is `{"type": "function", "function": {"name", "description",
  "parameters"}}`, `FormatOpenAIResponses` is `{"type": "function", "name", "description",
  "parameters", "strict": false}` and `FormatAnthropic` is `{"name", "description",
  "input_schema"}`. `ai.ToolNames(tier)` lists the names. No schema asks for the API key: the
  runner holds it.
- `Run` never panics and never returns a Go error. On failure it returns
  `{"error": {"type", "message", "status_code", "required_plan", "try_instead"}}`. The types
  are `unknown_tool`, `validation`, `tier_restricted`, `authentication`, `not_found`,
  `rate_limit`, `server`, `api`, `network`, `invalid_response` and `internal`.
- Checks run before any request: the tool name, the runner's tier (a tool above it returns
  `tier_restricted` with the plan it needs), arguments that are not one JSON object, unknown
  arguments, symbols (1 to 20 letters, digits, `.`, `-`, `=` or `^`), numbers that are not
  finite or out of range, and dates that are not YYYY-MM-DD.
- `flashalpha_gex` with `expiration` `next` (the default) picks the first listed expiry after
  today's New York date with `GET /v1/options/{ticker}` (2 requests in all) and returns the
  top strikes by |net_gex| in strike order: 20 by default, `ai.WithMaxStrikes(n)` for 1 to
  500. The package embeds `time/tzdata`, so the New York date works without a system time
  zone database.
- The gamma flip is a level only when `gamma_flip_status` is `available`.
- The key is replaced with `***` in every string of every result, error bodies that echo it
  included, and no `fmt` verb on a runner shows it. `ai.WithBaseURL(url)` points the runner
  at a local test server (localhost, 127.0.0.1 or ::1); any other URL must be https on
  flashalpha.com, because the runner sends the key with every request.
- A Free key covers single stocks such as AAPL. ETFs such as SPY and indexes need Basic or
  higher. Docs: https://flashalpha.com/docs

## sell-window: sell or skip per expiry (SPY, QQQ, IWM)

`client.SellWindow(ctx, symbol)` returns one answer per session for SPY, QQQ and IWM
(Growth or higher). It has four windows, one per listed expiry, each with an action of
`sell`, `skip` or `unavailable`. A `sell` window lists candidate structures with their
strikes, quotes, credit at mid and exit rule.

```go
client := flashalpha.NewClient("YOUR_API_KEY")
ctx := context.Background()
answer, err := client.SellWindow(ctx, "SPY")
if err != nil {
	log.Fatal(err)
}

for _, window := range answer.Windows {
	fmt.Println(window.Action) // sell, skip or unavailable
	for _, trade := range window.Candidates {
		fmt.Println(" ", trade.Structure, trade.Exit)
	}
}
```

The windows are, in order, the same-day expiry, then the expiries closest to one week, two weeks and one month out. A `skip` or `unavailable` window has no candidates. Any symbol other than SPY, QQQ or IWM returns every window as `unavailable`. The answer is set from the previous session's close and stays fixed for the session.

**Plans:** Live answers need Growth or higher (Basic or higher through November 2026). Past sessions are on the historical API with [flashalpha-historical-go](https://github.com/FlashAlpha-lab/flashalpha-historical-go): Growth covers the last 12 months, Alpha any past session.

**Read more:** [API docs](https://flashalpha.com/docs/lab-api-strategies-sell-window?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=sell-window) | [trading guide](https://flashalpha.com/articles/complete-guide-trading-sell-window-spy-qqq-iwm?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=sell-window) | [every backtested trade](https://flashalpha.com/articles/sell-window-backtest-every-trade-2018-2026?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=sell-window) | [sell-window in depth](https://github.com/FlashAlpha-lab/flashalpha-go/blob/main/docs/sell-window.md) | [plans](https://flashalpha.com/pricing?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=sell-window) | [live forward test on Discord](https://discord.gg/UtH22J8df2)

*Short options can lose more than the premium collected. The skip action applies to new trades, so it does not cover open positions. This is data, not investment advice.*

## Expiry impact and strike dependency (SPY, QQQ)

Two Growth+ views of how much of the current gamma concentration rests on one expiry.

- **Expiry impact** compares the current SPY or QQQ gamma distribution with the same
  captured inputs after excluding one expiry. Spot, Greeks and open interest are held
  fixed, so it measures how much of today's concentration depends on one maturity. It is
  not a forecast of post-expiry prices, dealer hedging or the next session's chain.
- **Strike dependency** attributes the gamma at one exact observed strike to its
  expiries, and names the dominant expiry. It reports concentration at that strike, not
  a support/resistance probability.

```go
client := flashalpha.NewClient("YOUR_API_KEY")
ctx := context.Background()

// Exclude the nearest active expiry (or pick one with WithExpiryImpactExpiry).
impact, err := client.ExpiryImpact(ctx, "SPY", flashalpha.WithExpiryImpactLimit(5))
if err != nil {
	log.Fatal(err)
}
im := impact.Impact
if im.RemovedGrossSharePct != nil && im.NetSignChanged != nil {
	fmt.Printf("%s holds %.1f%% of gross gamma; net sign changes without it: %v\n",
		impact.SelectedExpiry, *im.RemovedGrossSharePct, *im.NetSignChanged)
}

// The strike must be listed exactly; it is never snapped to a nearby strike.
level, err := client.StrikeDependency(ctx, "SPY", 670)
if err != nil {
	log.Fatal(err)
}
if level.DominantExpiry != nil && level.DominantExpirySharePct != nil {
	fmt.Printf("670: %s holds %.1f%% of the gamma at this strike\n",
		*level.DominantExpiry, *level.DominantExpirySharePct)
}
```

`data_status` is `partial` in normal operation (the open-interest vintage is unknown),
`stale` when an input predates the market-session freshness cutoff, and `unavailable`
when no contract qualifies. `reasons` carries machine codes.

## Data provenance: `data_as_of`

Every successful JSON-object response carries `data_as_of`, reporting when each upstream
feed last delivered to the node that answered, plus `endpoint_version` identifying the
deployment that produced it. That is every method on this client except the handful that
return a bare JSON array - see the note at the end of this section.

```go
// GEX across all expiries needs Growth. ETFs such as SPY need Basic or higher.
snapshot, err := client.GexTyped(ctx, "SPY")
if err != nil {
    log.Fatal(err)
}

if d := snapshot.DataAsOf; d != nil {
    if d.EquityOptionsFeed != nil {
        fmt.Println(*d.EquityOptionsFeed) // "2026-08-25T18:48:58.204Z"
    }
    if d.OiFeed != nil {
        fmt.Println(*d.OiFeed) // "2026-08-24T20:00:00.000Z"  prior session's close
    }
    fmt.Println(d.Node) // "api-1"
}
fmt.Println(snapshot.EndpointVersion) // "2026.08.25"
```

Every response type embeds `ResponseEnvelope`, so `DataAsOf` and `EndpointVersion` are
promoted fields on all of them rather than data `json.Unmarshal` silently drops. Feed
fields are `*string`, so a feed the node has not seen is `nil` rather than `""`.

| Field | Feed | Expected cadence |
|---|---|---|
| `node` | Which node answered | Nodes hydrate independently |
| `equity_feed` | Equity and ETF spot quotes | seconds, during market hours |
| `equity_options_feed` | Equity and ETF option quotes | seconds, during market hours |
| `index_feed` | Index spot (SPX, RUT, VIX and the other index roots) | seconds, during market hours |
| `index_options_feed` | Index option quotes | seconds, during market hours |
| `futures_feed` | Futures prices | seconds, during the futures session |
| `futures_options_feed` | Futures option quotes | seconds, during the futures session |
| `flow_feed` | Classified options and stock trade tape | seconds, during market hours |
| `oi_feed` | Settled open interest | daily, dated to the prior 16:00 ET close |
| `macro_feed` | VIX, VVIX, SKEW, MOVE, SPX, Fear & Greed | minutes; reports its OLDEST component |

### How to read it

- **Check the feeds your call depends on.** A GEX call on an equity is answered from
  `equity_feed`, `equity_options_feed` and `oi_feed`. `futures_feed` being `null` in that
  response says nothing about the answer.
- **Compare against the cadence, not the clock.** `oi_feed` at the previous session's
  close is correct: settled open interest is published once per session, so on a Monday
  the newest figure that exists is Friday's. An options feed an hour behind during the
  regular session is not correct.
- **`null` means "not seen on this node", not "broken".** A node that has never been
  asked for a futures symbol has never opened that feed.
- **Spot and options are separate on purpose.** They arrive over different pipes and can
  fail independently.
- **It evidences feed activity, not per-contract freshness.** An illiquid strike may not
  have quoted for hours while its feed is healthy.
- **`data_as_of` is not `as_of`.** `as_of` is response-generation time or the newest
  contract in the payload, depending on the endpoint. `data_as_of` describes the feeds
  behind it.

### Bare-array endpoints

A few endpoints return a bare JSON array, which has nowhere to put an envelope in the
body. The API sends the same information in the `X-Data-As-Of` and `X-Endpoint-Version`
response headers instead - but this client returns the parsed body only and does not
surface response headers, so the envelope is **not reachable through those methods**.
Call the HTTP endpoint directly if you need provenance for one of them.

Full reference: [flashalpha.com/docs/lab-api-overview#response-envelope](https://flashalpha.com/docs/lab-api-overview?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=data-as-of#response-envelope) and the
methodology whitepaper at [flashalpha.com/methodology#freshness-reporting](https://flashalpha.com/methodology?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=data-as-of#freshness-reporting).
## Strategy signals, earnings, and structures

The SDK covers the full FlashAlpha analytics surface - **strategy
signals**, **earnings analytics**, and multi-leg **structure** pricing:

```go
// Strategy signal - one typed decision envelope (StrategyDecisionResponse)
// shared by all 10 strategy endpoints. Vol carry requires Alpha+.
sig, err := client.StrategyVolCarry(ctx, "SPY",
    flashalpha.WithStrategyMinCredit(0.50),
)
if err != nil {
    log.Fatal(err)
}
fmt.Printf("%s: decision=%s score=%d regime=%s\n",
    sig.Strategy, sig.Decision, sig.Score, sig.Regime)

// Earnings - straddle-implied expected move into the print
em, err := client.EarningsExpectedMoveTyped(ctx, "NVDA")
if err != nil {
    log.Fatal(err)
}
if em.ExpectedMove != nil && em.ExpectedMove.EarningsImpliedPct != nil {
    fmt.Printf("earnings on %s, earnings-implied move: %.2f%%\n",
        em.EarningsDate, *em.ExpectedMove.EarningsImpliedPct)
}

// Multi-leg structure - payoff curve for an arbitrary spread (pure math)
pnl, err := client.StructurePnlTyped(ctx, flashalpha.StructurePnlRequest{
    Legs: []flashalpha.StructurePnlLeg{
        {Action: "buy", Type: "call", Strike: 455, Premium: 6.20, Quantity: 1},
        {Action: "sell", Type: "call", Strike: 465, Premium: 2.10, Quantity: 1},
    },
})
if err != nil {
    log.Fatal(err)
}
fmt.Printf("breakevens=%v\n", pnl.Breakevens)
if pnl.MaxProfit != nil && pnl.MaxLoss != nil {
    fmt.Printf("max_profit=%.2f max_loss=%.2f\n", *pnl.MaxProfit, *pnl.MaxLoss)
}
```

## Authentication

Every request requires an API key passed via the `X-Api-Key` header. Get your
key at [flashalpha.com](https://flashalpha.com/?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=authentication).

```go
client := flashalpha.NewClient(os.Getenv("FLASHALPHA_API_KEY"))
```

To override the base URL (for testing, for example against a local test server):

```go
client := flashalpha.NewClientWithURL(apiKey, server.URL)
```

## All Methods

All methods take `context.Context` as the first argument and return
`(map[string]interface{}, error)` unless a row names a typed return value.

### Exposure Analytics

| Method | Description | Plan |
|---|---|---|
| `Gex(ctx, symbol, ...GexOption)` | Gamma exposure by strike | Free+ |
| `Dex(ctx, symbol, ...DexOption)` | Delta exposure by strike | Basic+ |
| `Vex(ctx, symbol, ...VexOption)` | Vanna exposure by strike | Basic+ |
| `Chex(ctx, symbol, ...ChexOption)` | Charm exposure by strike | Basic+ |
| `ExposureLevels(ctx, symbol)` | Key support/resistance levels from options | Free+ |
| `ExposureSummary(ctx, symbol)` | Full GEX/DEX/VEX/CHEX + hedging summary | Growth+ |
| `Narrative(ctx, symbol)` | Verbal narrative analysis of exposure | Growth+ |
| `ZeroDte(ctx, symbol, ...ZeroDteOption)` | 0DTE regime, expected move, pin risk (`WithZeroDteExpiry` targets 1DTE/2DTE/any expiry) | Growth+ |
| `MaxPain(ctx, symbol, ...MaxPainOption)` | Max pain analysis with dealer alignment, pain curve, pin probability | Basic+ |
| `ExposureSheet(ctx, symbol, ...ExposureSheetOption)` | Full per-strike exposure sheet - net GEX/DEX/VEX/CHEX by strike (`WithSheetExpiration`, `WithSheetMinOI`) | Growth+ |
| `ExposureTermStructure(ctx, symbol)` | Dealer exposure bucketed by DTE - gamma/vanna/charm term structure | Growth+ |
| `ExposureBasket(ctx, symbols, ...BasketOption)` | Aggregate dealer exposure across a custom basket (`WithBasketWeights`) | Growth+ |
| `ExposureOiDiff(ctx, symbol, ...OiDiffOption)` | Day-over-day open-interest change by strike, top movers (`WithOiDiffTopN`) | Growth+ |
| `ExpiryImpact(ctx, symbol, ...ExpiryImpactOption)` | Compares the current SPY or QQQ gamma distribution with the same captured inputs after excluding one expiry (`WithExpiryImpactExpiry`, `WithExpiryImpactLimit`). Returns `*ExpiryImpactResponse` | Growth+ |
| `StrikeDependency(ctx, symbol, strike)` | Attributes the gamma at one exact observed SPY or QQQ strike to its expiries: does the level depend on a single maturity? Returns `*StrikeDependencyResponse` | Growth+ |

### Flow (live, simulation-aware) - Growth+ (raw tape, unusual-flow signals, OI simulator state & the full live bundle are Alpha)

Each method has a strongly-typed `*Typed` variant (e.g. `FlowLevelsTyped`).

| Method | Description |
|--------|-------------|
| `FlowLevels(ctx, symbol, ...FlowOption)` | Live gamma flip / call & put walls / max pain |
| `FlowPinRisk(ctx, symbol, ...FlowOption)` | 0DTE pin-risk score + component breakdown |
| `FlowSummary(ctx, symbol, ...FlowOption)` | At-a-glance flow direction + headline GEX shift |
| `FlowOi(ctx, symbol, ...FlowOption)` | Open-interest simulator state (official vs intraday) |
| `FlowGex(ctx, symbol, ...FlowOption)` | Live (flow-adjusted) GEX + per-strike profile |
| `FlowDex(ctx, symbol, ...FlowOption)` | Live (flow-adjusted) DEX + per-strike profile |
| `FlowDealerRisk(ctx, symbol, ...FlowOption)` | Settled-vs-live dealer GEX/DEX + flow adjustment |
| `FlowLive(ctx, symbol, ...FlowOption)` | Everything-at-once live flow bundle |
| `FlowSignals(ctx, symbol, ...FlowOption)` | Scored, classified unusual-flow feed (block/sweep, intent, 0-100 score) |
| `FlowSignalsSummary(ctx, symbol, ...FlowOption)` | Net bullish/bearish + opening/closing premium roll-up + top 10 signals |
| `FlowOptionRecent(ctx, symbol, ...FlowOption)` | Recent option trades, newest-first |
| `FlowOptionSummary(ctx, symbol, ...FlowOption)` | Per-underlying option-flow aggregates |
| `FlowOptionBlocks(ctx, symbol, ...FlowOption)` | Large option prints (`size >= minSize`) |
| `FlowOptionHistory(ctx, symbol, ...FlowOption)` | Per-minute option-flow buckets |
| `FlowOptionCumulative(ctx, symbol, ...FlowOption)` | Cumulative option net-flow series |
| `FlowStockRecent(ctx, symbol, ...FlowOption)` | Recent stock trades, newest-first |
| `FlowStockSummary(ctx, symbol)` | Per-symbol stock-flow aggregates |
| `FlowStockBlocks(ctx, symbol, ...FlowOption)` | Large stock prints (`size >= minSize`) |
| `FlowStockHistory(ctx, symbol, ...FlowOption)` | Per-minute stock-flow buckets w/ OHLC |
| `FlowStockCumulative(ctx, symbol, ...FlowOption)` | Cumulative stock net-flow series |
| `FlowOptionsLeaderboard(ctx, ...FlowOption)` | Cross-symbol option-flow leaderboard |
| `FlowOptionsOutliers(ctx, ...FlowOption)` | Cross-symbol option-flow outliers |
| `FlowStocksLeaderboard(ctx, ...FlowOption)` | Cross-symbol stock-flow leaderboard |
| `FlowStocksOutliers(ctx, ...FlowOption)` | Cross-symbol stock-flow outliers |
| `FlowDealerPremium(ctx, symbol, ...FlowOption)` | Net dealer option premium paid/received over a rolling window |
| `FlowStockBars(ctx, symbol, resolution, ...BarsOption)` | OHLCV-style intraday stock-flow bars (1s/1m/5m/15m/30m/1h/4h) |

### Zero-DTE Flow (intraday 0DTE, simulation-aware)

Live same-day-expiry flow analytics. Each has a typed `*Typed` variant.

| Method | Description | Plan |
|---|---|---|
| `FlowZeroDteSnapshot(ctx, symbol)` | 0DTE exposure snapshot + live flow direction | Growth+ |
| `FlowZeroDteSeries(ctx, symbol, ...ZeroDteFlowOption)` | Intraday 0DTE GEX/DEX/vex/pin time series (`WithZeroDteFlowBar`, `WithZeroDteFlowMinutes`) | Growth+ |
| `FlowZeroDteHedgeFlow(ctx, symbol, ...ZeroDteFlowOption)` | Estimated dealer hedging flow by side (`WithZeroDteFlowSide`) | Growth+ |
| `FlowZeroDteHeatmap(ctx, symbol, ...ZeroDteFlowOption)` | Strike × time heatmap of gex/dex/vex/chex/oi/signed_flow (`WithZeroDteFlowMetric`, `WithZeroDteFlowMode`) | Alpha+ |
| `FlowZeroDteStrikeFlow(ctx, symbol, ...ZeroDteFlowOption)` | Per-strike intraday 0DTE signed flow | Alpha+ |

### Strategy Signals

One decision-style endpoint per strategy. All return the shared typed
`*StrategyDecisionResponse` envelope (verdict, conviction, rationale, suggested
structure, risk). Tunable via `WithStrategyExpiry`, `WithStrategyMinOpenInterest`,
`WithStrategyWingWidth`, `WithStrategyTargetShortDelta`, `WithStrategyMaxWidth`,
`WithStrategyMinCredit`, `WithStrategyTargetDelta`, `WithStrategyStructure`,
`WithStrategyExcludeEarningsBeforeExpiry`.

| Method | Description | Plan |
|---|---|---|
| `StrategyFlowAnomaly(ctx, symbol, ...)` | Unusual options-flow anomaly read | Growth+ |
| `StrategyExpiryPositioning(ctx, symbol, ...)` | Expiry-positioning / pinning structure | Basic+ |
| `StrategyZeroDte(ctx, symbol, ...)` | 0DTE intraday strategy signal | Growth+ (+0DTE) |
| `StrategyDealerRegime(ctx, symbol, ...)` | Dealer gamma/vanna regime call | Growth+ |
| `StrategyVolCarry(ctx, symbol, ...)` | Vol-carry / short-premium harvest | Alpha+ |
| `StrategyYieldEnhancement(ctx, symbol, ...)` | Covered-call / put-write yield structure | Growth+ |
| `StrategySurfaceAnomaly(ctx, symbol, ...)` | Vol-surface mispricing / arbitrage | Alpha+ |
| `StrategySkew(ctx, symbol, ...)` | Skew steepness / risk-reversal signal | Growth+ |
| `StrategyTermStructure(ctx, symbol)` | Term-structure (contango/backwardation) signal | Growth+ |
| `StrategyTailPricing(ctx, symbol, ...)` | Tail / convexity pricing signal | Growth+ |
| `SellWindow(ctx, symbol)` | sell-window: sell, skip or unavailable per expiry, with candidate structures on a sell (SPY, QQQ, IWM). Returns `*SellWindowResponse` | Growth+ |

### Earnings Analytics

| Method | Description | Plan |
|---|---|---|
| `EarningsCalendar(ctx, ...EarningsCalendarOption)` | Upcoming earnings calendar (`WithEarningsCalendarDays`, `...Symbols`, `...Importance`) | Growth+ |
| `EarningsExpectedMove(ctx, symbol)` | Straddle-implied expected move into earnings | Growth+ |
| `EarningsHistory(ctx, symbol, ...EarningsHistoryOption)` | Historical earnings moves vs implied (`WithEarningsHistoryLimit`) | Growth+ |
| `EarningsIvCrush(ctx, symbol)` | Pre/post-earnings IV-crush analytics | Growth+ |
| `EarningsVrp(ctx, symbol)` | Earnings variance risk premium | Alpha+ |
| `EarningsDealerPositioning(ctx, symbol)` | Dealer positioning into the print | Alpha+ |
| `EarningsStrategies(ctx, symbol)` | Suggested earnings option structures | Alpha+ |
| `EarningsScreener(ctx, ...EarningsScreenerOption)` | Rank upcoming earnings by edge (`WithEarningsScreenerSort`, `...Limit`, `...Days`, `...MinImportance`) | Alpha+ |

### Multi-Leg Structures (pure-math, POST)

| Method | Description | Plan |
|---|---|---|
| `StructurePnl(ctx, StructurePnlRequest)` | Payoff/P&L curve for an arbitrary multi-leg structure | Basic+ |
| `StructureGreeks(ctx, StructureGreeksRequest)` | Aggregate BSM greeks for a multi-leg structure | Basic+ |

### Market Data

| Method | Description | Plan |
|---|---|---|
| `StockQuote(ctx, ticker)` | Live stock quote (bid/ask/mid/last) | Free+ |
| `OptionQuote(ctx, ticker, ...OptionQuoteOption)` | Option quotes with greeks | Growth+ |
| `StockSummary(ctx, symbol)` | Comprehensive stock summary | Free+ |
| `Surface(ctx, symbol)` | Volatility surface grid | Public |
| `SurfaceSvi(ctx, symbol)` | Calibrated SVI surface parameters (raw SVI a/b/rho/m/sigma per slice) | Alpha+ |

### Historical Data

| Method | Description | Plan |
|---|---|---|
| `HistoricalStockQuote(ctx, ticker, date, time...)` | Minute-by-minute stock quotes | Growth+ |
| `HistoricalOptionQuote(ctx, ticker, date, ...HistOptOption)` | Minute-by-minute option quotes | Growth+ |

### Pricing and Sizing

| Method | Description | Plan |
|---|---|---|
| `Greeks(ctx, GreeksParams)` | Full BSM greeks (first, second, third order) | Free+ |
| `IV(ctx, IVParams)` | Implied volatility from market price | Free+ |
| `Kelly(ctx, KellyParams)` | Kelly criterion optimal position size | Growth+ |

### Volatility Analytics

| Method | Description | Plan |
|---|---|---|
| `Volatility(ctx, symbol)` | Comprehensive volatility analysis | Growth+ |
| `AdvVolatility(ctx, symbol)` | SVI parameters, variance surface, arbitrage detection | Alpha+ |
| `Vrp(ctx, symbol, ...VrpOption)` | Variance risk premium analytics - IV vs RV spread, gamma/vanna conditioning, strategy scores. Returns typed `*VrpResponse` with nested `Vrp.ZScore`, `Regime.NetGex`, `GexConditioned.HarvestScore`, `Directional.DownsideVrp`/`UpsideVrp`. `WithVrpDate` requests a historical session. | Alpha+ |
| `VrpHistory(ctx, symbol, ...VrpHistoryOption)` | Variance-risk-premium time series (`WithVrpHistoryDays`) | Alpha+ |
| `ExpectedMove(ctx, symbol, ...ExpectedMoveOption)` | Straddle-implied expected move (`WithExpectedMoveExpiry`) | Basic+ |
| `Liquidity(ctx, symbol)` | Options liquidity profile - spreads, depth, volume/OI quality | Growth+ |
| `SkewTerm(ctx, symbol)` | Skew + term-structure grid (25-delta risk reversals across expiries) | Growth+ |
| `SpotVolCorrelation(ctx, symbol)` | Spot-vol correlation / leverage effect estimate | Growth+ |
| `Dispersion(ctx, index, symbols, ...DispersionOption)` | Index vs single-name dispersion / correlation trade analytics (`WithDispersionWeights`, `WithDispersionHorizonDays`) | Alpha+ |
| `RealizedVolatility(ctx, symbol)` | Range-based realized vol estimators (close-to-close, Parkinson, Garman-Klass, Rogers-Satchell, Yang-Zhang) over 10/20/30-day windows. Returns `*RealizedVolatilityResponse` | Alpha+ |
| `VolatilityForecast(ctx, symbol, ...VolatilityForecastOption)` | Conditional vol forecasts - EWMA, HAR-RV, and GARCH(1,1) MLE term structure (`WithForecastDist`). Returns `*VolatilityForecastResponse` | Alpha+ |

### Macro and Universe

| Method | Description | Plan |
|---|---|---|
| `VixState(ctx)` | VIX regime state - level, term structure, percentile, contango/backwardation | Growth+ |
| `Universe(ctx, ...UniverseOption)` | Ranked tradable universe snapshot (`WithUniverseSort`, `WithUniverseLimit`) | Public |

### Reference Data

| Method | Description | Plan |
|---|---|---|
| `Screener(ctx, ScreenerRequest)` | Live options screener - filter/rank by GEX, VRP, IV, greeks, harvest score, custom formulas | Growth+ |
| `ScreenerFields(ctx)` | Discoverable list of screener fields + operators (build queries dynamically) | Growth+ |
| `Tickers(ctx)` | All available stock tickers | Free+ |
| `Options(ctx, ticker)` | Option chain metadata (expirations + strikes) | Free+ |
| `Symbols(ctx)` | Currently queried symbols with live data | Free+ |

### Account and System

| Method | Description | Plan |
|---|---|---|
| `Account(ctx)` | Account info and quota usage | Free+ |
| `Health(ctx)` | API health check | Public |

## Futures (CME)

FlashAlpha serves the full options-analytics stack for **CME futures** across six complexes - equity index (`ES=F`, `NQ=F`, `RTY=F`, `YM=F`, `MES=F`, `MNQ=F`), metals (`GC=F` gold, `SI=F` silver), energy (`CL=F` crude oil, `NG=F` natural gas), the Treasury curve (`ZT=F`, `ZF=F`, `ZN=F`, `TN=F`, `ZB=F`, `UB=F`), grains (`ZC=F` corn, `ZS=F` soybeans, `ZW=F` wheat) and crypto (`BTC=F` bitcoin). Options-on-futures are priced with **Black-76** (forward-priced) and each root carries its own CME contract multiplier, so notionals and dollar gamma are in real dollars. Note the quote conventions: Treasuries are quoted in points of par and grains in cents, so their multipliers are the contract size divided by 100. Everything that works for an equity works for futures: gamma exposure (GEX), DEX, VEX, CHEX, key levels, max pain, the IV surface, exposure summary, narrative, and live flow.

```go
// Gamma exposure for the E-mini S&P 500 future
gex, err := client.Gex(ctx, "ES=F")
if err != nil {
    log.Fatal(err)
}
fmt.Println(gex)
```

Use the `=F` suffix - bare `ES`/`NQ` are equities, not futures. In raw REST paths URL-encode the `=` as `%3D` (e.g. `GET /v1/exposure/gex/GC%3DF`); SDK methods take the plain string `"GC=F"`. Futures symbols require the Growth plan or higher. Historical replay for futures is coming; live analytics are available now.

## Functional Options

Optional parameters use the functional options pattern. Run these inside `main`
after the Quick Start, which sets `expiry`:

```go
// Gex with expiration filter and minimum open interest.
rawGex, err := client.Gex(ctx, "AAPL",
    flashalpha.WithExpiration(expiry),
    flashalpha.WithMinOI(500),
)
if err != nil {
    log.Fatal(err)
}
fmt.Println(rawGex)

// Delta exposure filtered to one expiry (Basic+)
dex, err := client.Dex(ctx, "AAPL",
    flashalpha.WithDexExpiration(expiry),
)
if err != nil {
    log.Fatal(err)
}
fmt.Println(dex)

// 0DTE analytics with custom strike range (Growth+)
dte, err := client.ZeroDte(ctx, "SPY",
    flashalpha.WithStrikeRange(0.05),
)
if err != nil {
    log.Fatal(err)
}
fmt.Println(dte)

// Option quote filtered by expiry, strike, and type (Growth+)
oq, err := client.OptionQuote(ctx, "AAPL",
    flashalpha.WithOptionExpiry(expiry),
    flashalpha.WithStrike(250.0),
    flashalpha.WithOptionType("call"),
)
if err != nil {
    log.Fatal(err)
}
fmt.Println(oq)
```

## Pricing Parameters

The `Greeks`, `IV`, and `Kelly` endpoints accept parameter structs. Run these inside
`main` after the Quick Start:

```go
// Greeks
result, err := client.Greeks(ctx, flashalpha.GreeksParams{
    Spot:   450.0,
    Strike: 455.0,
    DTE:    30.0,   // days to expiration
    Sigma:  0.20,   // annualized implied volatility
    Type:   "call", // "call" or "put" (default: "call")
    // R and Q are optional *float64 pointers
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(result)

// Implied Volatility
iv, err := client.IV(ctx, flashalpha.IVParams{
    Spot:   450.0,
    Strike: 450.0,
    DTE:    30.0,
    Price:  10.5,  // market price of the option
    Type:   "call",
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(iv)

// Kelly Criterion
kelly, err := client.Kelly(ctx, flashalpha.KellyParams{
    Spot:    450.0,
    Strike:  460.0,
    DTE:     14.0,
    Sigma:   0.20,
    Premium: 3.50,
    Mu:      0.08,  // expected annual return of the underlying
    Type:    "call",
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(kelly)
```

## Error Handling

All errors implement the `error` interface. Use type assertions to access
structured error data. Run this inside `main` after the Quick Start:

```go
_, err = client.Gex(ctx, "SPY") // GEX across all expiries needs Growth
if err != nil {
    switch e := err.(type) {
    case *flashalpha.AuthenticationError:
        // HTTP 401 - invalid or missing API key
        fmt.Println("auth error:", e.Message)
    case *flashalpha.TierRestrictedError:
        // HTTP 403 - endpoint requires a higher plan
        fmt.Printf("need %s plan, have %s\n", e.RequiredPlan, e.CurrentPlan)
    case *flashalpha.NotFoundError:
        // HTTP 404 - symbol or resource not found
        fmt.Println("not found:", e.Message)
    case *flashalpha.RateLimitError:
        // HTTP 429 - rate limit exceeded
        fmt.Printf("rate limited, retry after %d seconds\n", e.RetryAfter)
    case *flashalpha.ServerError:
        // HTTP 5xx - API-side error
        fmt.Println("server error:", e.StatusCode)
    case *flashalpha.APIError:
        // any other non-200 status
        fmt.Printf("api error %d: %s\n", e.StatusCode, e.Message)
    default:
        fmt.Println("unexpected error:", err)
    }
}
```

### Error Types

| Type | HTTP Status | Description |
|---|---|---|
| `*AuthenticationError` | 401 | Invalid or missing API key |
| `*TierRestrictedError` | 403 | Endpoint requires a higher subscription tier |
| `*NotFoundError` | 404 | Symbol or resource not found |
| `*RateLimitError` | 429 | Request rate limit exceeded |
| `*ServerError` | 5xx | Internal API error |
| `*APIError` | other | Catch-all for any other non-200 status |

## Running Tests

Unit tests use only the standard library and require no API key:

```sh
go test ./...
```

Integration tests hit the live API and require a key:

```sh
FLASHALPHA_API_KEY=your_key go test -tags integration ./...
```

## License

MIT. See [LICENSE](LICENSE).

## Other SDKs

| Language | Package | Repository |
|----------|---------|------------|
| Python | `pip install flashalpha` | [flashalpha-python](https://github.com/FlashAlpha-lab/flashalpha-python) |
| JavaScript | `npm i flashalpha` | [flashalpha-js](https://github.com/FlashAlpha-lab/flashalpha-js) |
| .NET | `dotnet add package FlashAlpha` | [flashalpha-dotnet](https://github.com/FlashAlpha-lab/flashalpha-dotnet) |
| Java | Maven Central | [flashalpha-java](https://github.com/FlashAlpha-lab/flashalpha-java) |
| MCP | Claude / LLM tool server | [flashalpha-mcp](https://github.com/FlashAlpha-lab/flashalpha-mcp) |

## Links

- [FlashAlpha](https://flashalpha.com/?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=links) - API keys, docs, pricing
- [API Documentation](https://flashalpha.com/docs/lab-api-overview?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go&utm_content=links)
- [Examples](https://github.com/FlashAlpha-lab/flashalpha-examples) - runnable tutorials
- [GEX Explained](https://github.com/FlashAlpha-lab/gex-explained) - gamma exposure theory and code
- [TradingView GEX by FlashAlpha](https://github.com/FlashAlpha-lab/tradingview-gex-flashalpha) - call wall, put wall, gamma flip and max pain on a live candlestick chart
- [0DTE Options Analytics](https://github.com/FlashAlpha-lab/0dte-options-analytics) - 0DTE pin risk, expected move, dealer hedging
- [Volatility Surface Python](https://github.com/FlashAlpha-lab/volatility-surface-python) - SVI calibration, variance swap, skew analysis
- [Awesome Options Analytics](https://github.com/FlashAlpha-lab/awesome-options-analytics) - curated resource list

## What the paid tiers unlock

A Free key covers single-expiry GEX on stocks such as AAPL. It also covers key levels,
the BSM Greeks/IV calculator and stock quotes. Paid tiers add:

- **DEX, VEX (vanna) and CHEX (charm) exposure, plus max pain** - from the **Basic tier**,
  with ETF and index symbols.
- **Full-chain GEX, 0DTE, flow analytics and the last 12 months of historical replay** - from the **Growth tier**.
- **The full point-in-time archive since 2017, SVI vol surfaces, VRP analytics, higher-order Greeks**,
  unlimited - the **Alpha tier**. Prices: [flashalpha.com/pricing](https://flashalpha.com/pricing). FlashAlpha is one of the only
  public APIs publishing aggregate vanna and charm exposure across the full universe, with
  no look-ahead and no training-serving skew.

Built for quants, prop desks, and vol funds. See the full picture and get a key:
**[flashalpha.com/for-quant-teams](https://flashalpha.com/for-quant-teams?utm_source=github&utm_medium=readme&utm_campaign=repo-flashalpha-go)**
