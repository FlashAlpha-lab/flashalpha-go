package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	flashalpha "github.com/FlashAlpha-lab/flashalpha-go"
)

// All API bodies in this file are Sample data: synthetic values, not market data.

const testKey = "fa-test-key-9f3a1c"

type request struct {
	Path  string
	Query url.Values
	Key   string
}

// fakeAPI serves synthetic JSON per path and records every request.
type fakeAPI struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	requests []request
}

func newFakeAPI(t *testing.T, routes map[string]func(w http.ResponseWriter, r *http.Request)) *fakeAPI {
	t.Helper()
	f := &fakeAPI{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, request{Path: r.URL.Path, Query: r.URL.Query(), Key: r.Header.Get("X-Api-Key")})
		f.mu.Unlock()
		h, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not_found","message":"no route in the fake API"}`))
			return
		}
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) newClient(key string) *flashalpha.Client {
	return flashalpha.NewClientWithURL(key, f.srv.URL)
}

func (f *fakeAPI) calls() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]request(nil), f.requests...)
}

func respond(status int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func env(key string) func(string) string {
	return func(name string) string {
		if name == keyEnv {
			return key
		}
		return ""
	}
}

// fixClock sets the CLI clock to t for one test.
func fixClock(t *testing.T, at time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

func runCLI(f *fakeAPI, key string, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, env(key), f.newClient, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// Sample data.
const levelsBody = `{
  "symbol": "AAPL",
  "underlying_price": 250.0,
  "as_of": "2027-01-13T15:30:00Z",
  "levels": {
    "gamma_flip": 246.5,
    "gamma_flip_status": "available",
    "max_positive_gamma": 255.0,
    "max_negative_gamma": 245.0,
    "call_wall": 260.0,
    "put_wall": 240.0,
    "highest_oi_strike": 250.0,
    "zero_dte_magnet": null
  }
}`

// Sample data: listed out of order, with past, same-day and later expiries.
const optionsBody = `{
  "symbol": "AAPL",
  "expirations": [
    {"expiration": "2027-01-22", "strikes": [240.0, 245.0, 250.0]},
    {"expiration": "2027-01-13", "strikes": [240.0, 245.0, 250.0]},
    {"expiration": "2027-01-08", "strikes": [240.0, 245.0, 250.0]},
    {"expiration": "not-a-date", "strikes": []},
    {"expiration": "2027-01-15", "strikes": [240.0, 245.0, 250.0]},
    {"expiration": "2027-01-14", "strikes": [240.0, 245.0, 250.0]}
  ],
  "expiration_count": 6,
  "total_contracts": 15
}`

// Sample data.
const gexBody = `{
  "symbol": "AAPL",
  "underlying_price": 250.0,
  "as_of": "2027-01-13T15:30:00Z",
  "gamma_flip": 246.5,
  "gamma_flip_status": "available",
  "net_gex": 412500000,
  "net_gex_label": "positive",
  "strikes": [
    {"strike": 240.0, "call_gex": 1000000, "put_gex": 4000000, "net_gex": 5000000},
    {"strike": 245.0, "call_gex": 2000000, "put_gex": -92000000, "net_gex": -90000000},
    {"strike": 250.0, "call_gex": 40000000, "put_gex": -10000000, "net_gex": 30000000},
    {"strike": 252.5, "call_gex": 500000, "put_gex": -1500000, "net_gex": -1000000},
    {"strike": 255.0, "call_gex": 71800000, "put_gex": -11800000, "net_gex": 60000000},
    {"strike": 257.5, "call_gex": null, "put_gex": null, "net_gex": null}
  ]
}`

// Sample data.
const greeksBody = `{
  "inputs": {"spot": 450, "strike": 455, "dte": 30, "sigma": 0.2, "type": "put",
             "risk_free_rate": 0.045, "dividend_yield": 0.013},
  "theoretical_price": 11.5,
  "first_order": {"delta": -0.52, "gamma": 0.015, "theta": -0.12, "vega": 0.51, "rho": -19.8},
  "second_order": {"vanna": 0.01, "charm": 0.0004, "vomma": 0.3, "dual_delta": 0.55}
}`

// ── levels ───────────────────────────────────────────────────────────────────

func TestLevelsText(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/AAPL": respond(200, levelsBody),
	})
	code, out, errOut := runCLI(f, testKey, "levels", "aapl")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	for _, want := range []string{
		"Key levels for AAPL (as of 2027-01-13T15:30:00Z)",
		"Spot                250.00",
		"Call wall           260.00",
		"Put wall            240.00",
		"Gamma flip          246.50 (available)",
		"Max positive gamma  255.00",
		"Max negative gamma  245.00",
		"Highest OI strike   250.00",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Key != testKey {
		t.Fatalf("requests = %+v, want one with the key header", calls)
	}
}

func TestLevelsJSON(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/AAPL": respond(200, levelsBody),
	})
	// The flag works before and after the symbol.
	for _, args := range [][]string{{"levels", "AAPL", "--json"}, {"levels", "--json", "AAPL"}, {"levels", "-json", "AAPL"}} {
		code, out, errOut := runCLI(f, testKey, args...)
		if code != exitOK {
			t.Fatalf("%v: exit = %d, stderr = %q", args, code, errOut)
		}
		if !strings.Contains(out, "\n  \"levels\": {") {
			t.Errorf("%v: output is not indented JSON:\n%s", args, out)
		}
		var got map[string]interface{}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v: output is not JSON: %v", args, err)
		}
		if got["symbol"] != "AAPL" {
			t.Errorf("symbol = %v", got["symbol"])
		}
		lv, ok := got["levels"].(map[string]interface{})
		if !ok || lv["call_wall"] != 260.0 {
			t.Errorf("levels = %v", got["levels"])
		}
	}
}

func TestLevelsUnverifiedAndMissingFlip(t *testing.T) {
	cases := []struct {
		levels string
		want   string
	}{
		{`{"gamma_flip": 246.5, "gamma_flip_status": "insufficient_local_coverage"}`,
			"Gamma flip          246.50 (unverified level, status: insufficient_local_coverage)"},
		{`{"gamma_flip": 246.5}`, "246.50 (unverified level, status: unknown)"},
		{`{"gamma_flip": null, "gamma_flip_status": "no_boundary"}`, "Gamma flip          not available (status: no_boundary)"},
		{`{"gamma_flip": null, "gamma_flip_status": "available"}`, "Gamma flip          not available\n"},
	}
	for _, c := range cases {
		body := `{"symbol": "AAPL", "underlying_price": 250.0, "levels": ` + c.levels + `}`
		f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
			"/v1/exposure/levels/AAPL": respond(200, body),
		})
		code, out, _ := runCLI(f, testKey, "levels", "AAPL")
		if code != exitOK {
			t.Fatalf("exit = %d", code)
		}
		if !strings.Contains(out, c.want) {
			t.Errorf("levels %s: output missing %q:\n%s", c.levels, c.want, out)
		}
		if strings.Contains(out, "(available)") {
			t.Errorf("levels %s: an unverified flip is shown as available:\n%s", c.levels, out)
		}
		if !strings.Contains(out, "Call wall           n/a") {
			t.Errorf("levels %s: a missing wall is not n/a:\n%s", c.levels, out)
		}
	}
}

// ── gex ──────────────────────────────────────────────────────────────────────

func gexRoutes() map[string]func(http.ResponseWriter, *http.Request) {
	return map[string]func(http.ResponseWriter, *http.Request){
		"/v1/options/AAPL":         respond(200, optionsBody),
		"/v1/exposure/gex/AAPL":    respond(200, gexBody),
		"/v1/exposure/levels/AAPL": respond(200, levelsBody),
		"/v1/pricing/greeks":       respond(200, greeksBody),
	}
}

func TestGexNextSkipsTodayAndPastDates(t *testing.T) {
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		// 10:00 in New York on 2027-01-13: skip 01-08 (past) and 01-13 (today).
		{"midday", time.Date(2027, 1, 13, 15, 0, 0, 0, time.UTC), "2027-01-14"},
		// 21:30 in New York on 2027-01-13 is already 01-14 in UTC; the New York date decides.
		{"evening", time.Date(2027, 1, 14, 2, 30, 0, 0, time.UTC), "2027-01-14"},
		// 2027-01-14 in New York: skip it, take 01-15.
		{"next day", time.Date(2027, 1, 14, 15, 0, 0, 0, time.UTC), "2027-01-15"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fixClock(t, c.at)
			f := newFakeAPI(t, gexRoutes())
			code, out, errOut := runCLI(f, testKey, "gex", "AAPL")
			if code != exitOK {
				t.Fatalf("exit = %d, stderr = %q", code, errOut)
			}
			calls := f.calls()
			if len(calls) != 2 || calls[0].Path != "/v1/options/AAPL" || calls[1].Path != "/v1/exposure/gex/AAPL" {
				t.Fatalf("requests = %+v", calls)
			}
			if got := calls[1].Query.Get("expiration"); got != c.want {
				t.Errorf("expiration = %q, want %q", got, c.want)
			}
			if !strings.Contains(out, "expiration "+c.want) {
				t.Errorf("output does not name expiration %s:\n%s", c.want, out)
			}
		})
	}
}

func TestGexNextNoLaterExpiry(t *testing.T) {
	fixClock(t, time.Date(2027, 2, 1, 15, 0, 0, 0, time.UTC))
	f := newFakeAPI(t, gexRoutes())
	code, _, errOut := runCLI(f, testKey, "gex", "AAPL")
	if code != exitAPI {
		t.Fatalf("exit = %d, want %d", code, exitAPI)
	}
	if !strings.Contains(errOut, "no listed AAPL expiration after 2027-02-01") {
		t.Errorf("stderr = %q", errOut)
	}
	if n := len(f.calls()); n != 1 {
		t.Errorf("requests = %d, want 1 (no GEX call)", n)
	}
}

func TestNextExpiration(t *testing.T) {
	exps := []flashalpha.OptionsExpiration{
		{Expiration: "2027-03-19"}, {Expiration: "2027-01-13"}, {Expiration: "bad"}, {Expiration: "2027-01-12"}, {Expiration: "2027-02-19"},
	}
	if got := nextExpiration(exps, "2027-01-13"); got != "2027-02-19" {
		t.Errorf("nextExpiration = %q, want 2027-02-19", got)
	}
	if got := nextExpiration(exps, "2027-03-19"); got != "" {
		t.Errorf("nextExpiration after the last = %q, want empty", got)
	}
}

func TestGexExplicitExpirationAndText(t *testing.T) {
	f := newFakeAPI(t, gexRoutes())
	code, out, errOut := runCLI(f, testKey, "gex", "AAPL", "--expiration", "2027-01-15")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Query.Get("expiration") != "2027-01-15" {
		t.Fatalf("requests = %+v, want one GEX call for 2027-01-15", calls)
	}
	for _, want := range []string{
		"Gamma exposure for AAPL, expiration 2027-01-15",
		"Net GEX             412,500,000 (positive)",
		"Gamma flip          246.50 (available)",
		"Top 5 strikes by |net GEX|",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

// strikeRows returns the strike column of the GEX table, in order.
func strikeRows(out string) []string {
	var rows []string
	inTable := false
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "Strike" {
			inTable = true
			continue
		}
		if inTable && len(fields) == 4 {
			rows = append(rows, fields[0])
		}
	}
	return rows
}

func TestGexTopOrdering(t *testing.T) {
	f := newFakeAPI(t, gexRoutes())
	code, out, errOut := runCLI(f, testKey, "gex", "AAPL", "--expiration=2027-01-15", "--top", "3")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	got := strings.Join(strikeRows(out), ",")
	if got != "245.00,255.00,250.00" {
		t.Errorf("top 3 strikes = %s, want 245.00,255.00,250.00:\n%s", got, out)
	}
	if !strings.Contains(out, "-90,000,000") {
		t.Errorf("negative net GEX not shown with its sign:\n%s", out)
	}

	// Default top is 10; the row without net GEX is left out.
	_, out, _ = runCLI(f, testKey, "gex", "AAPL", "--expiration=2027-01-15")
	if got := strings.Join(strikeRows(out), ","); got != "245.00,255.00,250.00,240.00,252.50" {
		t.Errorf("all strikes = %s:\n%s", got, out)
	}
}

func TestGexJSON(t *testing.T) {
	fixClock(t, time.Date(2027, 1, 13, 15, 0, 0, 0, time.UTC))
	f := newFakeAPI(t, gexRoutes())
	code, out, _ := runCLI(f, testKey, "gex", "AAPL", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if got["net_gex"] != 412500000.0 {
		t.Errorf("net_gex = %v", got["net_gex"])
	}
}

// ── greeks ───────────────────────────────────────────────────────────────────

func TestGreeksQuery(t *testing.T) {
	f := newFakeAPI(t, gexRoutes())
	code, out, errOut := runCLI(f, testKey, "greeks", "--spot", "450", "--strike=455", "--dte", "30", "--sigma", "0.2", "--type", "PUT")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Path != "/v1/pricing/greeks" {
		t.Fatalf("requests = %+v", calls)
	}
	q := calls[0].Query
	for k, want := range map[string]string{"spot": "450", "strike": "455", "dte": "30", "sigma": "0.2", "type": "put"} {
		if got := q.Get(k); got != want {
			t.Errorf("query %s = %q, want %q", k, got, want)
		}
	}
	for _, want := range []string{"BSM Greeks for a put: spot 450, strike 455, 30 days, sigma 0.2", "Theoretical price   11.5000", "Delta               -0.520000"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	// --type defaults to call.
	_, _, _ = runCLI(f, testKey, "greeks", "--spot", "450", "--strike", "455", "--dte", "30", "--sigma", "0.2")
	if got := f.calls()[1].Query.Get("type"); got != "call" {
		t.Errorf("default type = %q, want call", got)
	}
}

// ── usage, key and errors ────────────────────────────────────────────────────

func TestMissingKeyExits2(t *testing.T) {
	f := newFakeAPI(t, gexRoutes())
	for _, key := range []string{"", "   "} {
		code, out, errOut := runCLI(f, key, "levels", "AAPL")
		if code != exitUsage {
			t.Errorf("exit = %d, want %d", code, exitUsage)
		}
		if !strings.Contains(errOut, "FLASHALPHA_API_KEY is not set") || out != "" {
			t.Errorf("stdout = %q, stderr = %q", out, errOut)
		}
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestBadUsageExits2(t *testing.T) {
	f := newFakeAPI(t, gexRoutes())
	cases := [][]string{
		{},
		{"bogus"},
		{"levels"},
		{"levels", "AAPL", "MSFT"},
		{"levels", "AAPL", "--nope"},
		{"gex"},
		{"gex", "AAPL", "--top", "0"},
		{"gex", "AAPL", "--top", "ten"},
		{"gex", "AAPL", "--expiration", "2027-13-01"},
		{"gex", "AAPL", "--expiration", "soon"},
		{"gex", "AAPL", "--expiration"},
		{"greeks", "--spot", "450", "--strike", "455", "--dte", "30"},
		{"greeks", "--spot", "-1", "--strike", "455", "--dte", "30", "--sigma", "0.2"},
		{"greeks", "--spot", "450", "--strike", "455", "--dte", "30", "--sigma", "0.2", "--type", "straddle"},
		{"greeks", "AAPL", "--spot", "450", "--strike", "455", "--dte", "30", "--sigma", "0.2"},
		{"version", "extra"},
	}
	for _, args := range cases {
		code, _, errOut := runCLI(f, testKey, args...)
		if code != exitUsage {
			t.Errorf("%q: exit = %d, want %d", args, code, exitUsage)
		}
		if errOut == "" {
			t.Errorf("%q: nothing on stderr", args)
		}
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestVersionAndHelp(t *testing.T) {
	f := newFakeAPI(t, gexRoutes())
	code, out, _ := runCLI(f, "", "version")
	if code != exitOK || !strings.Contains(out, "flashalpha "+version) {
		t.Errorf("version: exit = %d, out = %q", code, out)
	}
	if version != "1.6.0" {
		t.Errorf("version = %q, want 1.6.0", version)
	}
	code, out, _ = runCLI(f, "", "--help")
	if code != exitOK || !strings.Contains(out, "flashalpha gex SYMBOL") {
		t.Errorf("help: exit = %d, out = %q", code, out)
	}
	code, out, _ = runCLI(f, "", "gex", "-h")
	if code != exitOK || !strings.Contains(out, "usage: flashalpha gex") {
		t.Errorf("gex -h: exit = %d, out = %q", code, out)
	}
}

func TestUnauthorizedExits1WithoutKey(t *testing.T) {
	// A server that echoes the key back must not get it printed.
	body := `{"title": "Unauthorized", "status": 401, "detail": "Invalid API key ` + testKey + `."}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/AAPL": respond(401, body),
	})
	code, out, errOut := runCLI(f, testKey, "levels", "AAPL")
	if code != exitAPI {
		t.Fatalf("exit = %d, want %d", code, exitAPI)
	}
	if strings.Contains(errOut, testKey) || strings.Contains(out, testKey) {
		t.Errorf("output contains the key: stdout %q stderr %q", out, errOut)
	}
	if !strings.Contains(errOut, "HTTP 401") || !strings.Contains(errOut, "Invalid API key ***.") {
		t.Errorf("stderr = %q", errOut)
	}

	_, err := f.newClient(testKey).ExposureLevels(context.Background(), "AAPL")
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("err.Error() contains the key: %q", err.Error())
	}
}

func TestTierRestrictedShowsPlansAndTryInstead(t *testing.T) {
	body := `{"status": "ERROR", "error": "tier_restricted",
	  "message": "ETF symbols require the Basic plan or higher.",
	  "current_plan": "Free", "required_plan": "Basic",
	  "try_instead": "/v1/exposure/levels/AAPL"}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/levels/SPY": respond(403, body),
	})
	code, _, errOut := runCLI(f, testKey, "levels", "SPY")
	if code != exitAPI {
		t.Fatalf("exit = %d, want %d", code, exitAPI)
	}
	for _, want := range []string{"HTTP 403", "current plan:  Free", "required plan: Basic", "try instead:   /v1/exposure/levels/AAPL"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut)
		}
	}

	// Without try_instead, that line is left out. A same-day (0DTE) expiry needs Growth.
	f = newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/gex/AAPL": respond(403, `{"error": "tier_restricted", "message": "Same-day expirations require the Growth plan.", "current_plan": "Free", "required_plan": "Growth"}`),
	})
	code, _, errOut = runCLI(f, testKey, "gex", "AAPL", "--expiration", "2027-01-13")
	if code != exitAPI || strings.Contains(errOut, "try instead") || !strings.Contains(errOut, "required plan: Growth") {
		t.Errorf("exit = %d, stderr = %q", code, errOut)
	}
}

func TestGexDefaultTopIsTen(t *testing.T) {
	// Sample data: 12 strikes whose |net GEX| grows with the strike.
	var rows []string
	for i := 1; i <= 12; i++ {
		sign := 1
		if i%2 == 0 {
			sign = -1
		}
		rows = append(rows, fmt.Sprintf(`{"strike": %d, "call_gex": 0, "put_gex": 0, "net_gex": %d}`, 200+i, sign*i*1000000))
	}
	body := `{"symbol": "AAPL", "net_gex": 1000000, "strikes": [` + strings.Join(rows, ",") + `]}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/exposure/gex/AAPL": respond(200, body),
	})
	code, out, errOut := runCLI(f, testKey, "gex", "AAPL", "--expiration", "2027-01-15")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	want := "212.00,211.00,210.00,209.00,208.00,207.00,206.00,205.00,204.00,203.00"
	if got := strings.Join(strikeRows(out), ","); got != want {
		t.Errorf("default top strikes = %s, want %s:\n%s", got, want, out)
	}
}

func TestEmptyOrInvalidResponseExits1(t *testing.T) {
	for _, body := range []string{"", "{}", "not json"} {
		f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
			"/v1/exposure/levels/AAPL": respond(200, body),
		})
		for _, args := range [][]string{{"levels", "AAPL"}, {"levels", "AAPL", "--json"}} {
			code, out, errOut := runCLI(f, testKey, args...)
			if code != exitAPI || out != "" || !strings.Contains(errOut, "empty or invalid response") {
				t.Errorf("body %q %v: exit = %d, stdout = %q, stderr = %q", body, args, code, out, errOut)
			}
		}
	}
}

// failAfter accepts n writes, then fails every later one.
type failAfter struct {
	n   int
	buf bytes.Buffer
}

func (f *failAfter) Write(p []byte) (int, error) {
	if f.n <= 0 {
		return 0, errors.New("disk full")
	}
	f.n--
	return f.buf.Write(p)
}

func TestWriteErrorExits1(t *testing.T) {
	f := newFakeAPI(t, gexRoutes())
	for _, key := range []string{testKey, ""} {
		stdout := &failAfter{n: 1}
		var stderr bytes.Buffer
		args := []string{"levels", "AAPL"}
		if key == "" {
			args = []string{"version"}
			stdout.n = 0
		}
		code := run(args, env(key), f.newClient, stdout, &stderr)
		if code != exitAPI || !strings.Contains(stderr.String(), "write output: disk full") {
			t.Errorf("%v: exit = %d, stderr = %q", args, code, stderr.String())
		}
	}
}

func TestNetworkErrorExits1(t *testing.T) {
	f := newFakeAPI(t, gexRoutes())
	f.srv.Close()
	code, _, errOut := runCLI(f, testKey, "levels", "AAPL")
	if code != exitAPI {
		t.Fatalf("exit = %d, want %d", code, exitAPI)
	}
	if strings.Contains(errOut, testKey) {
		t.Errorf("stderr contains the key: %q", errOut)
	}
	if !strings.HasPrefix(errOut, "flashalpha: request:") {
		t.Errorf("stderr = %q, want one flashalpha: prefix", errOut)
	}
}

func TestRedactWriter(t *testing.T) {
	var buf bytes.Buffer
	w := &redactWriter{w: &buf, key: "abc123"}
	n, err := w.Write([]byte("key=abc123 again abc123"))
	if err != nil || n != len("key=abc123 again abc123") {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if buf.String() != "key=*** again ***" {
		t.Errorf("got %q", buf.String())
	}
}

func TestDollars(t *testing.T) {
	for in, want := range map[float64]string{
		0: "0", 999: "999", 1000: "1,000", -9600000: "-9,600,000", 412500000.4: "412,500,000", -0.2: "0",
	} {
		if got := dollars(in); got != want {
			t.Errorf("dollars(%v) = %q, want %q", in, got, want)
		}
	}
}
