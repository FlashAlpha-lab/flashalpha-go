# Changelog

All notable changes to `flashalpha-go` are documented here. This project follows
[Keep a Changelog](https://keepachangelog.com/) and [Semantic Versioning](https://semver.org/).

## [1.9.0] - 2027-01-01

### Added
- New subpackage `github.com/FlashAlpha-lab/flashalpha-go/ai`, standard library only: LLM tool
  calling for Go agents built on openai-go or anthropic-sdk-go. The root package and the CLI
  commands are unchanged.
  - `ai.ToolSchemas(format, tier)` returns ready tool definitions for the OpenAI Chat
    Completions API (`ai.FormatOpenAI`), the OpenAI Responses API (`ai.FormatOpenAIResponses`,
    `strict: false`) and the Anthropic Messages API (`ai.FormatAnthropic`). `ai.TierFree` gives
    6 tools: `flashalpha_key_levels`, `flashalpha_option_expirations`, `flashalpha_gex`,
    `flashalpha_stock_quote`, `flashalpha_bsm_greeks` and `flashalpha_implied_volatility`.
    `ai.TierBasic` adds `flashalpha_max_pain` and `ai.TierGrowth` adds
    `flashalpha_exposure_summary`. `ai.ToolNames(tier)` lists the names. The tool names are
    the same as in the Python SDK's `flashalpha.ai`. No schema asks for the API key.
  - `ai.NewRunner(apiKey, tier, opts...)` (an empty key reads `FLASHALPHA_API_KEY`) with
    `ai.WithMaxStrikes(n)` (1 to 500, default 20) and `ai.WithBaseURL(url)` (a local test
    server, or https on flashalpha.com, since the key goes with every request).
    `(*Runner).Run(ctx, name, arguments)` runs one tool call and returns a JSON-ready map. It
    never panics and never returns a Go error: a failure is
    `{"error": {"type", "message", "status_code", "required_plan", "try_instead"}}`.
  - The tool, the tier and every argument are checked before any request: unknown tools and
    arguments, tools above the tier, arguments that are not one JSON object, symbols outside
    1 to 20 letters, digits, `.`, `-`, `=` or `^`, numbers that are not finite or out of range,
    and dates that are not YYYY-MM-DD.
  - `flashalpha_gex` with expiration `next` (the default) picks the first listed expiry after
    today's New York date (2 requests) and returns the top `max_strikes` strikes by
    |net_gex| in strike order. The package embeds `time/tzdata`.
  - The API key is replaced with `***` in every string of every result, error bodies that
    echo it included, and no `fmt` verb on a `Runner` shows it.
- README section "LLM tool calling (OpenAI, Anthropic) from Go" and llms.txt describe the
  package, with a Free-key example and Sample data output.

### Changed
- `flashalpha version` prints 1.9.0.

## [1.8.0] - 2027-01-01

### Added
- Two Free-plan commands in the `flashalpha` command-line tool (`cmd/flashalpha`), standard
  library only. `levels`, `gex`, `greeks`, `iv`, `account`, `maxpain` and `version` are
  unchanged.
  - `flashalpha quote SYMBOL [--json]`: bid, ask, mid and last update of a stock quote
    (`StockQuoteTyped`, `GET /stockquote/{ticker}`, Free), with a note that mid is
    (bid + ask) / 2, that lastPrice equals mid on this path, and that outside trading hours
    the quote can be from an earlier session. `--json` prints the API object as returned,
    `endpoint_version` and `data_as_of` included.
  - `flashalpha expirations SYMBOL [--all] [--json]`: the listed option expirations
    (`OptionsTyped`, `GET /v1/options/{ticker}`, Free), earliest first, with the strike
    count of each, the next expiration (the first listed expiry after today's New York
    date, picked by the same code as `gex --expiration next`) and the count. Text shows the
    first 10; `--all` shows every one. `--json` prints `symbol`, `next_expiration` (null
    when there is none), `expirations` (`expiration`, `strike_count`) and
    `expiration_count`.
  - Both check the symbol before any request (exit 2), exit 1 on API errors, and never
    print the key. A 403 prints the current and required plan and `try_instead` when the
    API sends one; when it names no plan, the command says Basic or higher for ETF and
    index symbols and Growth or higher for futures (`=F`).
- README "Command line" section, llms.txt, the command's package doc and `flashalpha help`
  describe both commands, with Sample data output.

### Changed
- `flashalpha version` prints 1.8.0.
- A SYMBOL made only of dots (`.`, `..`) is a usage error (exit 2) on every command that
  takes one, so it can never change the request path.

### Fixed
- The `StockQuoteResponse.LastPrice` doc comment now says it equals `Mid` on the equity/ETF
  quote path and is not a last-trade price, and `LastUpdate` is documented as the quote
  timestamp (it said "most recent trade price").

## [1.7.1] - 2026-12-31

Documentation only: no API, type or CLI behaviour change. Release tag `v1.7.1`.

### Changed
- Godoc comments of every non-test `.go` file (shown on pkg.go.dev), README.md, llms.txt
  and docs/sell-window.md no longer use em dashes; they use " - " instead.
- The package doc and the README intro describe what the API computes (gamma exposure,
  dealer positioning levels, options Greeks, implied volatility surfaces, max pain, 0DTE,
  the options chain) in neutral words, without "institutional-grade".
- sell-window docs are retitled "sell-window: sell or skip per expiry (SPY, QQQ, IWM)" and
  say what `SellWindow(ctx, symbol)` returns: four windows with an action of `sell`, `skip`
  or `unavailable`, and candidate structures on a sell. The backtest figure table and the
  sizing text are removed; the backtest article link stays. The sample responses use
  synthetic 2030 dates.
- The README method table shows `SellWindow` as Growth+ (Basic+ through November 2026,
  then Growth+).
- AGENTS.md drops its em dashes and the sell-window backtest figures, and names the same
  plans.
- `flashalpha version` prints 1.7.1.
- Godoc and README facts aligned with the API reference: `ScreenerFields` needs Growth+,
  the screener docs drop unsupported per-plan symbol and row caps, the advanced-volatility
  total-variance grid is documented as rows of expiries, `FairVol` as sqrt(fair_variance / T)
  x 100, `DualDelta` with its call and put formulas, and `StrategyDecisionResponse` as the
  envelope of the ten decision-style strategy endpoints (not sell-window).
- README snippets declare `ctx`, dereference pointer fields before printing, and mark typed
  return values; the strategy example no longer pins a past expiry.
- sell-window godoc, docs, example output and agent guidance describe candidate structures
  neutrally, and the tp50 exit as "bought back for half of the credit or less".
- The Kelly sizing godoc states the half and quarter fractions mathematically and no longer
  endorses one of them.

### Added
- `docs_test.go`, an offline test that fails on an em dash (U+2014), "institutional-grade",
  "should you" or "should I" (also when wrapped across lines) in README.md, llms.txt,
  docs/sell-window.md or any non-test `.go` file, and on an em dash in AGENTS.md.

## [1.7.0] - 2026-12-31

### Added
- Three commands in the `flashalpha` command-line tool (`cmd/flashalpha`), standard
  library only. `levels`, `gex`, `greeks` and `version` are unchanged.
  - `flashalpha iv --spot S --strike K --dte D --price P [--type call|put] [--json]`:
    Black-Scholes-Merton implied volatility as a decimal and as a percent
    (`GET /v1/pricing/iv`, Free). A 422 prints "the API could not determine IV: the
    price is outside the arbitrage-free range".
  - `flashalpha account [--json]`: plan, daily limit, used today, remaining and resets at
    (`GET /v1/account`, Free). `email` and `user_id` are never printed, and `--json`
    removes both.
  - `flashalpha maxpain SYMBOL [--expiration YYYY-MM-DD] [--json]`: max pain strike,
    spot, distance and direction, expiration, put/call OI ratio, pin probability, dealer
    alignment with gamma flip, call wall and put wall, and up to 5 expiries
    (`GET /v1/maxpain/{symbol}`, Basic). The API's `signal` field and the alignment
    description are left out of the text and of `--json`. A 403 names the required plan
    (Basic, or Growth for a futures symbol such as `ES=F`, when the API does not name one).
  - Arguments are checked before any request (finite numbers, spot, strike and price
    above 0, dte 0 or more, a real date); a usage error exits 2. Exit codes stay 0/1/2.

### Fixed
- The `Client.MaxPain` doc comment now says Basic+, the plan the endpoint needs (it said
  Growth+).

## [1.6.0] - 2026-12-31

### Added
- **`flashalpha` command-line tool** (`cmd/flashalpha`), installed with
  `go install github.com/FlashAlpha-lab/flashalpha-go/cmd/flashalpha@latest`. Standard
  library only, and every command works on a Free key for stocks such as AAPL (`gex` for
  one expiry after today; ETFs and indexes need Basic, a same-day expiry needs Growth):
  - `flashalpha levels SYMBOL [--json]`: spot, call wall, put wall, gamma flip with its
    status, max positive and negative gamma, highest open interest strike
    (`GET /v1/exposure/levels/{symbol}`).
  - `flashalpha gex SYMBOL [--expiration next|YYYY-MM-DD] [--top N] [--json]`: net GEX,
    gamma flip with its status and the top N strikes by |net GEX|. `next` (the default)
    picks the first listed expiry after today's New York date from
    `GET /v1/options/{ticker}`, then calls `GET /v1/exposure/gex/{symbol}` for it.
  - `flashalpha greeks --spot S --strike K --dte D --sigma V [--type call|put] [--json]`:
    BSM price and Greeks (`GET /v1/pricing/greeks`).
  - `flashalpha version`.
  - The key comes only from `FLASHALPHA_API_KEY` and is never printed. Exit codes: 0
    success, 1 API or network error, 2 usage error or missing key. A 403 prints the
    current and required plan, and `try_instead` when the API sends it. An empty or
    invalid response, or output that cannot be written, exits 1.

### Changed
- `APIError` (and every error type built on it) now replaces the client's API key with
  `***` in `Message` and in the property names and string values of `Response`, so
  errors can be logged safely. No public signature changed.
- The client no longer forwards the `X-Api-Key` header once a redirect leaves the
  original host or moves from https to http, even if a later redirect comes back.
- `Client` now has `String` and `GoString` methods that leave the API key out, so
  printing a client with `%v`, `%+v` or `%#v` does not show it.

## [1.5.0] - 2026-11-19

### Added
- **expiry impact** (`client.ExpiryImpact(ctx, symbol, ...ExpiryImpactOption)`) for `GET /v1/exposure/expiry-impact/{symbol}`: Compares the current SPY or QQQ gamma distribution with the same captured inputs after excluding one expiry. Requires Growth or higher. Returns `*ExpiryImpactResponse`; options `WithExpiryImpactExpiry` and `WithExpiryImpactLimit`.
- **strike dependency** (`client.StrikeDependency(ctx, symbol, strike)`) for `GET /v1/exposure/strike-dependency/{symbol}`: Attributes the gamma at one exact observed SPY or QQQ strike to its expiries: does the level depend on a single maturity? Requires Growth or higher. Returns `*StrikeDependencyResponse`.

## [1.4.0] - 2026-11-06

### Added
- **sell-window** (`client.SellWindow(ctx, symbol)`) for `GET /v1/strategies/sell-window/{symbol}`: `sell`, `skip` or `unavailable` for four listed expiries on SPY, QQQ and IWM, with candidate structures on a sell (strikes, quotes, exit rule). More than 5 million backtests led to this endpoint. Live answers need Basic or higher through November 2026, and Growth or higher from December 1, 2026. Backtesting any past session needs Alpha or higher.
- **`SellWindowResponse`** with typed windows, candidates and legs. It has its own shape, not the strategy decision envelope.
- `docs/sell-window.md`, a full reference with the backtest, FAQ and links.

## [1.3.0] - 2026-08-25

### Added
- **`data_as_of` response envelope.** Every successful response now carries
  `data_as_of`, reporting when each upstream feed last delivered to the node that
  answered: equity and index spot, their option chains, futures and futures
  options, the classified trade tape, settled open interest, and the macro series,
  each reported separately because they arrive over different pipes and fail
  independently. `endpoint_version` identifies the deployment that produced the
  response.
- **`DataAsOf`** type and a `ResponseEnvelope` struct embedded in all 83 response
  types. Because the embed is anonymous, `encoding/json` flattens it: the wire
  shape is unchanged and both fields are promoted, so they read as
  `gex.DataAsOf` and `gex.EndpointVersion`. Previously `json.Unmarshal` bound only
  declared fields, so the envelope arrived and was discarded.
- Feed fields are `*string`, so a feed the node has not seen is `nil` rather than
  an empty string. Absent envelopes leave `DataAsOf` nil, so existing code is
  unaffected.

### Notes
- Read each feed against its own cadence rather than against `as_of`. Settled open
  interest dated to the previous session's close is correct, since it is published
  once per session; an options feed an hour behind during the regular session is
  not.
- A `nil` means that node has not seen that feed, not that it is broken.
- The field evidences that a feed delivered recently. It does not assert that every
  contract in a chain is equally current.
- Endpoints returning a bare JSON array carry the same information in the
  `X-Data-As-Of` and `X-Endpoint-Version` response headers.

## [1.1.0] - 2026-06-08

Full parity with the expanded FlashAlpha analytics API. ~33 new endpoints added,
each with an untyped method (`map[string]interface{}`) and a strongly-typed
`*Typed` variant. All existing method signatures remain backward-compatible -
new parameters are added as optional functional options.

### Added

- **Strategy Signals (10 endpoints):** `StrategyFlowAnomaly`,
  `StrategyExpiryPositioning`, `StrategyZeroDte`, `StrategyDealerRegime`,
  `StrategyVolCarry`, `StrategyYieldEnhancement`, `StrategySurfaceAnomaly`,
  `StrategySkew`, `StrategyTermStructure`, `StrategyTailPricing` - all return the
  shared `StrategyDecisionResponse` envelope (decision / score / confidence /
  regime / best_structures / why / avoid_if / data_quality). Tunable via
  `WithStrategyExpiry`, `WithStrategyMinOpenInterest`, `WithStrategyWingWidth`,
  `WithStrategyTargetShortDelta`, `WithStrategyMaxWidth`, `WithStrategyMinCredit`,
  `WithStrategyTargetDelta`, `WithStrategyStructure`,
  `WithStrategyExcludeEarningsBeforeExpiry`.
- **Earnings analytics (8 endpoints):** `EarningsCalendar`,
  `EarningsExpectedMove`, `EarningsHistory`, `EarningsIvCrush`, `EarningsVrp`,
  `EarningsDealerPositioning`, `EarningsStrategies`, `EarningsScreener` (with
  their `*Typed` variants and `WithEarnings*` options).
- **Multi-leg structures (POST, pure-math):** `StructurePnl` /
  `StructureGreeks` with `StructurePnlRequest` / `StructureGreeksRequest` and
  typed responses (payoff curve, breakevens, max P/L; aggregate position Greeks).
- **Zero-DTE Flow:** `FlowZeroDteSnapshot`, `FlowZeroDteSeries`,
  `FlowZeroDteHedgeFlow`, `FlowZeroDteHeatmap`, `FlowZeroDteStrikeFlow`
  (`WithZeroDteFlowBar`, `WithZeroDteFlowMinutes`, `WithZeroDteFlowSide`,
  `WithZeroDteFlowMetric`, `WithZeroDteFlowMode`).
- **Flow extras:** `FlowDealerPremium`, `FlowStockBars` (`WithBarsMinutes`).
- **Exposure extras:** `ExposureSheet` (`WithSheetExpiration`/`WithSheetMinOI`),
  `ExposureTermStructure`, `ExposureBasket` (`WithBasketWeights`),
  `ExposureOiDiff` (`WithOiDiffTopN`).
- **Volatility / macro:** `Liquidity`, `SkewTerm`, `SpotVolCorrelation`,
  `ExpectedMove` (`WithExpectedMoveExpiry`), `Dispersion`
  (`WithDispersionWeights`/`WithDispersionHorizonDays`), `SurfaceSvi`,
  `VrpHistory` (`WithVrpHistoryDays`), `VixState`, `Universe`
  (`WithUniverseSort`/`WithUniverseLimit`).
- **Screener:** `ScreenerFields` - enumerate screener fields + operators.
- New `examples/strategy_earnings_structures/main.go` exercising the strategy,
  earnings, and structure families.
- Unit tests (mock HTTP) for every new method asserting path, query params, and
  typed response shape.

### Changed

- `Vrp` gains the optional `WithVrpDate(date)` option to request a historical
  session snapshot instead of the live one.
- `ZeroDte` / `ZeroDteTyped` gain the optional `WithZeroDteExpiry(expiry)` option
  to target 1DTE/2DTE/any expiry via the same 0DTE selector. (Fix: the `expiry`
  param is now forwarded by the typed variant as well as the untyped one.)

### Notes

- No breaking changes. All previously published method signatures are preserved.
- README, `llms.txt`, and `AGENTS.md` updated to document the new endpoint
  families for SEO and LLM discovery.

## [1.0.1] - 2025-05-21

- Add live Flow API tier (24 endpoints) incl. flow signals; audit fixes.

## [1.0.0] - 2025-05-15

- Initial GA release.
