// Package ai gives LLM agents written in Go ready tools for the FlashAlpha
// options analytics API: gamma exposure (GEX) by strike, key dealer
// positioning levels (call wall, put wall, gamma flip), option expirations of
// an options chain, stock quotes, Black-Scholes-Merton option Greeks and
// implied volatility, max pain and the exposure summary.
//
// ToolSchemas returns the tool definitions as []map[string]any in the JSON
// wire shape of the OpenAI Chat Completions API, the OpenAI Responses API or
// the Anthropic Messages API: ready to put in a plain HTTP request body, or to
// marshal to JSON and unmarshal into the typed tool parameters of openai-go or
// anthropic-sdk-go.
// A Runner executes the tool call the model returns and gives back a
// JSON-ready map, or {"error": {...}} when the call cannot be made:
//
//	runner, err := ai.NewRunner("", ai.TierFree) // reads FLASHALPHA_API_KEY
//	if err != nil {
//		log.Fatal(err)
//	}
//	result := runner.Run(ctx, "flashalpha_key_levels", json.RawMessage(`{"symbol":"AAPL"}`))
//
// The tool names are the same as in the Python SDK's flashalpha.ai module. Six
// tools work on a Free key (TierFree); TierBasic adds flashalpha_max_pain and
// TierGrowth adds flashalpha_exposure_summary.
//
// The package uses only the standard library and the flashalpha client. It
// embeds the time zone database (time/tzdata), so today's New York date, used
// by flashalpha_gex with expiration "next", works on systems without one.
//
// Docs: https://flashalpha.com/docs
package ai

import (
	"errors"
	"strings"
)

// Format is the tool definition shape of an LLM API.
type Format string

const (
	// FormatOpenAI is the OpenAI Chat Completions shape:
	// {"type": "function", "function": {"name", "description", "parameters"}}.
	FormatOpenAI Format = "openai"
	// FormatOpenAIResponses is the OpenAI Responses API shape:
	// {"type": "function", "name", "description", "parameters", "strict": false}.
	FormatOpenAIResponses Format = "openai_responses"
	// FormatAnthropic is the Anthropic Messages API shape:
	// {"name", "description", "input_schema"}.
	FormatAnthropic Format = "anthropic"
)

// Tier is the FlashAlpha plan the tools are offered for. A tool is listed,
// and run, only when the tier covers its endpoint.
type Tier string

const (
	// TierFree offers the six Free-plan tools.
	TierFree Tier = "free"
	// TierBasic adds flashalpha_max_pain (Basic plan or higher).
	TierBasic Tier = "basic"
	// TierGrowth adds flashalpha_exposure_summary (Growth plan or higher).
	TierGrowth Tier = "growth"
)

// Tool names.
const (
	toolKeyLevels         = "flashalpha_key_levels"
	toolOptionExpirations = "flashalpha_option_expirations"
	toolGex               = "flashalpha_gex"
	toolStockQuote        = "flashalpha_stock_quote"
	toolBsmGreeks         = "flashalpha_bsm_greeks"
	toolImpliedVol        = "flashalpha_implied_volatility"
	toolMaxPain           = "flashalpha_max_pain"
	toolExposureSummary   = "flashalpha_exposure_summary"
)

// Limits of the numeric tool arguments, checked before any request.
const (
	maxPrice     = 10_000_000 // spot, strike and option price
	maxDTE       = 3650       // days to expiration
	maxSigma     = 10         // annualized volatility as a decimal (1000%)
	maxRate      = 1          // |r| and |q| as decimals (100%)
	maxSymbolLen = 20
)

// tierRank orders the tiers; a tool is available when its plan's rank is at
// or below the tier's.
var tierRank = map[Tier]int{TierFree: 0, TierBasic: 1, TierGrowth: 2}

// planName is how a tier is named in error results ("Basic", "Growth").
var planName = map[Tier]string{TierFree: "Free", TierBasic: "Basic", TierGrowth: "Growth"}

var (
	errUnknownFormat = errors.New("ai: unknown format; use FormatOpenAI, FormatOpenAIResponses or FormatAnthropic")
	errUnknownTier   = errors.New("ai: unknown tier; use TierFree, TierBasic or TierGrowth")
)

// toolDef is one tool: its name, description, the plan it needs and the JSON
// Schema of its arguments.
type toolDef struct {
	name        string
	description string
	plan        Tier
	parameters  func() map[string]any
}

const symbolDescription = "Underlying ticker symbol, for example AAPL. A Free key covers single stocks on the Free list; " +
	"ETFs such as SPY and QQQ and indexes such as SPX need Basic or higher, and CME futures (ES=F) need Growth or higher."

func symbolSchema() map[string]any {
	return map[string]any{
		"type":        "string",
		"description": symbolDescription,
		"minLength":   1,
		"maxLength":   maxSymbolLen,
	}
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	req := make([]any, len(required))
	for i, r := range required {
		req[i] = r
	}
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             req,
		"additionalProperties": false,
	}
}

func symbolOnly() map[string]any {
	return objectSchema(map[string]any{"symbol": symbolSchema()}, "symbol")
}

func positiveNumber(description string, maximum float64) map[string]any {
	return map[string]any{"type": "number", "description": description, "exclusiveMinimum": 0, "maximum": maximum}
}

func optionType() map[string]any {
	return map[string]any{
		"type":        "string",
		"enum":        []any{"call", "put"},
		"default":     "call",
		"description": "Option type: call or put. Default call.",
	}
}

func rate(description string) map[string]any {
	return map[string]any{"type": "number", "description": description, "minimum": -maxRate, "maximum": maxRate}
}

func rateProperties(props map[string]any) map[string]any {
	props["r"] = rate("Optional risk-free rate, annualized, as a decimal. The API uses 0.045 when it is left out.")
	props["q"] = rate("Optional dividend yield, annualized, as a decimal. The API uses 0.013 when it is left out.")
	return props
}

// toolDefs returns fresh definitions of every tool, Free tools first.
func toolDefs() []toolDef {
	return []toolDef{
		{
			name: toolKeyLevels,
			description: "Key options exposure levels of one underlying symbol (GET /v1/exposure/levels/{symbol}): " +
				"spot (underlying_price), the gamma flip with gamma_flip_status, call wall, put wall, the strikes with " +
				"the largest positive and negative net gamma exposure (GEX), the highest open interest strike and the " +
				"0DTE magnet. Use gamma_flip as a level only when gamma_flip_status is 'available'; any other status " +
				"means the level is unverified or missing. Free plan for single stocks such as AAPL.",
			plan:       TierFree,
			parameters: symbolOnly,
		},
		{
			name: toolOptionExpirations,
			description: "Listed option expirations of one underlying symbol (GET /v1/options/{ticker}, options chain " +
				"metadata), earliest first, with next_expiration: the first listed expiry after today's New York date. " +
				"A same-day (0DTE) expiry is skipped because it needs Growth. Use it to choose an expiration for " +
				"flashalpha_gex or flashalpha_max_pain. Free plan.",
			plan:       TierFree,
			parameters: symbolOnly,
		},
		{
			name: toolGex,
			description: "Gamma exposure (GEX) by strike for one expiry of one underlying symbol " +
				"(GET /v1/exposure/gex/{symbol}?expiration=): net_gex, net_gex_label, the gamma flip, " +
				"underlying_price, and the strikes with the largest |net_gex| (call_gex, put_gex, " +
				"net_gex, open interest, volume and day-over-day open interest change), in strike order. " +
				"expiration 'next' (the default) picks the first listed expiry after today's New York date with one " +
				"extra request. Free plan for one expiry after today on single stocks; a same-day expiry needs Growth.",
			plan: TierFree,
			parameters: func() map[string]any {
				return objectSchema(map[string]any{
					"symbol": symbolSchema(),
					"expiration": map[string]any{
						"type":    "string",
						"default": "next",
						"description": "'next' (the default) for the first listed expiry after today's New York date, " +
							"or one expiry as YYYY-MM-DD, for example from flashalpha_option_expirations.",
					},
				}, "symbol")
			},
		},
		{
			name: toolStockQuote,
			description: "Stock quote of one symbol (GET /stockquote/{ticker}): bid, ask, mid and lastUpdate. mid is " +
				"(bid + ask) / 2, and lastPrice equals mid on this path: it is not a last-trade price. Outside trading " +
				"hours the quote can be from an earlier session. Free plan.",
			plan:       TierFree,
			parameters: symbolOnly,
		},
		{
			name: toolBsmGreeks,
			description: "Black-Scholes-Merton theoretical price and options Greeks of one option (GET /v1/pricing/greeks): " +
				"first order (delta, gamma, theta per day, vega per 1% volatility change, rho), second order (vanna, " +
				"charm, vomma, dual_delta), third order (speed, zomma, color, ultima), lambda and veta. A pure " +
				"calculation from the inputs, with no market data. Free plan.",
			plan: TierFree,
			parameters: func() map[string]any {
				return objectSchema(rateProperties(map[string]any{
					"spot":   positiveNumber("Underlying price, above 0.", maxPrice),
					"strike": positiveNumber("Strike price, above 0.", maxPrice),
					"dte":    positiveNumber("Days to expiration, above 0.", maxDTE),
					"sigma":  positiveNumber("Implied volatility, annualized, as a decimal: 0.18 is 18%.", maxSigma),
					"type":   optionType(),
				}), "spot", "strike", "dte", "sigma")
			},
		},
		{
			name: toolImpliedVol,
			description: "Black-Scholes-Merton implied volatility of one option from its market price (GET /v1/pricing/iv): " +
				"implied_volatility as a decimal (0.18 is 18%) and implied_volatility_pct. An error with status 422 " +
				"means the API could not determine IV because the price is outside the arbitrage-free range. A pure " +
				"calculation from the inputs, with no market data. Free plan.",
			plan: TierFree,
			parameters: func() map[string]any {
				return objectSchema(rateProperties(map[string]any{
					"spot":   positiveNumber("Underlying price, above 0.", maxPrice),
					"strike": positiveNumber("Strike price, above 0.", maxPrice),
					"dte": map[string]any{
						"type": "number", "description": "Days to expiration, 0 or more.",
						"minimum": 0, "maximum": maxDTE,
					},
					"price": positiveNumber("Market option price (mid), above 0.", maxPrice),
					"type":  optionType(),
				}), "spot", "strike", "dte", "price")
			},
		},
		{
			name: toolMaxPain,
			description: "Max pain analysis of one underlying symbol (GET /v1/maxpain/{symbol}): the strike where the " +
				"total payout to option holders is lowest, its distance from spot, the put/call open interest ratio, " +
				"pin probability, dealer alignment with the gamma flip, call wall and put wall, expected move context " +
				"and a multi-expiry calendar. Omit expiration for the full chain. Basic plan or higher.",
			plan: TierBasic,
			parameters: func() map[string]any {
				return objectSchema(map[string]any{
					"symbol": symbolSchema(),
					"expiration": map[string]any{
						"type":        "string",
						"description": "Optional single expiry as YYYY-MM-DD. Leave it out for the full chain with the multi-expiry breakdown.",
					},
				}, "symbol")
			},
		},
		{
			name: toolExposureSummary,
			description: "Exposure summary of one underlying symbol (GET /v1/exposure/summary/{symbol}): net gamma, delta, " +
				"vanna and charm exposure (GEX, DEX, VEX, CHEX), the gamma flip with gamma_flip_status, the gamma " +
				"regime (positive_gamma, negative_gamma or unknown), estimated dealer hedging for a 1% spot move up " +
				"or down, and the same-day (0DTE) share of GEX. Growth plan or higher.",
			plan:       TierGrowth,
			parameters: symbolOnly,
		},
	}
}

func normalizeTier(tier Tier) (Tier, bool) {
	t := Tier(strings.ToLower(strings.TrimSpace(string(tier))))
	_, ok := tierRank[t]
	return t, ok
}

// toolsFor returns the definitions the tier covers, in a fixed order.
func toolsFor(tier Tier) ([]toolDef, error) {
	t, ok := normalizeTier(tier)
	if !ok {
		return nil, errUnknownTier
	}
	var out []toolDef
	for _, d := range toolDefs() {
		if tierRank[d.plan] <= tierRank[t] {
			out = append(out, d)
		}
	}
	return out, nil
}

// ToolNames returns the names of the tools the tier covers: 6 for TierFree,
// 7 for TierBasic and 8 for TierGrowth. An unknown tier returns an error.
func ToolNames(tier Tier) ([]string, error) {
	defs, err := toolsFor(tier)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(defs))
	for i, d := range defs {
		names[i] = d.name
	}
	return names, nil
}

// ToolSchemas returns the tool definitions the tier covers, in the shape of
// the given format: 6 tools for TierFree, 7 for TierBasic, 8 for TierGrowth.
// Each call returns new maps, so a caller may change them. An unknown format
// or tier returns an error that does not repeat the value.
//
// The schemas never ask for an API key: the Runner holds it.
func ToolSchemas(format Format, tier Tier) ([]map[string]any, error) {
	f := Format(strings.ToLower(strings.TrimSpace(string(format))))
	if f != FormatOpenAI && f != FormatOpenAIResponses && f != FormatAnthropic {
		return nil, errUnknownFormat
	}
	defs, err := toolsFor(tier)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		switch f {
		case FormatOpenAI:
			out = append(out, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        d.name,
					"description": d.description,
					"parameters":  d.parameters(),
				},
			})
		case FormatOpenAIResponses:
			out = append(out, map[string]any{
				"type":        "function",
				"name":        d.name,
				"description": d.description,
				"parameters":  d.parameters(),
				"strict":      false,
			})
		case FormatAnthropic:
			out = append(out, map[string]any{
				"name":         d.name,
				"description":  d.description,
				"input_schema": d.parameters(),
			})
		}
	}
	return out, nil
}
