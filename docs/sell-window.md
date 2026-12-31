# sell-window: sell or skip per expiry (SPY, QQQ, IWM)

`GET https://lab.flashalpha.com/v1/strategies/sell-window/{symbol}`

sell-window gives one answer per session for SPY, QQQ and IWM. For four listed expiries it returns an action of `sell`, `skip` or `unavailable`, and on a `sell` it lists candidate structures (short put, short strangle, put credit spread and others) with strikes from the option chain, each contract's delta and quote, the credit at mid and the exit rule. It is data about option-selling sessions, not investment advice.

## What `SellWindow(ctx, symbol)` returns

`client.SellWindow(ctx, symbol)` returns a `*SellWindowResponse`:

- `Symbol` and `Session`: the symbol and the trading session the answer applies to (`yyyy-MM-dd`).
- `Windows`: always four entries, in this order: the same-day expiry, then the expiries closest to one week, two weeks and one month out. Each `SellWindowWindow` has:
  - `Expiry` and `DaysToExpiry`: the listed expiry the window covers (`nil` when no listed expiry falls in its range).
  - `Action`: `sell`, `skip` or `unavailable`. `skip` means no new trade at that expiry. `unavailable` means no answer (a symbol outside coverage or a missing day of data) and reads like a skip.
  - `Candidates`: set only when `Action` is `sell`. Each `SellWindowCandidate` has a `Structure`, an `Exit` rule, the `Legs` of one unit (side, quantity, type, strike, delta, bid, ask) and `MidCredit` (per share).
- `Spot`, `QuotedAt` and `LegsIndicative`: set when a window sells and an option chain could be loaded.

## Call it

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

Runnable example: [`examples/sell_window/main.go`](https://github.com/FlashAlpha-lab/flashalpha-go/blob/main/examples/sell_window/main.go)

```bash
FLASHALPHA_API_KEY=... go run ./examples/sell_window SPY
```

The answer is set from the previous session's close and stays fixed for the session. It switches at the close (16:00 ET, 13:00 ET on early-close days): before the close it is for the current session, after the close and on closed days it is for the next session.

Without an SDK:

```bash
curl "https://lab.flashalpha.com/v1/strategies/sell-window/SPY" \
  -H "X-Api-Key: YOUR_API_KEY"
```

## Read the answer

A skip session:

> Sample data: synthetic values, trimmed, not market data. Your key returns live numbers in the same shape.

```json
{
  "symbol": "SPY",
  "session": "2030-01-08",
  "windows": [
    { "expiry": "2030-01-08", "days_to_expiry": 0, "action": "skip" },
    { "expiry": "2030-01-15", "days_to_expiry": 7, "action": "skip" },
    { "expiry": "2030-01-22", "days_to_expiry": 14, "action": "skip" },
    { "expiry": "2030-02-07", "days_to_expiry": 30, "action": "skip" }
  ]
}
```

A sell session (one window and one candidate shown):

> Sample data: synthetic values, trimmed, not market data. Your key returns live numbers in the same shape.

```json
{
  "symbol": "SPY",
  "session": "2030-01-10",
  "spot": 700.0,
  "quoted_at": "2030-01-10T14:35:00Z",
  "legs_indicative": false,
  "windows": [
    { "expiry": "2030-01-10", "days_to_expiry": 0, "action": "sell",
      "candidates": [
        { "structure": "short_put", "exit": "expiry",
          "legs": [ { "side": "sell", "quantity": 1, "type": "put", "strike": 690, "delta": -0.2, "bid": 0.5, "ask": 0.6 } ],
          "mid_credit": 0.55 }
      ] }
  ]
}
```

| Field | Meaning |
|---|---|
| `symbol`, `session` | The symbol and the trading session the answer applies to (`yyyy-MM-dd`). |
| `spot`, `quoted_at`, `legs_indicative` | Present when a window sells and an option chain could be loaded. `legs_indicative: true` means the quotes are from before that session's 09:35 ET entry: call again at or after 09:35 ET for the session's candidate strikes. |
| `windows[]` | Always four entries: the same-day expiry, then the expiries closest to one week, two weeks and one month out. |
| `windows[].expiry`, `days_to_expiry` | The listed expiry this window covers. Absent when no listed expiry falls in the range. |
| `windows[].action` | `sell`, `skip` or `unavailable`. `unavailable` reads like a skip. |
| `windows[].candidates[]` | Present only on `sell`. Can be empty: a structure whose legs cannot all be found in the chain is left out. |
| `candidates[].structure` | `short_put`, `short_call`, `short_strangle`, `short_straddle`, `tail_hedged_put`, `put_credit_spread` or `put_bwb`. |
| `candidates[].exit` | `expiry`: hold to expiration. `tp50`: close once the position can be bought back for half of the credit or less, otherwise hold to expiration. |
| `candidates[].legs[]` | `side`, `quantity`, `type`, `strike`, `delta`, `bid`, `ask` for one unit of the structure. Absent when no chain could be loaded. |
| `candidates[].mid_credit` | Net credit per share at mid. Multiply by 100 for one unit in dollars. |

## How strikes are picked

Only out-of-the-money contracts with a bid above zero, a bid/ask spread of at most 20% of the mid and open interest of at least 250. Among those, the contract whose delta is closest to the structure's target and within 0.05 of it; ties go to the tighter spread, then the higher open interest. A structure whose legs cannot all be found in the chain is left out, because the backtest could not have filled it either.

## The backtest

The answer comes from backtests on SPY, QQQ and IWM. Each answer uses only the previous session's close, and the backtested trades entered at 09:35 ET. The method and every backtested trade are in [the backtest article](https://flashalpha.com/articles/sell-window-backtest-every-trade-2018-2026).

Past results do not guarantee future returns, and short options can lose more than the premium collected. The skip action applies to new trades, so it does not cover open positions. This is data, not investment advice.

## Forward test

A paper bot follows the sell-window endpoint every session and posts the day's call and P&L on [Discord](https://discord.gg/UtH22J8df2).

## Plans

Live answers need Growth or higher (Basic or higher through November 2026). Past sessions are on the historical API with `?at=`: Growth covers the last 12 months, Alpha any past session. See [plans](https://flashalpha.com/pricing).

## FAQ

### What does sell-window return?

For SPY, QQQ and IWM it returns `sell`, `skip` or `unavailable` for four listed expiries, with candidate structures on a `sell`, for the session in `session`: the current session before the close, the next session after the close and on closed days. It is data, not investment advice.

### When does it say skip?

When the answer for that expiry is `skip`, there are no candidates. The research behind it is in [When not to sell options](https://flashalpha.com/articles/when-not-to-sell-options-negative-gamma-spy-qqq-short-premium-backtest).

### Which strikes does it list?

On a sell, `candidates` lists structures with concrete strikes from the option chain, each contract's delta and quote, the credit at mid and the exit rule. The contract rules are in [How strikes are picked](#how-strikes-are-picked).

### Does it predict selloffs or market direction?

No. It does not forecast direction, and the skip action applies to new trades, so it does not cover open positions.

### Can I check past answers?

Yes. Replay the last 12 months on Growth, or any past session on Alpha, with [flashalpha-historical-go](https://github.com/FlashAlpha-lab/flashalpha-historical-go) or the [historical API](https://flashalpha.com/docs/historical-sell-window).

### Which symbols does it cover?

SPY, QQQ and IWM. Any other symbol returns HTTP 200 with every window `unavailable`.

### Which plan do I need?

Growth or higher for live answers (Basic or higher through November 2026). The historical API needs Growth or higher: Growth covers the last 12 months, Alpha any past session.

### How is it different from the other strategy endpoints?

The other `/v1/strategies/*` endpoints score one trade idea in a shared decision envelope. sell-window answers one question per expiry and has its own response shape, with no score.

## Links

- [API docs](https://flashalpha.com/docs/lab-api-strategies-sell-window)
- [Historical API docs](https://flashalpha.com/docs/historical-sell-window)
- [Trading guide: how sell-window works](https://flashalpha.com/articles/complete-guide-trading-sell-window-spy-qqq-iwm)
- [The backtest: every trade, 2018 to 2026](https://flashalpha.com/articles/sell-window-backtest-every-trade-2018-2026)
- [When not to sell options: the study that started this research](https://flashalpha.com/articles/when-not-to-sell-options-negative-gamma-spy-qqq-short-premium-backtest)
- [Plans](https://flashalpha.com/pricing)
- [Discord: the live forward test](https://discord.gg/UtH22J8df2)

## Other languages

- Python: [flashalpha-python](https://github.com/FlashAlpha-lab/flashalpha-python)
- JavaScript / TypeScript: [flashalpha-js](https://github.com/FlashAlpha-lab/flashalpha-js)
- Java: [flashalpha-java](https://github.com/FlashAlpha-lab/flashalpha-java)
- .NET: [flashalpha-dotnet](https://github.com/FlashAlpha-lab/flashalpha-dotnet)
- Backtesting (Go): [flashalpha-historical-go](https://github.com/FlashAlpha-lab/flashalpha-historical-go)

Keywords: sell or skip, option selling API, short premium risk filter, 0DTE sell or skip, SPY QQQ IWM option selling, options chain, dealer positioning, gamma exposure.
