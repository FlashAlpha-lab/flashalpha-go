package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	// Embed the time zone database so today's America/New_York date works on
	// systems without one (Windows, minimal containers).
	_ "time/tzdata"

	flashalpha "github.com/FlashAlpha-lab/flashalpha-go"
)

// keyEnv is the environment variable NewRunner reads when apiKey is empty.
const keyEnv = "FLASHALPHA_API_KEY"

// Defaults and limits of WithMaxStrikes.
const (
	defaultMaxStrikes = 20
	minMaxStrikes     = 1
	maxMaxStrikes     = 500
)

// masked replaces the API key in every result.
const masked = "***"

// Error types of the "error" object a Runner returns.
const (
	ErrTypeUnknownTool     = "unknown_tool"     // the tool name is not one of the tools
	ErrTypeValidation      = "validation"       // the arguments were rejected before any request
	ErrTypeTierRestricted  = "tier_restricted"  // the runner's tier or the API plan does not cover the call (HTTP 403)
	ErrTypeAuthentication  = "authentication"   // the API key was not accepted (HTTP 401)
	ErrTypeNotFound        = "not_found"        // HTTP 404, or no listed expiry after today
	ErrTypeRateLimit       = "rate_limit"       // rate limit or daily quota reached (HTTP 429)
	ErrTypeServer          = "server"           // HTTP 5xx
	ErrTypeAPI             = "api"              // any other HTTP error (400, 422, ...)
	ErrTypeNetwork         = "network"          // the request did not complete
	ErrTypeInvalidResponse = "invalid_response" // an empty or undecodable success body
	ErrTypeInternal        = "internal"         // an unexpected failure inside the runner
)

// now returns the current time. Tests replace it with a fixed clock.
var now = time.Now

type runnerConfig struct {
	maxStrikes int
	baseURL    string
	err        error
}

// RunnerOption configures NewRunner.
type RunnerOption func(*runnerConfig)

// WithMaxStrikes sets how many strikes flashalpha_gex returns: the n strikes
// with the largest |net_gex|, in strike order. n must be 1 to 500; the
// default is 20.
func WithMaxStrikes(n int) RunnerOption {
	return func(c *runnerConfig) {
		if n < minMaxStrikes || n > maxMaxStrikes {
			c.err = fmt.Errorf("ai: max strikes must be %d to %d", minMaxStrikes, maxMaxStrikes)
			return
		}
		c.maxStrikes = n
	}
}

// WithBaseURL sends the requests to another base URL, through
// flashalpha.NewClientWithURL. It is meant for tests with a local server.
// Because the runner sends the API key with every request, the URL must be
// a local test server (http or https on localhost, 127.0.0.1 or ::1) or an
// https URL on flashalpha.com, with no user info, path, query or fragment.
func WithBaseURL(baseURL string) RunnerOption {
	return func(c *runnerConfig) {
		if !allowedBaseURL(baseURL) {
			c.err = errors.New("ai: the base URL must be a local test server or an https URL on flashalpha.com, " +
				"with no user info, path, query or fragment")
			return
		}
		c.baseURL = strings.TrimRight(baseURL, "/")
	}
}

func allowedBaseURL(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || strings.Contains(baseURL, "#") || (u.Path != "" && u.Path != "/") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	loopback := host == "localhost" || host == "::1" || strings.HasPrefix(host, "127.")
	if loopback {
		return u.Scheme == "http" || u.Scheme == "https"
	}
	return u.Scheme == "https" && (host == "flashalpha.com" || strings.HasSuffix(host, ".flashalpha.com"))
}

// Runner executes the tool calls an LLM returns against the FlashAlpha API.
// It is safe for concurrent use. Its String and GoString methods never show
// the API key, and every result it returns has the key replaced with "***".
type Runner struct {
	client     *flashalpha.Client
	apiKey     string
	tier       Tier
	maxStrikes int
}

// NewRunner returns a Runner for the tools the tier covers. An empty apiKey
// reads FLASHALPHA_API_KEY. It returns an error, which never holds the key,
// when no key is set, the tier is unknown or an option is out of range.
func NewRunner(apiKey string, tier Tier, opts ...RunnerOption) (*Runner, error) {
	t, ok := normalizeTier(tier)
	if !ok {
		return nil, errUnknownTier
	}
	cfg := runnerConfig{maxStrikes: defaultMaxStrikes}
	for _, o := range opts {
		if o != nil {
			o(&cfg)
		}
		if cfg.err != nil {
			return nil, cfg.err
		}
	}
	key := strings.TrimSpace(apiKey)
	if key == "" {
		key = strings.TrimSpace(os.Getenv(keyEnv))
	}
	if key == "" {
		return nil, errors.New("ai: no API key: pass one or set " + keyEnv + " (get a free key at https://flashalpha.com)")
	}
	var client *flashalpha.Client
	if cfg.baseURL != "" {
		client = flashalpha.NewClientWithURL(key, cfg.baseURL)
	} else {
		client = flashalpha.NewClient(key)
	}
	return &Runner{client: client, apiKey: key, tier: t, maxStrikes: cfg.maxStrikes}, nil
}

// String describes the runner without its API key.
func (r Runner) String() string {
	return fmt.Sprintf("ai.Runner{tier: %s, maxStrikes: %d, apiKey: %s}", r.tier, r.maxStrikes, masked)
}

// GoString is used by %#v; like String, it leaves the API key out.
func (r Runner) GoString() string { return r.String() }

// Format writes String for every verb (%v, %d, %x, ...), so no format verb
// prints the runner's fields and its API key.
func (r Runner) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, r.String()) }

// Tier returns the tier the runner was built for.
func (r *Runner) Tier() Tier { return r.tier }

// ToolNames returns the names of the tools this runner runs.
func (r *Runner) ToolNames() []string {
	names, _ := ToolNames(r.tier)
	return names
}

// Run executes one tool call: name is the tool name and arguments the JSON
// object the model sent. It returns the API answer as a JSON-ready map. It
// never panics and never returns a Go error: on failure it returns
//
//	{"error": {"type", "message", "status_code", "required_plan", "try_instead"}}
//
// where status_code, required_plan and try_instead are nil when they do not
// apply. The tool, the tier and every argument are checked before any request.
// The API key is replaced with "***" in every string of the result.
func (r *Runner) Run(ctx context.Context, name string, arguments json.RawMessage) (result map[string]any) {
	if r == nil || r.client == nil {
		return errorResult(ErrTypeInternal, "the runner was not built with NewRunner", nil, "", nil)
	}
	defer func() {
		if p := recover(); p != nil {
			result = errorResult(ErrTypeInternal, "the tool call failed inside the runner", nil, "", nil)
		}
		result = r.maskResult(result)
	}()
	if ctx == nil {
		ctx = context.Background()
	}

	def, known := findTool(name)
	if !known {
		all, _ := ToolNames(TierGrowth)
		return errorResult(ErrTypeUnknownTool, "unknown tool; the tools are "+strings.Join(all, ", "), nil, "", nil)
	}
	if tierRank[def.plan] > tierRank[r.tier] {
		return errorResult(ErrTypeTierRestricted,
			fmt.Sprintf("%s needs the %s plan or higher; this runner is for the %s plan", def.name, planName[def.plan], planName[r.tier]),
			nil, planName[def.plan], nil)
	}
	args, err := parseArguments(arguments, def)
	if err != nil {
		return errorResult(ErrTypeValidation, err.Error(), nil, "", nil)
	}

	switch def.name {
	case toolKeyLevels:
		return r.symbolCall(ctx, def, args, r.client.ExposureLevels)
	case toolStockQuote:
		return r.symbolCall(ctx, def, args, r.client.StockQuote)
	case toolExposureSummary:
		return r.symbolCall(ctx, def, args, r.client.ExposureSummary)
	case toolOptionExpirations:
		return r.expirations(ctx, def, args)
	case toolGex:
		return r.gex(ctx, def, args)
	case toolBsmGreeks:
		return r.greeks(ctx, def, args)
	case toolImpliedVol:
		return r.iv(ctx, def, args)
	case toolMaxPain:
		return r.maxPain(ctx, def, args)
	}
	return errorResult(ErrTypeInternal, "the tool has no handler", nil, "", nil)
}

func findTool(name string) (toolDef, bool) {
	for _, d := range toolDefs() {
		if d.name == name {
			return d, true
		}
	}
	return toolDef{}, false
}

// ── tools ────────────────────────────────────────────────────────────────────

func (r *Runner) symbolCall(ctx context.Context, def toolDef, a arguments,
	call func(context.Context, string) (map[string]interface{}, error)) map[string]any {
	sym, err := a.symbol()
	if err != nil {
		return errorResult(ErrTypeValidation, err.Error(), nil, "", nil)
	}
	raw, err := call(ctx, sym)
	if res := r.checkCall(raw, err, def, sym); res != nil {
		return res
	}
	return raw
}

func (r *Runner) expirations(ctx context.Context, def toolDef, a arguments) map[string]any {
	sym, err := a.symbol()
	if err != nil {
		return errorResult(ErrTypeValidation, err.Error(), nil, "", nil)
	}
	chain, err := r.client.OptionsTyped(ctx, sym)
	if err != nil {
		return r.fromError(err, def, sym)
	}
	if chain.Symbol == "" && chain.Expirations == nil {
		return errorResult(ErrTypeInvalidResponse, "the API returned an empty or invalid response", nil, "", nil)
	}
	today, err := newYorkToday()
	if err != nil {
		return errorResult(ErrTypeInternal, err.Error(), nil, "", nil)
	}
	dates := make([]string, 0, len(chain.Expirations))
	for _, e := range chain.Expirations {
		if d := strings.TrimSpace(e.Expiration); isDate(d) {
			dates = append(dates, d)
		}
	}
	sort.Strings(dates)
	var next any
	if n := nextExpiration(chain.Expirations, today); n != "" {
		next = n
	}
	symbol := chain.Symbol
	if symbol == "" {
		symbol = sym
	}
	exps := make([]any, len(dates))
	for i, d := range dates {
		exps[i] = d
	}
	return map[string]any{
		"symbol":          symbol,
		"today_new_york":  today,
		"next_expiration": next,
		"expirations":     exps,
		"count":           len(dates),
	}
}

func (r *Runner) gex(ctx context.Context, def toolDef, a arguments) map[string]any {
	sym, err := a.symbol()
	if err != nil {
		return errorResult(ErrTypeValidation, err.Error(), nil, "", nil)
	}
	exp, set, err := a.str("expiration")
	if err != nil {
		return errorResult(ErrTypeValidation, err.Error(), nil, "", nil)
	}
	exp = strings.TrimSpace(exp)
	if !set || strings.EqualFold(exp, "next") {
		exp = "next"
	} else if !isDate(exp) {
		return errorResult(ErrTypeValidation, "expiration must be 'next' or a date as YYYY-MM-DD", nil, "", nil)
	}
	sameDay := false

	if exp == "next" {
		chain, err := r.client.OptionsTyped(ctx, sym)
		if err != nil {
			return r.fromError(err, def, sym)
		}
		if chain.Symbol == "" && chain.Expirations == nil {
			return errorResult(ErrTypeInvalidResponse, "the API returned an empty or invalid response", nil, "", nil)
		}
		today, err := newYorkToday()
		if err != nil {
			return errorResult(ErrTypeInternal, err.Error(), nil, "", nil)
		}
		exp = nextExpiration(chain.Expirations, today)
		if exp == "" {
			return errorResult(ErrTypeNotFound, "no listed "+sym+" expiration after "+today+" (New York date)", nil, "", nil)
		}
	} else if today, err := newYorkToday(); err == nil && exp == today {
		sameDay = true
	}

	raw, err := r.client.Gex(ctx, sym, flashalpha.WithExpiration(exp))
	if res := r.checkCall(raw, err, def, sym); res != nil {
		// A same-day (0DTE) expiry needs the Growth plan or higher, whatever
		// the symbol, unless the API names the plan itself.
		var tier *flashalpha.TierRestrictedError
		if sameDay && errors.As(err, &tier) && tier.RequiredPlan == "" {
			if e, ok := res["error"].(map[string]any); ok {
				e["required_plan"] = planName[TierGrowth]
			}
		}
		return res
	}
	rows, _ := raw["strikes"].([]interface{})
	top := topStrikes(rows, r.maxStrikes)
	out := make(map[string]any, len(raw)+4)
	for k, v := range raw {
		out[k] = v
	}
	out["expiration"] = exp
	out["strikes"] = top
	out["strikes_total"] = len(rows)
	out["strikes_returned"] = len(top)
	out["max_strikes"] = r.maxStrikes
	return out
}

func (r *Runner) greeks(ctx context.Context, def toolDef, a arguments) map[string]any {
	p := flashalpha.GreeksParams{}
	var err error
	if p.Spot, err = a.number("spot", true, 0, false, maxPrice); err == nil {
		if p.Strike, err = a.number("strike", true, 0, false, maxPrice); err == nil {
			if p.DTE, err = a.number("dte", true, 0, false, maxDTE); err == nil {
				if p.Sigma, err = a.number("sigma", true, 0, false, maxSigma); err == nil {
					if p.Type, err = a.optionType(); err == nil {
						p.R, p.Q, err = a.rates()
					}
				}
			}
		}
	}
	if err != nil {
		return errorResult(ErrTypeValidation, err.Error(), nil, "", nil)
	}
	raw, err := r.client.Greeks(ctx, p)
	if res := r.checkCall(raw, err, def, ""); res != nil {
		return res
	}
	return raw
}

func (r *Runner) iv(ctx context.Context, def toolDef, a arguments) map[string]any {
	p := flashalpha.IVParams{}
	var err error
	if p.Spot, err = a.number("spot", true, 0, false, maxPrice); err == nil {
		if p.Strike, err = a.number("strike", true, 0, false, maxPrice); err == nil {
			if p.DTE, err = a.number("dte", true, 0, true, maxDTE); err == nil {
				if p.Price, err = a.number("price", true, 0, false, maxPrice); err == nil {
					if p.Type, err = a.optionType(); err == nil {
						p.R, p.Q, err = a.rates()
					}
				}
			}
		}
	}
	if err != nil {
		return errorResult(ErrTypeValidation, err.Error(), nil, "", nil)
	}
	raw, err := r.client.IV(ctx, p)
	var apiErr *flashalpha.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == 422 {
		msg := "the API could not determine IV: the price is outside the arbitrage-free range"
		if apiErr.Message != "" {
			msg += ": " + apiErr.Message
		}
		return errorResult(ErrTypeAPI, msg, 422, "", nil)
	}
	if res := r.checkCall(raw, err, def, ""); res != nil {
		return res
	}
	return raw
}

func (r *Runner) maxPain(ctx context.Context, def toolDef, a arguments) map[string]any {
	sym, err := a.symbol()
	if err != nil {
		return errorResult(ErrTypeValidation, err.Error(), nil, "", nil)
	}
	exp, set, err := a.str("expiration")
	if err != nil {
		return errorResult(ErrTypeValidation, err.Error(), nil, "", nil)
	}
	var opts []flashalpha.MaxPainOption
	if set {
		exp = strings.TrimSpace(exp)
		if !isDate(exp) {
			return errorResult(ErrTypeValidation, "expiration must be a date as YYYY-MM-DD", nil, "", nil)
		}
		opts = append(opts, flashalpha.WithMaxPainExpiration(exp))
	}
	raw, err := r.client.MaxPain(ctx, sym, opts...)
	if res := r.checkCall(raw, err, def, sym); res != nil {
		return res
	}
	return raw
}

// ── expiry choice and ranking ────────────────────────────────────────────────

// newYorkToday returns today's date in America/New_York as YYYY-MM-DD.
func newYorkToday() (string, error) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return "", fmt.Errorf("load the America/New_York time zone: %w", err)
	}
	return now().In(loc).Format("2006-01-02"), nil
}

// nextExpiration returns the earliest listed expiration strictly after today
// (YYYY-MM-DD), or "" when there is none. Same-day and past dates are
// skipped, because a same-day (0DTE) expiry needs the Growth plan.
func nextExpiration(exps []flashalpha.OptionsExpiration, today string) string {
	best := ""
	for _, e := range exps {
		d := strings.TrimSpace(e.Expiration)
		if !isDate(d) {
			continue
		}
		if d > today && (best == "" || d < best) {
			best = d
		}
	}
	return best
}

// topStrikes keeps the n rows with the largest |net_gex| and returns them in
// strike order. Rows without a numeric strike and net_gex are left out.
func topStrikes(rows []interface{}, n int) []any {
	type row struct {
		strike, netGex float64
		value          map[string]interface{}
	}
	kept := make([]row, 0, len(rows))
	for _, v := range rows {
		m, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		s, ok1 := m["strike"].(float64)
		g, ok2 := m["net_gex"].(float64)
		if !ok1 || !ok2 {
			continue
		}
		kept = append(kept, row{strike: s, netGex: g, value: m})
	}
	sort.SliceStable(kept, func(i, j int) bool {
		ai, aj := math.Abs(kept[i].netGex), math.Abs(kept[j].netGex)
		if ai != aj {
			return ai > aj
		}
		return kept[i].strike < kept[j].strike
	})
	if len(kept) > n {
		kept = kept[:n]
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].strike < kept[j].strike })
	out := make([]any, len(kept))
	for i, k := range kept {
		out[i] = k.value
	}
	return out
}

// ── errors ───────────────────────────────────────────────────────────────────

func errorResult(typ, message string, status any, requiredPlan string, tryInstead any) map[string]any {
	var plan any
	if requiredPlan != "" {
		plan = requiredPlan
	}
	return map[string]any{"error": map[string]any{
		"type":          typ,
		"message":       message,
		"status_code":   status,
		"required_plan": plan,
		"try_instead":   tryInstead,
	}}
}

// checkCall returns an error result for a failed call or an empty success
// body, or nil when raw can be returned.
func (r *Runner) checkCall(raw map[string]interface{}, err error, def toolDef, sym string) map[string]any {
	if err != nil {
		return r.fromError(err, def, sym)
	}
	if len(raw) == 0 {
		return errorResult(ErrTypeInvalidResponse, "the API returned an empty or invalid response", nil, "", nil)
	}
	return nil
}

// fromError maps an SDK error to an error result.
func (r *Runner) fromError(err error, def toolDef, sym string) map[string]any {
	var auth *flashalpha.AuthenticationError
	var tier *flashalpha.TierRestrictedError
	var notFound *flashalpha.NotFoundError
	var rate *flashalpha.RateLimitError
	var server *flashalpha.ServerError
	var api *flashalpha.APIError
	switch {
	case errors.As(err, &auth):
		return errorResult(ErrTypeAuthentication,
			"the API key was not accepted (HTTP 401): "+auth.Message+". Check the key in "+keyEnv+".", 401, "", nil)
	case errors.As(err, &tier):
		plan := tier.RequiredPlan
		if plan == "" {
			plan = fallbackPlan(def, sym)
		}
		msg := "your plan does not cover this request (HTTP 403): " + tier.Message
		if tier.CurrentPlan != "" {
			msg += " (current plan: " + tier.CurrentPlan + ")"
		}
		return errorResult(ErrTypeTierRestricted, msg, 403, plan, tryInstead(tier.Response))
	case errors.As(err, &rate):
		msg := "rate limit or daily quota reached (HTTP 429): " + rate.Message
		if rate.RetryAfter > 0 {
			msg += fmt.Sprintf(" (retry after %d seconds)", rate.RetryAfter)
		}
		return errorResult(ErrTypeRateLimit, msg, 429, "", nil)
	case errors.As(err, &notFound):
		return errorResult(ErrTypeNotFound, "not found (HTTP 404): "+notFound.Message, 404, "", nil)
	case errors.As(err, &server):
		return errorResult(ErrTypeServer, fmt.Sprintf("server error (HTTP %d): %s", server.StatusCode, server.Message), server.StatusCode, "", nil)
	case errors.As(err, &api):
		return errorResult(ErrTypeAPI, fmt.Sprintf("API error (HTTP %d): %s", api.StatusCode, api.Message), api.StatusCode, "", nil)
	case errors.As(err, new(*json.UnmarshalTypeError)), errors.As(err, new(*json.SyntaxError)):
		return errorResult(ErrTypeInvalidResponse, "the API response could not be decoded", nil, "", nil)
	default:
		return errorResult(ErrTypeNetwork, "the request did not complete: "+strings.TrimPrefix(err.Error(), "flashalpha: "), nil, "", nil)
	}
}

// fallbackPlan names the plan of a 403 whose body names none. On a Free
// endpoint the symbol needs the higher plan: Growth for CME futures (=F),
// Basic for ETFs, indexes and stocks outside the Free list.
func fallbackPlan(def toolDef, sym string) string {
	if strings.HasSuffix(sym, "=F") {
		return planName[TierGrowth]
	}
	if def.plan != TierFree {
		return planName[def.plan]
	}
	return planName[TierBasic]
}

// tryInstead returns the try_instead hint of a 403 body when it is an API
// path (/v1/... or /stockquote/...), or nil.
func tryInstead(body map[string]interface{}) any {
	s, ok := body["try_instead"].(string)
	if !ok {
		return nil
	}
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "/v1/") && !strings.HasPrefix(s, "/stockquote/") {
		return nil
	}
	return s
}

// ── masking ──────────────────────────────────────────────────────────────────

// keyForms returns the key as written and as it reads once JSON-escaped,
// quoted or URL-encoded, longest first.
func keyForms(key string) []string {
	forms := []string{}
	add := func(s string) {
		if s == "" {
			return
		}
		for _, f := range forms {
			if f == s {
				return
			}
		}
		forms = append(forms, s)
	}
	// unquote strips only the one pair of quotes an encoder adds, so a key
	// that ends in `"` keeps its escaped quote.
	unquote := func(s string) string { return strings.TrimSuffix(strings.TrimPrefix(s, `"`), `"`) }
	add(key)
	if b, err := json.Marshal(key); err == nil {
		add(unquote(string(b)))
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(key); err == nil {
		add(unquote(strings.TrimSuffix(buf.String(), "\n")))
	}
	add(unquote(strconv.Quote(key)))
	add(url.QueryEscape(key))
	add(url.PathEscape(key))
	sort.SliceStable(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
	return forms
}

// errorTypes are the fixed values of error.type.
var errorTypes = map[string]bool{
	ErrTypeUnknownTool: true, ErrTypeValidation: true, ErrTypeTierRestricted: true, ErrTypeAuthentication: true,
	ErrTypeNotFound: true, ErrTypeRateLimit: true, ErrTypeServer: true, ErrTypeAPI: true, ErrTypeNetwork: true,
	ErrTypeInvalidResponse: true, ErrTypeInternal: true,
}

// maskResult masks the key in a result. In an error envelope the fixed field
// names and error types are kept as they are, so a key that happens to read
// like "error" or "type" cannot rename them; every other string is masked.
func (r *Runner) maskResult(result map[string]any) map[string]any {
	if e, ok := result["error"].(map[string]any); ok && len(result) == 1 && len(e) == 5 {
		fields := []string{"type", "message", "status_code", "required_plan", "try_instead"}
		envelope := true
		for _, k := range fields {
			if _, ok := e[k]; !ok {
				envelope = false
			}
		}
		if envelope {
			out := make(map[string]any, len(e))
			for _, k := range fields {
				v := e[k]
				if s, ok := v.(string); k == "type" && ok && errorTypes[s] {
					out[k] = s
					continue
				}
				out[k] = r.mask(v)
			}
			return map[string]any{"error": out}
		}
	}
	m, _ := r.mask(result).(map[string]any)
	return m
}

// mask returns a copy of v with the API key replaced by "***" in every
// string and object key, at any depth.
func (r *Runner) mask(v any) any {
	if r.apiKey == "" {
		return v
	}
	forms := keyForms(r.apiKey)
	var walk func(v any) any
	walk = func(v any) any {
		switch t := v.(type) {
		case string:
			for _, f := range forms {
				t = strings.ReplaceAll(t, f, masked)
			}
			return t
		case map[string]any:
			out := make(map[string]any, len(t))
			for k, e := range t {
				out[walk(k).(string)] = walk(e)
			}
			return out
		case []any:
			out := make([]any, len(t))
			for i, e := range t {
				out[i] = walk(e)
			}
			return out
		default:
			return v
		}
	}
	return walk(v)
}

// ── arguments ────────────────────────────────────────────────────────────────

// arguments is the decoded JSON object of a tool call. Numbers are
// json.Number. A null value counts as not given.
type arguments map[string]any

// parseArguments decodes the tool call arguments and rejects anything that is
// not one JSON object or that names an argument the tool does not take.
func parseArguments(raw json.RawMessage, def toolDef) (arguments, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, errors.New("arguments must be one JSON object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("arguments must be one JSON object")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("arguments must be a JSON object")
	}
	props, _ := def.parameters()["properties"].(map[string]any)
	var unknown []string
	for k := range obj {
		if _, ok := props[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		allowed := make([]string, 0, len(props))
		for k := range props {
			allowed = append(allowed, k)
		}
		sort.Strings(allowed)
		sort.Strings(unknown)
		// A long name is not quoted at all: a cut prefix of it could hold
		// part of the key, which masking would then not find.
		for i, u := range unknown {
			if len(u) > 40 {
				unknown[i] = fmt.Sprintf("(a name of %d bytes)", len(u))
			} else {
				unknown[i] = strconv.Quote(u)
			}
		}
		return nil, fmt.Errorf("unknown argument(s) %s; %s takes %s",
			strings.Join(unknown, ", "), def.name, strings.Join(allowed, ", "))
	}
	for k, e := range obj {
		if e == nil {
			delete(obj, k)
		}
	}
	return arguments(obj), nil
}

// symbol returns the symbol argument in upper case. It must be 1 to 20
// letters, digits, '.', '-', '=' or '^' with at least one letter or digit, so
// it can never change the request path.
func (a arguments) symbol() (string, error) {
	v, ok := a["symbol"]
	if !ok {
		return "", errors.New("symbol is required, for example AAPL")
	}
	s, ok := v.(string)
	if !ok {
		return "", errors.New("symbol must be a string, for example AAPL")
	}
	sym := strings.ToUpper(strings.TrimSpace(s))
	if !validSymbol(sym) {
		return "", errors.New("symbol must be 1 to 20 letters, digits, '.', '-', '=' or '^', for example AAPL or ES=F")
	}
	return sym, nil
}

func validSymbol(sym string) bool {
	if len(sym) == 0 || len(sym) > maxSymbolLen {
		return false
	}
	alnum := false
	for _, c := range sym {
		switch {
		case c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			alnum = true
		case c == '.', c == '-', c == '=', c == '^':
		default:
			return false
		}
	}
	return alnum
}

// str returns a string argument and whether it was given.
func (a arguments) str(name string) (string, bool, error) {
	v, ok := a[name]
	if !ok {
		return "", false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", true, fmt.Errorf("%s must be a string", name)
	}
	return s, true, nil
}

// number returns a numeric argument. It must be a finite JSON number above
// lo (or at lo when loInclusive) and at most hi.
func (a arguments) number(name string, required bool, lo float64, loInclusive bool, hi float64) (float64, error) {
	v, ok := a[name]
	if !ok {
		if required {
			return 0, fmt.Errorf("%s is required", name)
		}
		return 0, nil
	}
	n, ok := v.(json.Number)
	if !ok {
		return 0, fmt.Errorf("%s must be a number", name)
	}
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%s must be a finite number", name)
	}
	bound := "above"
	if loInclusive {
		bound = "at least"
	}
	if f < lo || (f == lo && !loInclusive) || f > hi {
		return 0, fmt.Errorf("%s must be %s %s and at most %s", name, bound, fmtNum(lo), fmtNum(hi))
	}
	return f, nil
}

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// optionType returns "call" (the default) or "put".
func (a arguments) optionType() (string, error) {
	s, set, err := a.str("type")
	if err != nil {
		return "", err
	}
	if !set {
		return "call", nil
	}
	t := strings.ToLower(strings.TrimSpace(s))
	if t != "call" && t != "put" {
		return "", errors.New("type must be call or put")
	}
	return t, nil
}

// rates returns the optional r and q arguments, each from -1 to 1.
func (a arguments) rates() (*float64, *float64, error) {
	var out [2]*float64
	for i, name := range []string{"r", "q"} {
		if _, ok := a[name]; !ok {
			continue
		}
		f, err := a.number(name, true, -maxRate, true, maxRate)
		if err != nil {
			return nil, nil, err
		}
		out[i] = &f
	}
	return out[0], out[1], nil
}

func isDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil && len(s) == 10
}
