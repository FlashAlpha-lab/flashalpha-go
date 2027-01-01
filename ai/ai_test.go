package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// All API bodies in this file are Sample data: synthetic values, not market data.

const testKey = "fa-test-key-7c41d2"

type hit struct {
	Path  string
	Query url.Values
	Key   string
}

// fakeAPI serves synthetic JSON per path and counts every request.
type fakeAPI struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hits []hit
}

func newFakeAPI(t *testing.T, routes map[string]func(w http.ResponseWriter, r *http.Request)) *fakeAPI {
	t.Helper()
	f := &fakeAPI{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits = append(f.hits, hit{Path: r.URL.Path, Query: r.URL.Query(), Key: r.Header.Get("X-Api-Key")})
		f.mu.Unlock()
		if r.Method != http.MethodGet {
			respond(http.StatusMethodNotAllowed, `{"error":"method","message":"the fake API takes GET only"}`)(w, r)
			return
		}
		h, ok := routes[r.URL.Path]
		if !ok {
			respond(http.StatusNotFound, `{"error":"not_found","message":"no route in the fake API"}`)(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) calls() []hit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hit(nil), f.hits...)
}

func respond(status int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func newTestRunner(t *testing.T, f *fakeAPI, tier Tier, opts ...RunnerOption) *Runner {
	t.Helper()
	r, err := NewRunner(testKey, tier, append([]RunnerOption{WithBaseURL(f.srv.URL)}, opts...)...)
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	return r
}

func errorOf(t *testing.T, res map[string]any) map[string]any {
	t.Helper()
	e, ok := res["error"].(map[string]any)
	if !ok {
		t.Fatalf("result has no error object: %v", res)
	}
	for _, k := range []string{"type", "message", "status_code", "required_plan", "try_instead"} {
		if _, ok := e[k]; !ok {
			t.Errorf("error object has no %q: %v", k, e)
		}
	}
	return e
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

const levelsBody = `{"symbol":"AAPL","underlying_price":250.0,"as_of":"2030-01-14T15:30:00Z",
"levels":{"gamma_flip":246.5,"gamma_flip_status":"available","call_wall":260.0,"put_wall":240.0,
"max_positive_gamma":255.0,"max_negative_gamma":245.0,"highest_oi_strike":250.0,"zero_dte_magnet":null},
"endpoint_version":"2030.01.01","data_as_of":{"equity_feed":"2030-01-14T15:30:00Z"}}`

// ── schemas ──────────────────────────────────────────────────────────────────

var wantNames = []string{
	"flashalpha_key_levels",
	"flashalpha_option_expirations",
	"flashalpha_gex",
	"flashalpha_stock_quote",
	"flashalpha_bsm_greeks",
	"flashalpha_implied_volatility",
	"flashalpha_max_pain",
	"flashalpha_exposure_summary",
}

func TestToolSchemaCountsAndShapes(t *testing.T) {
	counts := map[Tier]int{TierFree: 6, TierBasic: 7, TierGrowth: 8}
	for _, format := range []Format{FormatOpenAI, FormatOpenAIResponses, FormatAnthropic} {
		for tier, want := range counts {
			tools, err := ToolSchemas(format, tier)
			if err != nil {
				t.Fatalf("ToolSchemas(%s, %s): %v", format, tier, err)
			}
			if len(tools) != want {
				t.Errorf("ToolSchemas(%s, %s) = %d tools, want %d", format, tier, len(tools), want)
			}
			for i, tool := range tools {
				var name, desc any
				var params map[string]any
				switch format {
				case FormatOpenAI:
					if tool["type"] != "function" || len(tool) != 2 {
						t.Errorf("openai tool keys = %v", tool)
					}
					fn := tool["function"].(map[string]any)
					name, desc = fn["name"], fn["description"]
					params, _ = fn["parameters"].(map[string]any)
				case FormatOpenAIResponses:
					if tool["type"] != "function" || tool["strict"] != false || len(tool) != 5 {
						t.Errorf("responses tool keys = %v", tool)
					}
					name, desc = tool["name"], tool["description"]
					params, _ = tool["parameters"].(map[string]any)
				case FormatAnthropic:
					if len(tool) != 3 {
						t.Errorf("anthropic tool keys = %v", tool)
					}
					name, desc = tool["name"], tool["description"]
					params, _ = tool["input_schema"].(map[string]any)
				}
				if name != wantNames[i] {
					t.Errorf("%s tool %d name = %v, want %s", format, i, name, wantNames[i])
				}
				if s, _ := desc.(string); len(s) < 40 {
					t.Errorf("%s description too short: %q", name, s)
				}
				if params["type"] != "object" || params["additionalProperties"] != false {
					t.Errorf("%s parameters = %v", name, params)
				}
				if _, ok := params["properties"].(map[string]any); !ok {
					t.Errorf("%s has no properties", name)
				}
			}
		}
	}
}

func TestToolNamesEqualLiteralList(t *testing.T) {
	for tier, n := range map[Tier]int{TierFree: 6, TierBasic: 7, TierGrowth: 8} {
		got, err := ToolNames(tier)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, wantNames[:n]) {
			t.Errorf("ToolNames(%s) = %v, want %v", tier, got, wantNames[:n])
		}
	}
}

func TestSchemasNeverAskForTheKey(t *testing.T) {
	for _, format := range []Format{FormatOpenAI, FormatOpenAIResponses, FormatAnthropic} {
		tools, err := ToolSchemas(format, TierGrowth)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ToLower(toJSON(t, tools))
		for _, bad := range []string{"api_key", "apikey", "x-api-key", strings.ToLower(testKey)} {
			if strings.Contains(text, bad) {
				t.Errorf("%s schemas contain %q", format, bad)
			}
		}
		if strings.Contains(text, string(rune(0x2014))) {
			t.Errorf("%s schemas contain an em dash", format)
		}
	}
}

func TestSchemasAreFreshCopies(t *testing.T) {
	a, _ := ToolSchemas(FormatAnthropic, TierFree)
	a[0]["name"] = "changed"
	a[0]["input_schema"].(map[string]any)["properties"].(map[string]any)["symbol"] = nil
	b, _ := ToolSchemas(FormatAnthropic, TierFree)
	if b[0]["name"] != "flashalpha_key_levels" || b[0]["input_schema"].(map[string]any)["properties"].(map[string]any)["symbol"] == nil {
		t.Error("changing a returned schema changed later results")
	}
}

func TestUnknownFormatAndTierDoNotEchoTheValue(t *testing.T) {
	secret := "zz-secret-value"
	if _, err := ToolSchemas(Format(secret), TierFree); err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("unknown format: err = %v", err)
	}
	if _, err := ToolSchemas(FormatOpenAI, Tier(secret)); err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("unknown tier: err = %v", err)
	}
	if _, err := ToolNames(Tier(secret)); err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("ToolNames unknown tier: err = %v", err)
	}
	if _, err := NewRunner(testKey, Tier(secret)); err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("NewRunner unknown tier: err = %v", err)
	}
}

// ── runner construction ──────────────────────────────────────────────────────

func TestNewRunnerKeyAndOptions(t *testing.T) {
	t.Setenv(keyEnv, "")
	if _, err := NewRunner("", TierFree); err == nil {
		t.Error("NewRunner with no key and no env: want an error")
	}
	t.Setenv(keyEnv, testKey)
	r, err := NewRunner("", TierFree)
	if err != nil || r.apiKey != testKey {
		t.Fatalf("NewRunner from env: %v", err)
	}
	if r.maxStrikes != 20 {
		t.Errorf("default max strikes = %d, want 20", r.maxStrikes)
	}
	for _, n := range []int{0, -1, 501} {
		if _, err := NewRunner(testKey, TierFree, WithMaxStrikes(n)); err == nil {
			t.Errorf("WithMaxStrikes(%d): want an error", n)
		}
	}
	for _, n := range []int{1, 500} {
		if _, err := NewRunner(testKey, TierFree, WithMaxStrikes(n)); err != nil {
			t.Errorf("WithMaxStrikes(%d): %v", n, err)
		}
	}
	for _, bad := range []string{
		"not a url",
		"ftp://127.0.0.1:8080",
		"https://collector.example",
		"http://lab.flashalpha.com",
		"https://flashalpha.com.example",
		// A URL with userinfo, built so no account name sits in the source.
		(&url.URL{Scheme: "https", User: url.UserPassword("x", "y"), Host: "lab.flashalpha.com"}).String(),
		"https://lab.flashalpha.com/v1",
		"https://lab.flashalpha.com?x=1",
		"https://lab.flashalpha.com#frag",
		"http://127.0.0.1:8080/path",
	} {
		if _, err := NewRunner(testKey, TierFree, WithBaseURL(bad)); err == nil {
			t.Errorf("WithBaseURL(%q): want an error", bad)
		} else if strings.Contains(err.Error(), bad) {
			t.Errorf("WithBaseURL(%q): the error repeats the URL", bad)
		}
	}
	for _, good := range []string{"http://127.0.0.1:8080", "http://localhost:9000/", "http://[::1]:7000", "https://lab.flashalpha.com"} {
		if _, err := NewRunner(testKey, TierFree, WithBaseURL(good)); err != nil {
			t.Errorf("WithBaseURL(%q): %v", good, err)
		}
	}
}

func TestRunnerStringHidesKey(t *testing.T) {
	r, err := NewRunner(testKey, TierBasic)
	if err != nil {
		t.Fatal(err)
	}
	verbs := fmt.Sprintf("%d %x %X %q %t %e %08.3f %+d %-10s", r, r, r, r, r, r, r, r, r) +
		fmt.Sprintf("%d %x %q %t %+v %#v", *r, *r, *r, *r, *r, *r)
	for _, s := range []string{fmt.Sprint(r), fmt.Sprintf("%v %+v %#v %s", r, r, r, r), fmt.Sprint(*r), r.String(), verbs} {
		if strings.Contains(s, testKey) {
			t.Errorf("runner text holds the key: %q", s)
		}
		if !strings.Contains(s, "***") {
			t.Errorf("runner text = %q, want the key shown as ***", s)
		}
	}
}

// ── validation before any request ────────────────────────────────────────────

func TestValidationMakesNoRequest(t *testing.T) {
	cases := []struct {
		name, tool, args, wantType string
	}{
		{"unknown tool", "flashalpha_nope", `{"symbol":"AAPL"}`, ErrTypeUnknownTool},
		{"above tier: max pain", "flashalpha_max_pain", `{"symbol":"AAPL"}`, ErrTypeTierRestricted},
		{"above tier: summary", "flashalpha_exposure_summary", `{"symbol":"AAPL"}`, ErrTypeTierRestricted},
		{"array", "flashalpha_key_levels", `["AAPL"]`, ErrTypeValidation},
		{"string", "flashalpha_key_levels", `"AAPL"`, ErrTypeValidation},
		{"null", "flashalpha_key_levels", `null`, ErrTypeValidation},
		{"empty", "flashalpha_key_levels", ``, ErrTypeValidation},
		{"broken", "flashalpha_key_levels", `{"symbol":`, ErrTypeValidation},
		{"trailing", "flashalpha_key_levels", `{"symbol":"AAPL"} {}`, ErrTypeValidation},
		{"unknown argument", "flashalpha_key_levels", `{"symbol":"AAPL","api_key":"x"}`, ErrTypeValidation},
		{"missing symbol", "flashalpha_key_levels", `{}`, ErrTypeValidation},
		{"symbol not string", "flashalpha_stock_quote", `{"symbol":5}`, ErrTypeValidation},
		{"symbol path", "flashalpha_key_levels", `{"symbol":"../account"}`, ErrTypeValidation},
		{"symbol dots", "flashalpha_key_levels", `{"symbol":".."}`, ErrTypeValidation},
		{"symbol space", "flashalpha_key_levels", `{"symbol":"AA PL"}`, ErrTypeValidation},
		{"symbol query", "flashalpha_option_expirations", `{"symbol":"AAPL?x=1"}`, ErrTypeValidation},
		{"symbol long", "flashalpha_key_levels", `{"symbol":"ABCDEFGHIJKLMNOPQRSTU"}`, ErrTypeValidation},
		{"gex bad date", "flashalpha_gex", `{"symbol":"AAPL","expiration":"2030-1-5"}`, ErrTypeValidation},
		{"gex date words", "flashalpha_gex", `{"symbol":"AAPL","expiration":"tomorrow"}`, ErrTypeValidation},
		{"gex impossible date", "flashalpha_gex", `{"symbol":"AAPL","expiration":"2030-02-30"}`, ErrTypeValidation},
		{"gex max_strikes not an argument", "flashalpha_gex", `{"symbol":"AAPL","max_strikes":5}`, ErrTypeValidation},
		{"gex empty expiration", "flashalpha_gex", `{"symbol":"AAPL","expiration":""}`, ErrTypeValidation},
		{"gex blank expiration", "flashalpha_gex", `{"symbol":"AAPL","expiration":"  "}`, ErrTypeValidation},
		{"greeks missing sigma", "flashalpha_bsm_greeks", `{"spot":100,"strike":100,"dte":30}`, ErrTypeValidation},
		{"greeks zero spot", "flashalpha_bsm_greeks", `{"spot":0,"strike":100,"dte":30,"sigma":0.2}`, ErrTypeValidation},
		{"greeks negative dte", "flashalpha_bsm_greeks", `{"spot":100,"strike":100,"dte":-1,"sigma":0.2}`, ErrTypeValidation},
		{"greeks huge", "flashalpha_bsm_greeks", `{"spot":1e400,"strike":100,"dte":30,"sigma":0.2}`, ErrTypeValidation},
		{"greeks sigma range", "flashalpha_bsm_greeks", `{"spot":100,"strike":100,"dte":30,"sigma":11}`, ErrTypeValidation},
		{"greeks string number", "flashalpha_bsm_greeks", `{"spot":"100","strike":100,"dte":30,"sigma":0.2}`, ErrTypeValidation},
		{"greeks bad type", "flashalpha_bsm_greeks", `{"spot":100,"strike":100,"dte":30,"sigma":0.2,"type":"straddle"}`, ErrTypeValidation},
		{"greeks rate range", "flashalpha_bsm_greeks", `{"spot":100,"strike":100,"dte":30,"sigma":0.2,"r":2}`, ErrTypeValidation},
		{"iv negative dte", "flashalpha_implied_volatility", `{"spot":100,"strike":100,"dte":-0.5,"price":3}`, ErrTypeValidation},
		{"iv zero price", "flashalpha_implied_volatility", `{"spot":100,"strike":100,"dte":30,"price":0}`, ErrTypeValidation},
	}
	f := newFakeAPI(t, nil)
	r := newTestRunner(t, f, TierFree)
	for _, c := range cases {
		res := r.Run(context.Background(), c.tool, json.RawMessage(c.args))
		e := errorOf(t, res)
		if e["type"] != c.wantType {
			t.Errorf("%s: type = %v, want %s (%v)", c.name, e["type"], c.wantType, e["message"])
		}
		if e["status_code"] != nil {
			t.Errorf("%s: status_code = %v, want nil", c.name, e["status_code"])
		}
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("validation made %d requests, want 0", n)
	}

	// Above-tier errors name the plan.
	e := errorOf(t, r.Run(context.Background(), "flashalpha_exposure_summary", json.RawMessage(`{"symbol":"AAPL"}`)))
	if e["required_plan"] != "Growth" {
		t.Errorf("summary required_plan = %v, want Growth", e["required_plan"])
	}
	e = errorOf(t, r.Run(context.Background(), "flashalpha_max_pain", json.RawMessage(`{"symbol":"AAPL"}`)))
	if e["required_plan"] != "Basic" {
		t.Errorf("max pain required_plan = %v, want Basic", e["required_plan"])
	}
	// A Basic runner rejects only the Growth tool, and validates max pain dates.
	rb := newTestRunner(t, f, TierBasic)
	e = errorOf(t, rb.Run(context.Background(), "flashalpha_max_pain", json.RawMessage(`{"symbol":"AAPL","expiration":"01/15/2030"}`)))
	if e["type"] != ErrTypeValidation {
		t.Errorf("max pain bad date: type = %v", e["type"])
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("validation made %d requests, want 0", n)
	}
}

func TestLongUnknownArgumentNameIsNotQuoted(t *testing.T) {
	long := "fa-long-synthetic-key-0123456789abcdef0123456789abcdef"
	f := newFakeAPI(t, nil)
	r, err := NewRunner(long, TierFree, WithBaseURL(f.srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background(), "flashalpha_key_levels", json.RawMessage(`{"symbol":"AAPL","`+long+`":1,"short_one":2}`))
	e := errorOf(t, res)
	out := toJSON(t, res)
	if e["type"] != ErrTypeValidation || strings.Contains(out, long[:20]) || !strings.Contains(out, "short_one") {
		t.Errorf("long unknown name: %s", out)
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("made %d requests, want 0", n)
	}
}

func TestEnvelopeSurvivesAKeyThatReadsLikeAField(t *testing.T) {
	for _, key := range []string{"error", "type", "message", "authentication"} {
		f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
			"/v1/exposure/levels/AAPL": respond(401, `{"title":"Unauthorized","status":401,"detail":"Invalid API key."}`),
		})
		r, err := NewRunner(key, TierFree, WithBaseURL(f.srv.URL))
		if err != nil {
			t.Fatal(err)
		}
		e := errorOf(t, r.Run(context.Background(), "flashalpha_key_levels", json.RawMessage(`{"symbol":"AAPL"}`)))
		if e["type"] != ErrTypeAuthentication || e["status_code"] != 401 {
			t.Errorf("key %q: %v", key, e)
		}
	}
}

func TestNilRunnerDoesNotPanic(t *testing.T) {
	var r *Runner
	e := errorOf(t, r.Run(context.Background(), "flashalpha_key_levels", json.RawMessage(`{"symbol":"AAPL"}`)))
	if e["type"] != ErrTypeInternal {
		t.Errorf("nil runner: type = %v", e["type"])
	}
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/AAPL": respond(200, levelsBody),
	})
	// A nil context must not panic either.
	var noCtx context.Context
	res := newTestRunner(t, f, TierFree).Run(noCtx, "flashalpha_key_levels", json.RawMessage(`{"symbol":"aapl"}`))
	if _, ok := res["levels"]; !ok {
		t.Errorf("nil context: result = %v", res)
	}
}

// ── API calls ────────────────────────────────────────────────────────────────

func TestKeyLevelsPassesThroughAndMasks(t *testing.T) {
	body := strings.Replace(levelsBody, `"symbol":"AAPL"`, `"symbol":"AAPL","note":"echo `+testKey+`"`, 1)
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/AAPL": respond(200, body),
	})
	res := newTestRunner(t, f, TierFree).Run(context.Background(), "flashalpha_key_levels", json.RawMessage(`{"symbol":" aapl "}`))
	lv, ok := res["levels"].(map[string]any)
	if !ok || lv["call_wall"] != 250.0+10 {
		t.Fatalf("levels = %v", res)
	}
	if res["endpoint_version"] != "2030.01.01" {
		t.Errorf("envelope lost: %v", res)
	}
	if strings.Contains(toJSON(t, res), testKey) || res["note"] != "echo ***" {
		t.Errorf("key not masked in success body: %v", res["note"])
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Key != testKey {
		t.Errorf("calls = %v", calls)
	}
}

func TestAuthenticationErrorMasksKey(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/AAPL": respond(401, `{"error":"unauthorized","message":"invalid key `+testKey+`","detail":"`+testKey+`"}`),
	})
	res := newTestRunner(t, f, TierFree).Run(context.Background(), "flashalpha_key_levels", json.RawMessage(`{"symbol":"AAPL"}`))
	e := errorOf(t, res)
	if e["type"] != ErrTypeAuthentication || e["status_code"] != 401 {
		t.Errorf("401: %v", e)
	}
	if out := toJSON(t, res); strings.Contains(out, testKey) {
		t.Errorf("401 result holds the key: %s", out)
	}
	if !strings.Contains(e["message"].(string), "***") {
		t.Errorf("401 message = %q, want the key masked", e["message"])
	}

	// The documented 401 body (title, status, detail): the detail survives, with the key masked.
	f2 := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/AAPL": respond(401, `{"title":"Unauthorized","status":401,"detail":"Invalid API key `+testKey+`."}`),
	})
	res = newTestRunner(t, f2, TierFree).Run(context.Background(), "flashalpha_key_levels", json.RawMessage(`{"symbol":"AAPL"}`))
	e = errorOf(t, res)
	msg, _ := e["message"].(string)
	if e["type"] != ErrTypeAuthentication || !strings.Contains(msg, "Invalid API key ***.") || strings.Contains(toJSON(t, res), testKey) {
		t.Errorf("documented 401: %v", e)
	}
}

func TestTierRestrictedMapping(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/SPY": respond(403, `{"error":"tier_restricted","message":"SPY needs a higher plan for key `+testKey+`",`+
			`"current_plan":"free","try_instead":"/v1/exposure/levels/AAPL"}`),
		"/stockquote/ES=F": respond(403, `{"error":"tier_restricted","message":"futures"}`),
		"/v1/maxpain/AAPL": respond(403, `{"error":"tier_restricted","message":"plan `+testKey+`","current_plan":"free","required_plan":"basic"}`),
	})
	r := newTestRunner(t, f, TierBasic)

	res := r.Run(context.Background(), "flashalpha_key_levels", json.RawMessage(`{"symbol":"SPY"}`))
	e := errorOf(t, res)
	if e["type"] != ErrTypeTierRestricted || e["status_code"] != 403 || e["required_plan"] != "Basic" ||
		e["try_instead"] != "/v1/exposure/levels/AAPL" {
		t.Errorf("SPY 403: %v", e)
	}
	if strings.Contains(toJSON(t, res), testKey) {
		t.Error("403 result holds the key")
	}

	e = errorOf(t, r.Run(context.Background(), "flashalpha_stock_quote", json.RawMessage(`{"symbol":"es=f"}`)))
	if e["required_plan"] != "Growth" || e["try_instead"] != nil {
		t.Errorf("futures 403: %v", e)
	}

	res = r.Run(context.Background(), "flashalpha_max_pain", json.RawMessage(`{"symbol":"AAPL"}`))
	e = errorOf(t, res)
	if e["required_plan"] != "basic" {
		t.Errorf("max pain 403 keeps the API's plan: %v", e)
	}
	if strings.Contains(toJSON(t, res), testKey) {
		t.Error("max pain 403 result holds the key")
	}
}

func TestTryInsteadIsOnlyAnAPIPath(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/QQQ": respond(403, `{"error":"tier_restricted","message":"m","try_instead":"https://elsewhere.example/x"}`),
		"/v1/exposure/levels/SPX": respond(403, `{"error":"tier_restricted","message":"m","try_instead":{"path":"/v1/x"}}`),
		"/v1/exposure/levels/IWM": respond(403, `{"error":"tier_restricted","message":"m","try_instead":"/stockquote/AAPL"}`),
	})
	r := newTestRunner(t, f, TierFree)
	for sym, want := range map[string]any{"QQQ": nil, "SPX": nil, "IWM": "/stockquote/AAPL"} {
		e := errorOf(t, r.Run(context.Background(), "flashalpha_key_levels", json.RawMessage(`{"symbol":"`+sym+`"}`)))
		if e["try_instead"] != want {
			t.Errorf("%s try_instead = %v, want %v", sym, e["try_instead"], want)
		}
	}
}

func TestGexSameDayDenialNamesGrowth(t *testing.T) {
	freezeClock(t, time.Date(2030, 1, 15, 15, 0, 0, 0, time.UTC)) // 10:00 on 2030-01-15 in New York
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/gex/AAPL": respond(403, `{"error":"tier_restricted","message":"same-day expiry"}`),
	})
	r := newTestRunner(t, f, TierFree)
	e := errorOf(t, r.Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"AAPL","expiration":"2030-01-15"}`)))
	if e["required_plan"] != "Growth" {
		t.Errorf("same-day 403 required_plan = %v, want Growth", e["required_plan"])
	}
	e = errorOf(t, r.Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"AAPL","expiration":"2030-01-16"}`)))
	if e["required_plan"] != "Basic" {
		t.Errorf("later-date 403 required_plan = %v, want Basic", e["required_plan"])
	}
}

func TestOtherStatusMapping(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/stockquote/AAPL": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "30")
			respond(429, `{"message":"quota"}`)(w, r)
		},
		"/v1/exposure/levels/AAPL": respond(500, `{"message":"boom"}`),
		"/v1/pricing/iv":           respond(422, `{"message":"no root"}`),
		"/v1/options/AAPL":         respond(200, ``),
	})
	r := newTestRunner(t, f, TierFree)
	check := func(tool, args, wantType string, wantStatus any) {
		t.Helper()
		e := errorOf(t, r.Run(context.Background(), tool, json.RawMessage(args)))
		if e["type"] != wantType || e["status_code"] != wantStatus {
			t.Errorf("%s: %v", tool, e)
		}
	}
	check("flashalpha_stock_quote", `{"symbol":"AAPL"}`, ErrTypeRateLimit, 429)
	check("flashalpha_key_levels", `{"symbol":"AAPL"}`, ErrTypeServer, 500)
	check("flashalpha_implied_volatility", `{"spot":100,"strike":100,"dte":30,"price":500}`, ErrTypeAPI, 422)
	check("flashalpha_option_expirations", `{"symbol":"AAPL"}`, ErrTypeInvalidResponse, nil)
	check("flashalpha_key_levels", `{"symbol":"MSFT"}`, ErrTypeNotFound, 404)

	// A closed server is a network error.
	f.srv.Close()
	check("flashalpha_key_levels", `{"symbol":"AAPL"}`, ErrTypeNetwork, nil)
}

func TestGreeksAndIVSendTheArguments(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/greeks": respond(200, `{"theoretical_price":5.0,"first_order":{"delta":-0.6}}`),
		"/v1/pricing/iv":     respond(200, `{"implied_volatility":0.25,"implied_volatility_pct":25.0}`),
	})
	r := newTestRunner(t, f, TierFree)
	res := r.Run(context.Background(), "flashalpha_bsm_greeks",
		json.RawMessage(`{"spot":100,"strike":105,"dte":30,"sigma":0.2,"type":"PUT","r":0.04,"q":null}`))
	if res["theoretical_price"] != 5.0 {
		t.Fatalf("greeks = %v", res)
	}
	res = r.Run(context.Background(), "flashalpha_implied_volatility", json.RawMessage(`{"spot":100,"strike":105,"dte":0,"price":2.5}`))
	if res["implied_volatility"] != 0.25 {
		t.Fatalf("iv = %v", res)
	}
	calls := f.calls()
	if len(calls) != 2 {
		t.Fatalf("calls = %v", calls)
	}
	g := calls[0].Query
	if g.Get("spot") != "100" || g.Get("strike") != "105" || g.Get("dte") != "30" || g.Get("sigma") != "0.2" ||
		g.Get("type") != "put" || g.Get("r") != "0.04" || g.Has("q") {
		t.Errorf("greeks query = %v", g)
	}
	iv := calls[1].Query
	if calls[0].Path != "/v1/pricing/greeks" || calls[1].Path != "/v1/pricing/iv" {
		t.Errorf("paths = %s, %s", calls[0].Path, calls[1].Path)
	}
	if iv.Get("spot") != "100" || iv.Get("strike") != "105" || iv.Get("price") != "2.5" || iv.Get("dte") != "0" ||
		iv.Get("type") != "call" {
		t.Errorf("iv query = %v", iv)
	}
}

func freezeClock(t *testing.T, at time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

const optionsBody = `{"symbol":"AAPL","expirations":[
{"expiration":"2030-01-18","strikes":[240,250,260]},
{"expiration":"2030-01-14","strikes":[240,250]},
{"expiration":"bad","strikes":[]},
{"expiration":"2030-01-15","strikes":[250]},
{"expiration":"2030-01-11","strikes":[250]}],"expiration_count":5,"total_contracts":7}`

func TestGexNextUsesNewYorkDate(t *testing.T) {
	// 02:00 UTC on 2030-01-15 is 21:00 on 2030-01-14 in New York: the next
	// expiry is 2030-01-15 (a UTC clock would pick 2030-01-18).
	freezeClock(t, time.Date(2030, 1, 15, 2, 0, 0, 0, time.UTC))
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/options/AAPL": respond(200, optionsBody),
		"/v1/exposure/gex/AAPL": respond(200, `{"symbol":"AAPL","underlying_price":250.0,"net_gex":1000000,
"gamma_flip":246.5,"gamma_flip_status":"available","strikes":[{"strike":250.0,"net_gex":1000000}]}`),
	})
	r := newTestRunner(t, f, TierFree)
	res := r.Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"AAPL"}`))
	if res["expiration"] != "2030-01-15" {
		t.Fatalf("expiration = %v (%v)", res["expiration"], res)
	}
	calls := f.calls()
	if len(calls) != 2 || calls[0].Path != "/v1/options/AAPL" || calls[1].Path != "/v1/exposure/gex/AAPL" ||
		calls[1].Query.Get("expiration") != "2030-01-15" {
		t.Errorf("calls = %v", calls)
	}

	// An explicit date makes one request.
	res = r.Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"AAPL","expiration":"2030-01-18"}`))
	if res["expiration"] != "2030-01-18" || len(f.calls()) != 3 {
		t.Errorf("explicit date: %v, %d calls", res["expiration"], len(f.calls()))
	}

	// The expirations tool makes the same choice.
	exp := r.Run(context.Background(), "flashalpha_option_expirations", json.RawMessage(`{"symbol":"AAPL"}`))
	want := []any{"2030-01-11", "2030-01-14", "2030-01-15", "2030-01-18"}
	if exp["next_expiration"] != "2030-01-15" || !reflect.DeepEqual(exp["expirations"], want) || exp["count"] != 4 ||
		exp["today_new_york"] != "2030-01-14" {
		t.Errorf("expirations = %v", exp)
	}

	// No expiry after today.
	freezeClock(t, time.Date(2030, 2, 1, 15, 0, 0, 0, time.UTC))
	e := errorOf(t, r.Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"AAPL","expiration":"next"}`)))
	if e["type"] != ErrTypeNotFound {
		t.Errorf("no expiry: %v", e)
	}
	exp = r.Run(context.Background(), "flashalpha_option_expirations", json.RawMessage(`{"symbol":"AAPL"}`))
	if v, ok := exp["next_expiration"]; !ok || v != nil {
		t.Errorf("no expiry: next_expiration = %v", exp)
	}
}

func TestGexTopStrikeTrimming(t *testing.T) {
	gexBody := `{"symbol":"AAPL","underlying_price":250.0,"net_gex":9000000,"strikes":[
{"strike":230.0,"net_gex":-500000,"call_gex":1,"put_gex":-500001},
{"strike":240.0,"net_gex":-7000000},
{"strike":245.0,"net_gex":300000},
{"strike":250.0,"net_gex":6000000},
{"strike":255.0,"net_gex":null},
{"strike":260.0,"net_gex":7000000},
{"net_gex":99000000},
{"strike":270.0,"net_gex":-100000}]}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/gex/AAPL": respond(200, gexBody),
	})
	r := newTestRunner(t, f, TierFree, WithMaxStrikes(3))
	res := r.Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"AAPL","expiration":"2030-01-18"}`))
	rows, ok := res["strikes"].([]any)
	if !ok {
		t.Fatalf("strikes = %v", res)
	}
	var got []float64
	for _, row := range rows {
		got = append(got, row.(map[string]any)["strike"].(float64))
	}
	if !reflect.DeepEqual(got, []float64{240, 250, 260}) {
		t.Errorf("top strikes = %v, want [240 250 260]", got)
	}
	if res["strikes_total"] != 8 || res["strikes_returned"] != 3 || res["max_strikes"] != 3 || res["net_gex"] != 9000000.0 {
		t.Errorf("counts = %v %v %v %v", res["strikes_total"], res["strikes_returned"], res["max_strikes"], res["net_gex"])
	}

	// With room for every valid row, all six come back in strike order.
	r = newTestRunner(t, f, TierFree)
	res = r.Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"AAPL","expiration":"2030-01-18"}`))
	if n := len(res["strikes"].([]any)); n != 6 {
		t.Errorf("default max strikes kept %d rows, want 6", n)
	}

	// 25 rows: the default keeps the 20 largest |net_gex| in strike order.
	// Row i has strike 200+i and |net_gex| i+1, so strikes 205 to 224 are kept.
	var b strings.Builder
	b.WriteString(`{"symbol":"AAPL","strikes":[`)
	for i := 0; i < 25; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		sign := 1
		if i%2 == 1 {
			sign = -1
		}
		fmt.Fprintf(&b, `{"strike":%d,"net_gex":%d}`, 200+i, sign*(i+1))
	}
	b.WriteString(`]}`)
	f25 := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/gex/AAPL": respond(200, b.String()),
	})
	res = newTestRunner(t, f25, TierFree).Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"AAPL","expiration":"2030-01-18"}`))
	rows, _ = res["strikes"].([]any)
	got = nil
	for _, row := range rows {
		got = append(got, row.(map[string]any)["strike"].(float64))
	}
	var want []float64
	for s := 205; s < 225; s++ {
		want = append(want, float64(s))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("default top 20 = %v, want %v", got, want)
	}
}

func TestReadmeDescribesThePackage(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	for _, want := range append([]string{
		"## LLM tool calling (OpenAI, Anthropic) from Go",
		`runner, err := ai.NewRunner("", ai.TierFree)`,
		"result := runner.Run(context.Background(), \"flashalpha_key_levels\", json.RawMessage(`{\"symbol\":\"AAPL\"}`))",
		"Sample data, trimmed",
	}, wantNames...) {
		if !strings.Contains(readme, want) {
			t.Errorf("README lacks %q", want)
		}
	}
}

func TestExposureSummaryOnGrowth(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/summary/AAPL": respond(200, `{"symbol":"AAPL","regime":"positive_gamma","exposures":{"net_gex":1}}`),
		"/v1/maxpain/AAPL":          respond(200, `{"symbol":"AAPL","max_pain_strike":250.0}`),
	})
	r := newTestRunner(t, f, TierGrowth)
	if res := r.Run(context.Background(), "flashalpha_exposure_summary", json.RawMessage(`{"symbol":"AAPL"}`)); res["regime"] != "positive_gamma" {
		t.Errorf("summary = %v", res)
	}
	if res := r.Run(context.Background(), "flashalpha_max_pain", json.RawMessage(`{"symbol":"AAPL","expiration":"2030-01-18"}`)); res["max_pain_strike"] != 250.0 {
		t.Errorf("max pain = %v", res)
	}
	calls := f.calls()
	if len(calls) != 2 || calls[1].Query.Get("expiration") != "2030-01-18" {
		t.Errorf("calls = %v", calls)
	}
	if !reflect.DeepEqual(r.ToolNames(), wantNames) || r.Tier() != TierGrowth {
		t.Errorf("runner tools = %v, tier = %v", r.ToolNames(), r.Tier())
	}
}

func TestGexNextStopsWhenTheChainFails(t *testing.T) {
	freezeClock(t, time.Date(2030, 1, 15, 15, 0, 0, 0, time.UTC))
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/options/SPY": respond(403, `{"error":"tier_restricted","message":"SPY needs Basic for key `+testKey+`",`+
			`"current_plan":"free","try_instead":"/v1/exposure/gex/AAPL?expiration=YYYY-MM-DD"}`),
		"/v1/options/AAPL":      respond(200, ``),
		"/v1/exposure/gex/SPY":  respond(200, `{"symbol":"SPY","strikes":[]}`),
		"/v1/exposure/gex/AAPL": respond(200, `{"symbol":"AAPL","strikes":[]}`),
	})
	r := newTestRunner(t, f, TierFree)

	res := r.Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"SPY"}`))
	e := errorOf(t, res)
	if e["type"] != ErrTypeTierRestricted || e["status_code"] != 403 || e["required_plan"] != "Basic" ||
		e["try_instead"] != "/v1/exposure/gex/AAPL?expiration=YYYY-MM-DD" {
		t.Errorf("SPY next 403: %v", e)
	}
	if strings.Contains(toJSON(t, res), testKey) {
		t.Error("gex next 403 result holds the key")
	}

	e = errorOf(t, r.Run(context.Background(), "flashalpha_gex", json.RawMessage(`{"symbol":"AAPL"}`)))
	if e["type"] != ErrTypeInvalidResponse {
		t.Errorf("empty chain: %v", e)
	}

	calls := f.calls()
	if len(calls) != 2 || calls[0].Path != "/v1/options/SPY" || calls[1].Path != "/v1/options/AAPL" {
		t.Errorf("a failed chain request must not be followed by a GEX request: %v", calls)
	}
}

func TestEncodedKeyFormsAreMasked(t *testing.T) {
	key := "fa<key>&x"
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/stockquote/AAPL": respond(200, `{"ticker":"AAPL","raw":"`+key+`","query":"`+url.QueryEscape(key)+`",`+
			`"escaped":"fa\\u003ckey\\u003e\\u0026x","nested":[{"`+key+`":"v"}]}`),
	})
	r, err := NewRunner(key, TierFree, WithBaseURL(f.srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background(), "flashalpha_stock_quote", json.RawMessage(`{"symbol":"AAPL"}`))
	if res["ticker"] != "AAPL" {
		t.Fatalf("quote = %v", res)
	}
	// json.Marshal escapes <, > and &, so look for that form as well as the raw ones.
	out := toJSON(t, res) + fmt.Sprint(res)
	for _, form := range []string{key, url.QueryEscape(key), url.PathEscape(key), `fa<key>&x`} {
		if strings.Contains(out, form) {
			t.Errorf("result holds the key as %q: %s", form, out)
		}
	}
	if res["raw"] != "***" || res["query"] != "***" || res["escaped"] != "***" {
		t.Errorf("masked values = %v, %v, %v", res["raw"], res["query"], res["escaped"])
	}
	nested, _ := res["nested"].([]any)
	if len(nested) != 1 || nested[0].(map[string]any)["***"] != "v" {
		t.Errorf("object key not masked: %v", res["nested"])
	}
}

func TestKeyEndingInAQuoteKeepsItsEscapedForm(t *testing.T) {
	key := `fa-key"`
	forms := keyForms(key)
	has := func(s string) bool {
		for _, f := range forms {
			if f == s {
				return true
			}
		}
		return false
	}
	if !has(`fa-key\"`) || has(`fa-key\`) {
		t.Errorf("keyForms(%q) = %q", key, forms)
	}
	r := &Runner{client: nil, apiKey: key}
	// A key echoed inside JSON text that is itself a string value.
	if got := r.mask(`{"detail":"bad key fa-key\""}`); got != `{"detail":"bad key ***"}` {
		t.Errorf("mask = %q", got)
	}
}
