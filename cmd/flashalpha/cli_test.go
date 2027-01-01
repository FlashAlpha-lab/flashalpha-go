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
	"os"
	"path/filepath"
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
		if lv["gamma_flip_status"] != "available" {
			t.Errorf("%v: levels.gamma_flip_status = %v, want available", args, lv["gamma_flip_status"])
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
		// iv
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30"},
		{"iv", "--spot", "0", "--strike", "105", "--dte", "30", "--price", "2.5"},
		{"iv", "--spot", "100", "--strike", "-105", "--dte", "30", "--price", "2.5"},
		{"iv", "--spot", "100", "--strike", "105", "--dte", "-1", "--price", "2.5"},
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "0"},
		{"iv", "--spot", "NaN", "--strike", "105", "--dte", "30", "--price", "2.5"},
		{"iv", "--spot", "100", "--strike", "Inf", "--dte", "30", "--price", "2.5"},
		{"iv", "--spot", "100", "--strike", "105", "--dte", "+Inf", "--price", "2.5"},
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "abc"},
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5", "--type", "straddle"},
		{"iv", "AAPL", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5"},
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5", "--sigma", "0.2"},
		// account
		{"account", "extra"},
		{"account", "--plan"},
		// maxpain
		{"maxpain"},
		{"maxpain", "AAPL", "MSFT"},
		{"maxpain", "AAPL", "--expiration", "2027-02-30"},
		{"maxpain", "AAPL", "--expiration", "next"},
		{"maxpain", "AAPL", "--expiration", ""},
		{"maxpain", "AAPL", "--expiration"},
		{"maxpain", "AAPL", "--top", "3"},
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
	if version != "1.9.0" {
		t.Errorf("version = %q, want 1.9.0", version)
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

// ── iv ───────────────────────────────────────────────────────────────────────

// Sample data: round illustrative values, not the BSM result for these inputs.
const ivBody = `{
  "inputs": {"spot": 100, "strike": 105, "dte": 30, "price": 2.5, "type": "put",
             "risk_free_rate": 0.045, "dividend_yield": 0.013},
  "implied_volatility": 0.25,
  "implied_volatility_pct": 25.0
}`

func ivRoutes() map[string]func(http.ResponseWriter, *http.Request) {
	return map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/iv": respond(200, ivBody),
	}
}

func TestIVQueryAndText(t *testing.T) {
	f := newFakeAPI(t, ivRoutes())
	code, out, errOut := runCLI(f, testKey, "iv", "--spot", "100", "--strike=105", "--dte", "30", "--price", "2.5", "--type", "PUT")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Path != "/v1/pricing/iv" || calls[0].Key != testKey {
		t.Fatalf("requests = %+v", calls)
	}
	q := calls[0].Query
	for k, want := range map[string]string{"spot": "100", "strike": "105", "dte": "30", "price": "2.5", "type": "put"} {
		if got := q.Get(k); got != want {
			t.Errorf("query %s = %q, want %q", k, got, want)
		}
	}
	if len(q) != 5 {
		t.Errorf("query = %v, want exactly spot, strike, dte, price and type", q)
	}
	for _, want := range []string{
		"Implied volatility for a put: spot 100, strike 105, 30 days, price 2.5\n",
		"  Implied volatility  0.250000\n",
		"  As a percent        25.00%\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want empty", errOut)
	}

	// --type defaults to call, and dte 0 (expiring today) is allowed.
	code, _, errOut = runCLI(f, testKey, "iv", "--spot", "100", "--strike", "105", "--dte", "0", "--price", "2.5")
	if code != exitOK {
		t.Fatalf("dte 0: exit = %d, stderr = %q", code, errOut)
	}
	q = f.calls()[1].Query
	if q.Get("type") != "call" || q.Get("dte") != "0" {
		t.Errorf("default query = %v, want type call and dte 0", q)
	}
}

func TestIVPercentFallsBackToDecimal(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/iv": respond(200, `{"implied_volatility": 0.4}`),
	})
	code, out, errOut := runCLI(f, testKey, "iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	if !strings.Contains(out, "As a percent        40.00%") {
		t.Errorf("output:\n%s", out)
	}
}

func TestIVPercentFromDecimalNotRoundedPct(t *testing.T) {
	// Sample data: the API's implied_volatility_pct is rounded to one decimal.
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/iv": respond(200, `{"implied_volatility": 0.18456, "implied_volatility_pct": 18.5}`),
	})
	code, out, errOut := runCLI(f, testKey, "iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	for _, want := range []string{"Implied volatility  0.184560\n", "As a percent        18.46%\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestIVJSON(t *testing.T) {
	f := newFakeAPI(t, ivRoutes())
	code, out, errOut := runCLI(f, testKey, "iv", "--json", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if got["implied_volatility"] != 0.25 || got["implied_volatility_pct"] != 25.0 {
		t.Errorf("JSON = %v", got)
	}
	if !strings.Contains(out, "\n  \"implied_volatility\": 0.25") {
		t.Errorf("output is not indented JSON:\n%s", out)
	}
}

func TestIV422(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/iv": respond(422, `{"status": "ERROR", "error": "iv_not_found", "message": "Could not determine implied volatility."}`),
	})
	for _, args := range [][]string{
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "90"},
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "90", "--json"},
	} {
		code, out, errOut := runCLI(f, testKey, args...)
		if code != exitAPI {
			t.Fatalf("%v: exit = %d, want %d", args, code, exitAPI)
		}
		want := "flashalpha: the API could not determine IV: the price is outside the arbitrage-free range (HTTP 422)"
		if !strings.HasPrefix(errOut, want) || out != "" {
			t.Errorf("%v: stdout = %q, stderr = %q", args, out, errOut)
		}
	}

	// A 422 with no body still gets the explanation.
	f = newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/iv": respond(422, ``),
	})
	code, _, errOut := runCLI(f, testKey, "iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "90")
	if code != exitAPI || !strings.Contains(errOut, ivNotFound) {
		t.Errorf("empty 422: exit = %d, stderr = %q", code, errOut)
	}
}

func TestIVWithoutValueExits1(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/iv": respond(200, `{"inputs": {"spot": 100}, "implied_volatility": null}`),
	})
	for _, args := range [][]string{
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5"},
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5", "--json"},
	} {
		code, out, errOut := runCLI(f, testKey, args...)
		if code != exitAPI || out != "" || !strings.Contains(errOut, "no implied_volatility") {
			t.Errorf("%v: exit = %d, stdout = %q, stderr = %q", args, code, out, errOut)
		}
	}
}

// ── account ──────────────────────────────────────────────────────────────────

// Sample data: a made-up account, not a real user.
const accountBody = `{
  "user_id": "00000000-0000-4000-8000-000000000001",
  "email": "sample.user@example.com",
  "plan": "free",
  "chart_plan": "free",
  "daily_limit": "5",
  "usage_today": 2,
  "remaining": "3",
  "resets_at": "2027-01-14T00:00:00Z"
}`

func assertNoPersonalData(t *testing.T, label, s string) {
	t.Helper()
	for _, bad := range []string{"sample.user@example.com", "@example.com", "00000000-0000-4000-8000-000000000001", "email", "user_id"} {
		if strings.Contains(s, bad) {
			t.Errorf("%s contains %q:\n%s", label, bad, s)
		}
	}
}

func TestAccountText(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/account": respond(200, accountBody),
	})
	code, out, errOut := runCLI(f, testKey, "account")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Path != "/v1/account" || len(calls[0].Query) != 0 || calls[0].Key != testKey {
		t.Fatalf("requests = %+v, want one GET /v1/account without a query", calls)
	}
	want := "FlashAlpha account\n" +
		"  Plan                free\n" +
		"  Daily limit         5\n" +
		"  Used today          2\n" +
		"  Remaining           3\n" +
		"  Resets at           2027-01-14T00:00:00Z\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	assertNoPersonalData(t, "stdout", out)
	assertNoPersonalData(t, "stderr", errOut)
}

func TestAccountUnlimitedAndMissing(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/account": respond(200, `{"plan": "enterprise", "daily_limit": "unlimited", "usage_today": 0, "remaining": "unlimited", "Email": "x@example.com", "userId": "u-1"}`),
	})
	code, out, _ := runCLI(f, testKey, "account")
	if code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	for _, want := range []string{"Daily limit         unlimited", "Used today          0", "Remaining           unlimited", "Resets at           n/a"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	code, out, errOut := runCLI(f, testKey, "account", "--json")
	if code != exitOK {
		t.Fatalf("--json: exit = %d, stderr = %q", code, errOut)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	for _, k := range []string{"Email", "userId"} {
		if _, ok := got[k]; ok {
			t.Errorf("--json kept %s", k)
		}
	}
	if got["plan"] != "enterprise" {
		t.Errorf("JSON = %v", got)
	}
	if strings.Contains(out+errOut, "x@example.com") || strings.Contains(out+errOut, "u-1") {
		t.Errorf("--json keeps a personal field under another spelling:\n%s%s", out, errOut)
	}
}

func TestAccountNestedPersonalFields(t *testing.T) {
	// Sample data: identifiers nested in an object and in arrays of arrays.
	body := `{"plan": {"name": "free", "email": "n@example.com"}, "daily_limit": "5",
	  "usage_today": 1, "remaining": "4", "members": [[{"user_id": "u-nested", "role": "owner"}]]}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/account": respond(200, body),
	})
	for _, args := range [][]string{{"account"}, {"account", "--json"}} {
		code, out, errOut := runCLI(f, testKey, args...)
		if code != exitOK {
			t.Fatalf("%v: exit = %d, stderr = %q", args, code, errOut)
		}
		for _, bad := range []string{"n@example.com", "u-nested", "email", "user_id"} {
			if strings.Contains(out+errOut, bad) {
				t.Errorf("%v: output contains %q:\n%s", args, bad, out)
			}
		}
		if !strings.Contains(out, "owner") && args[len(args)-1] == "--json" {
			t.Errorf("%v: other nested fields were dropped:\n%s", args, out)
		}
	}
}

func TestAccountJSON(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/account": respond(200, accountBody),
	})
	code, out, errOut := runCLI(f, testKey, "account", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if _, ok := got["email"]; ok {
		t.Error("--json kept email")
	}
	if _, ok := got["user_id"]; ok {
		t.Error("--json kept user_id")
	}
	if got["plan"] != "free" || got["remaining"] != "3" || got["usage_today"] != 2.0 || got["chart_plan"] != "free" {
		t.Errorf("JSON = %v", got)
	}
	assertNoPersonalData(t, "stdout", out)
}

// ── maxpain ──────────────────────────────────────────────────────────────────

// Sample data. signal and the description are present so the tests can check
// that the command never prints them. Per-expiry rows are out of order.
const maxPainBody = `{
  "symbol": "AAPL",
  "underlying_price": 252.5,
  "as_of": "2027-01-13T15:30:00Z",
  "max_pain_strike": 250,
  "distance": {"absolute": 2.5, "percent": 0.99, "direction": "above"},
  "signal": "bullish",
  "expiration": "2027-01-15",
  "put_call_oi_ratio": 1.25,
  "pain_curve": [{"strike": 250, "call_pain": 1000000, "put_pain": 2000000, "total_pain": 3000000}],
  "oi_by_strike": [{"strike": 250, "call_oi": 1000, "put_oi": 1250, "total_oi": 2250, "call_volume": 100, "put_volume": 120}],
  "max_pain_by_expiration": [
    {"expiration": "2027-02-19", "max_pain_strike": 245, "dte": 37, "total_oi": 300000},
    {"expiration": "2027-01-15", "max_pain_strike": 250, "dte": 2, "total_oi": 120000},
    {"expiration": "bad-date", "max_pain_strike": 1, "dte": 0, "total_oi": 1},
    {"expiration": "2027-03-19", "max_pain_strike": 240, "dte": 65, "total_oi": 400000},
    {"expiration": "2027-01-22", "max_pain_strike": 250, "dte": 9, "total_oi": 90000},
    {"expiration": "2027-06-18", "max_pain_strike": 235, "dte": 156, "total_oi": 500000},
    {"expiration": "2027-01-29", "max_pain_strike": 255, "dte": 16, "total_oi": 60000},
    {"expiration": "2027-02-05", "max_pain_strike": 250, "dte": 23, "total_oi": 50000}
  ],
  "dealer_alignment": {"alignment": "converging", "description": "Sample text with a bearish and a bullish word.",
                       "gamma_flip": 248, "call_wall": 260, "put_wall": 240},
  "regime": "positive_gamma",
  "expected_move": {"straddle_price": 5.0, "atm_iv": 25.0, "max_pain_within_expected_range": true},
  "pin_probability": 60
}`

// assertNoSignal checks that neither the API's signal nor its alignment
// description reached the output.
func assertNoSignal(t *testing.T, label, s string) {
	t.Helper()
	lower := strings.ToLower(s)
	for _, bad := range []string{"signal", "bullish", "bearish", "description", "sample text"} {
		if strings.Contains(lower, bad) {
			t.Errorf("%s contains %q:\n%s", label, bad, s)
		}
	}
}

// expiryRows returns the expiration column of the maxpain per-expiry table.
func expiryRows(out string) []string {
	var rows []string
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			continue
		}
		if _, err := time.Parse("2006-01-02", fields[0]); err == nil {
			rows = append(rows, fields[0])
		}
	}
	return rows
}

func TestMaxPainText(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/maxpain/AAPL": respond(200, maxPainBody),
	})
	code, out, errOut := runCLI(f, testKey, "maxpain", "aapl")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Path != "/v1/maxpain/AAPL" || len(calls[0].Query) != 0 || calls[0].Key != testKey {
		t.Fatalf("requests = %+v, want one GET /v1/maxpain/AAPL without a query", calls)
	}
	for _, want := range []string{
		"Max pain for AAPL (as of 2027-01-13T15:30:00Z)\n",
		"  Expiration          2027-01-15\n",
		"  Max pain strike     250.00\n",
		"  Spot                252.50\n",
		"  Distance            2.50 (0.99%), spot is above max pain\n",
		"  Put/call OI ratio   1.25\n",
		"  Pin probability     60 of 100\n",
		"  Dealer alignment    converging\n",
		"  Gamma flip          248.00\n",
		"  Call wall           260.00\n",
		"  Put wall            240.00\n",
		"Max pain by expiration (5 of 7, earliest first)\n",
		"  2027-01-15     250.00      2      120,000\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	got := strings.Join(expiryRows(out), ",")
	if want := "2027-01-15,2027-01-22,2027-01-29,2027-02-05,2027-02-19"; got != want {
		t.Errorf("expiry rows = %s, want %s:\n%s", got, want, out)
	}
	assertNoSignal(t, "stdout", out)
	assertNoSignal(t, "stderr", errOut)
}

func TestMaxPainExpirationQuery(t *testing.T) {
	body := `{"symbol": "AAPL", "underlying_price": 247.5, "max_pain_strike": 250, "signal": "bearish",
	  "distance": {"absolute": 2.5, "percent": 1.01, "direction": "below"},
	  "expiration": "2027-01-22", "put_call_oi_ratio": 0.8, "max_pain_by_expiration": null,
	  "dealer_alignment": {"alignment": "diverging", "description": "bearish", "gamma_flip": null, "gamma_flip_status": "no_boundary", "call_wall": 255, "put_wall": 245},
	  "pin_probability": 15}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/maxpain/AAPL": respond(200, body),
	})
	code, out, errOut := runCLI(f, testKey, "maxpain", "--expiration", "2027-01-22", "AAPL")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Query.Get("expiration") != "2027-01-22" || len(calls[0].Query) != 1 {
		t.Fatalf("requests = %+v, want expiration=2027-01-22 only", calls)
	}
	for _, want := range []string{
		"Distance            2.50 (1.01%), spot is below max pain",
		"Gamma flip          not available (status: no_boundary)",
		"Dealer alignment    diverging",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Max pain by expiration") {
		t.Errorf("a single-expiry answer printed the per-expiry table:\n%s", out)
	}
	assertNoSignal(t, "stdout", out)
}

func TestMaxPainMissingFields(t *testing.T) {
	// Sample data: a sparse body, and spot exactly at max pain.
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/maxpain/AAPL": respond(200, `{"symbol": "AAPL", "distance": {"absolute": 0, "percent": 0, "direction": "at"}, "max_pain_by_expiration": []}`),
	})
	code, out, errOut := runCLI(f, testKey, "maxpain", "AAPL")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	for _, want := range []string{
		"Max pain for AAPL\n",
		"  Expiration          full chain\n",
		"  Max pain strike     n/a\n",
		"  Distance            0.00 (0.00%), spot is at max pain\n",
		"  Put/call OI ratio   n/a\n",
		"  Pin probability     n/a\n",
		"  Dealer alignment    n/a\n",
		"  Gamma flip          not available\n",
		"  Put wall            n/a\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Max pain by expiration") {
		t.Errorf("an empty calendar printed the per-expiry table:\n%s", out)
	}
}

func TestMaxPainJSON(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/maxpain/AAPL": respond(200, maxPainBody),
	})
	code, out, errOut := runCLI(f, testKey, "maxpain", "AAPL", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if _, ok := got["signal"]; ok {
		t.Error("--json kept signal")
	}
	da, ok := got["dealer_alignment"].(map[string]interface{})
	if !ok || da["alignment"] != "converging" || da["call_wall"] != 260.0 {
		t.Fatalf("dealer_alignment = %v", got["dealer_alignment"])
	}
	if _, ok := da["description"]; ok {
		t.Error("--json kept the alignment description")
	}
	if got["max_pain_strike"] != 250.0 || got["pin_probability"] != 60.0 {
		t.Errorf("JSON = %v", got)
	}
	if rows, ok := got["max_pain_by_expiration"].([]interface{}); !ok || len(rows) != 8 {
		t.Errorf("--json should pass every per-expiry row through, got %v", got["max_pain_by_expiration"])
	}
	assertNoSignal(t, "stdout", out)
}

func TestMaxPain403NamesPlan(t *testing.T) {
	// Without required_plan in the body, the command names Basic (docs/api.md).
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/maxpain/AAPL": respond(403, `{"status": "ERROR", "error": "tier_restricted",
		  "message": "Max pain requires a higher plan.", "current_plan": "Free",
		  "try_instead": "/v1/exposure/levels/AAPL"}`),
	})
	code, out, errOut := runCLI(f, testKey, "maxpain", "AAPL")
	if code != exitAPI || out != "" {
		t.Fatalf("exit = %d, stdout = %q", code, out)
	}
	for _, want := range []string{
		"your plan does not cover this request (HTTP 403): Max pain requires a higher plan.",
		"current plan:  Free",
		"required plan: Basic",
		"try instead:   /v1/exposure/levels/AAPL",
		"Plans: https://flashalpha.com/docs",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut)
		}
	}

	// A required_plan from the API is shown as sent.
	f = newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/maxpain/AAPL": respond(403, `{"error": "tier_restricted", "message": "Upgrade required.", "current_plan": "Free", "required_plan": "Basic"}`),
	})
	code, _, errOut = runCLI(f, testKey, "maxpain", "AAPL", "--json")
	if code != exitAPI || !strings.Contains(errOut, "required plan: Basic") || strings.Contains(errOut, "try instead") {
		t.Errorf("exit = %d, stderr = %q", code, errOut)
	}

	// Live futures data needs Growth on every endpoint, so a futures symbol
	// without required_plan in the body names Growth.
	f = newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/maxpain/ES=F": respond(403, `{"error": "tier_restricted", "message": "Upgrade required.", "current_plan": "Basic"}`),
	})
	code, _, errOut = runCLI(f, testKey, "maxpain", "ES=F")
	if code != exitAPI || !strings.Contains(errOut, "required plan: Growth") {
		t.Errorf("futures: exit = %d, stderr = %q", code, errOut)
	}
}

func TestMaxPainJSONDropsNestedSignal(t *testing.T) {
	// Sample data: signal inside an array of arrays and inside a nested object.
	body := `{"symbol": "AAPL", "max_pain_strike": 250, "signal": "bullish",
	  "extra": [[{"signal": "bearish", "strike": 250}]], "nested": {"inner": {"signal": "neutral", "kept": 1}}}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/maxpain/AAPL": respond(200, body),
	})
	code, out, errOut := runCLI(f, testKey, "maxpain", "AAPL", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	assertNoSignal(t, "stdout", out)
	assertNoSignal(t, "stderr", errOut)
	if !strings.Contains(out, `"kept": 1`) || !strings.Contains(out, `"strike": 250`) {
		t.Errorf("other nested fields were dropped:\n%s", out)
	}
}

func TestMaxPainFlipStatusWhenSent(t *testing.T) {
	// Sample data: when the API does send a status, a non-available one is shown.
	body := `{"symbol": "AAPL", "dealer_alignment": {"gamma_flip": 248, "gamma_flip_status": "insufficient_local_coverage"}}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/maxpain/AAPL": respond(200, body),
	})
	code, out, errOut := runCLI(f, testKey, "maxpain", "AAPL")
	if code != exitOK || !strings.Contains(out, "Gamma flip          248.00 (unverified level, status: insufficient_local_coverage)") {
		t.Errorf("exit = %d, stderr = %q, out:\n%s", code, errOut, out)
	}
}

func TestRedactWriterEscapedKey(t *testing.T) {
	// A synthetic key with characters that JSON and %q escape.
	key := `k"e\y<&>`
	var buf bytes.Buffer
	w := &redactWriter{w: &buf, key: key}
	b, err := json.Marshal(map[string]string{"plan": key})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(w, "%s\n", b)
	fmt.Fprintf(w, "arg %q\n", key)
	fmt.Fprintf(w, "raw %s\n", key)
	got := buf.String()
	if strings.Count(got, "***") != 3 {
		t.Errorf("not every form of the key was masked:\n%s", got)
	}
	var decoded map[string]string
	first := strings.SplitN(got, "\n", 2)[0]
	if err := json.Unmarshal([]byte(first), &decoded); err != nil || decoded["plan"] == key {
		t.Errorf("decoded JSON = %v, %v", decoded, err)
	}
}

// ── key redaction and usage for the new commands ─────────────────────────────

func TestNewCommandsRedactEchoedKey(t *testing.T) {
	echo := `{"status": "ERROR", "message": "Bad request for key ` + testKey + `."}`
	cases := []struct {
		name   string
		path   string
		status int
		body   string
		args   []string
		code   int
	}{
		{"iv 400", "/v1/pricing/iv", 400, echo, []string{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5"}, exitAPI},
		{"iv 422", "/v1/pricing/iv", 422, echo, []string{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5"}, exitAPI},
		{"account 500", "/v1/account", 500, echo, []string{"account"}, exitAPI},
		{"maxpain 403", "/v1/maxpain/AAPL", 403, `{"error": "tier_restricted", "message": "key ` + testKey + `", "try_instead": "/v1/x?k=` + testKey + `"}`, []string{"maxpain", "AAPL"}, exitAPI},
		{"maxpain 404", "/v1/maxpain/AAPL", 404, echo, []string{"maxpain", "AAPL"}, exitAPI},
		// A success body that carries the key: stdout is masked too.
		{"account 200", "/v1/account", 200, `{"plan": "` + testKey + `", "daily_limit": "50"}`, []string{"account"}, exitOK},
		{"account 200 json", "/v1/account", 200, `{"plan": "` + testKey + `", "daily_limit": "50"}`, []string{"account", "--json"}, exitOK},
		{"maxpain 200 json", "/v1/maxpain/AAPL", 200, `{"symbol": "AAPL", "regime": "` + testKey + `"}`, []string{"maxpain", "AAPL", "--json"}, exitOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){c.path: respond(c.status, c.body)})
			code, out, errOut := runCLI(f, testKey, c.args...)
			if code != c.code {
				t.Fatalf("exit = %d, want %d (stderr %q)", code, c.code, errOut)
			}
			if strings.Contains(out, testKey) || strings.Contains(errOut, testKey) {
				t.Errorf("the key was printed: stdout %q stderr %q", out, errOut)
			}
			if !strings.Contains(out+errOut, "***") {
				t.Errorf("the masked key is not shown: stdout %q stderr %q", out, errOut)
			}
		})
	}
}

func TestNewCommandsUnauthorized(t *testing.T) {
	body := `{"title": "Unauthorized", "status": 401, "detail": "Invalid API key ` + testKey + `."}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/iv":   respond(401, body),
		"/v1/account":      respond(401, body),
		"/v1/maxpain/AAPL": respond(401, body),
	})
	for _, args := range [][]string{
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5"},
		{"account"},
		{"maxpain", "AAPL"},
	} {
		code, out, errOut := runCLI(f, testKey, args...)
		if code != exitAPI || out != "" {
			t.Errorf("%v: exit = %d, stdout = %q", args, code, out)
		}
		if !strings.Contains(errOut, "HTTP 401") || strings.Contains(errOut, testKey) {
			t.Errorf("%v: stderr = %q", args, errOut)
		}
	}
}

func TestNewCommandsNeedKeyBeforeRequest(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/iv":   respond(200, ivBody),
		"/v1/account":      respond(200, accountBody),
		"/v1/maxpain/AAPL": respond(200, maxPainBody),
	})
	for _, args := range [][]string{
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5"},
		{"account"},
		{"maxpain", "AAPL"},
	} {
		code, out, errOut := runCLI(f, "", args...)
		if code != exitUsage || out != "" || !strings.Contains(errOut, "FLASHALPHA_API_KEY is not set") {
			t.Errorf("%v: exit = %d, stdout = %q, stderr = %q", args, code, out, errOut)
		}
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestNewCommandsHelp(t *testing.T) {
	f := newFakeAPI(t, nil)
	for cmd, want := range map[string]string{
		"iv":      "usage: flashalpha iv --spot S --strike K --dte D --price P [--type call|put] [--json]",
		"account": "usage: flashalpha account [--json]",
		"maxpain": "usage: flashalpha maxpain SYMBOL [--expiration YYYY-MM-DD] [--json]",
	} {
		code, out, _ := runCLI(f, "", cmd, "--help")
		if code != exitOK || !strings.Contains(out, want) {
			t.Errorf("%s --help: exit = %d, out = %q", cmd, code, out)
		}
	}
	_, out, _ := runCLI(f, "", "help")
	for _, want := range []string{"flashalpha iv --spot", "flashalpha account", "flashalpha maxpain SYMBOL", "Basic plan"} {
		if !strings.Contains(out, want) {
			t.Errorf("help missing %q", want)
		}
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestEmptyResponseNewCommandsExits1(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/pricing/iv":   respond(200, "{}"),
		"/v1/account":      respond(200, ""),
		"/v1/maxpain/AAPL": respond(200, "not json"),
	})
	for _, args := range [][]string{
		{"iv", "--spot", "100", "--strike", "105", "--dte", "30", "--price", "2.5"},
		{"account", "--json"},
		{"maxpain", "AAPL"},
	} {
		code, out, errOut := runCLI(f, testKey, args...)
		if code != exitAPI || out != "" || !strings.Contains(errOut, "empty or invalid response") {
			t.Errorf("%v: exit = %d, stdout = %q, stderr = %q", args, code, out, errOut)
		}
	}
}

// ── quote ────────────────────────────────────────────────────────────────────

// Sample data: synthetic quote with 2030 dates, not market data.
const quoteBody = `{
  "ticker": "AAPL",
  "bid": 120.05,
  "ask": 120.06,
  "mid": 120.055,
  "lastPrice": 120.055,
  "lastUpdate": "2030-01-08T15:30:00Z",
  "endpoint_version": "2030.01.01",
  "data_as_of": {"node": "sample-node", "equity_feed": "2030-01-08T15:30:00Z"},
  "sample_extra": "kept"
}`

// line is one label/value row as the CLI prints it.
func line(label, value string) string {
	return fmt.Sprintf("  %-19s %s\n", label, value)
}

func TestQuoteText(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/stockquote/AAPL": respond(200, quoteBody),
	})
	code, out, errOut := runCLI(f, testKey, "quote", "aapl")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Path != "/stockquote/AAPL" || len(calls[0].Query) != 0 || calls[0].Key != testKey {
		t.Fatalf("requests = %+v, want one GET /stockquote/AAPL", calls)
	}
	want := "Stock quote for AAPL\n" +
		line("Bid", "120.05") +
		line("Ask", "120.06") +
		line("Mid", "120.055") +
		line("Last update", "2030-01-08T15:30:00Z") +
		quoteNote + "\n"
	if out != want {
		t.Errorf("output = %q\nwant     %q", out, want)
	}
	for _, s := range []string{"(bid + ask) / 2", "lastPrice equals mid", "earlier session"} {
		if !strings.Contains(quoteNote, s) {
			t.Errorf("note missing %q", s)
		}
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want empty", errOut)
	}
}

func TestQuoteMissingFields(t *testing.T) {
	// Sample data: a quote with no ask and no update time.
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/stockquote/AAPL": respond(200, `{"ticker": "AAPL", "bid": 120, "ask": null, "mid": null}`),
	})
	code, out, errOut := runCLI(f, testKey, "quote", "AAPL")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	for _, want := range []string{line("Bid", "120.00"), line("Ask", "n/a"), line("Mid", "n/a"), line("Last update", "n/a")} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestQuoteJSONAsReturned(t *testing.T) {
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/stockquote/AAPL": respond(200, quoteBody),
	})
	code, out, errOut := runCLI(f, testKey, "quote", "--json", "AAPL")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	var got, sent map[string]interface{}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if err := json.Unmarshal([]byte(quoteBody), &sent); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(sent) {
		t.Errorf("JSON has %d fields, the API sent %d:\n%s", len(got), len(sent), out)
	}
	for k, v := range sent {
		gb, _ := json.Marshal(got[k])
		sb, _ := json.Marshal(v)
		if string(gb) != string(sb) {
			t.Errorf("%s = %s, want %s as returned", k, gb, sb)
		}
	}
	if !strings.Contains(out, "\n  \"endpoint_version\": \"2030.01.01\"") {
		t.Errorf("output is not indented JSON with endpoint_version:\n%s", out)
	}
	if len(f.calls()) != 1 {
		t.Errorf("requests = %d, want 1", len(f.calls()))
	}
}

func TestQuotePrice(t *testing.T) {
	for in, want := range map[float64]string{100: "100.00", 100.5: "100.50", 120.055: "120.055", 1.23456: "1.2346", 0: "0.00"} {
		v := in
		if got := quotePrice(&v); got != want {
			t.Errorf("quotePrice(%v) = %q, want %q", in, got, want)
		}
	}
	if got := quotePrice(nil); got != "n/a" {
		t.Errorf("quotePrice(nil) = %q", got)
	}
}

// ── expirations ──────────────────────────────────────────────────────────────

// Sample data: 2030 dates listed out of order, with a same-day expiry
// (2030-01-08) and an entry that is not a date.
const expirationsBody = `{
  "symbol": "AAPL",
  "expirations": [
    {"expiration": "2030-01-18", "strikes": [110.0, 115.0, 120.0, 125.0]},
    {"expiration": "2030-01-08", "strikes": [115.0, 120.0]},
    {"expiration": "not-a-date", "strikes": [120.0]},
    {"expiration": "2030-02-15", "strikes": [100.0, 110.0, 120.0, 130.0, 140.0]},
    {"expiration": "2030-01-11", "strikes": [115.0, 120.0, 125.0]}
  ],
  "expiration_count": 5,
  "total_contracts": 15
}`

// 10:00 in New York on 2030-01-08.
var expirationsClock = time.Date(2030, 1, 8, 15, 0, 0, 0, time.UTC)

// expirationTableRows returns the "date strikes" rows of the expirations table.
func expirationTableRows(out string) []string {
	var rows []string
	for _, l := range strings.Split(out, "\n") {
		fields := strings.Fields(l)
		if len(fields) != 2 {
			continue
		}
		if _, err := time.Parse("2006-01-02", fields[0]); err == nil {
			rows = append(rows, fields[0]+"="+fields[1])
		}
	}
	return rows
}

func TestExpirationsTextSortedAndSkipsToday(t *testing.T) {
	fixClock(t, expirationsClock)
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/options/AAPL": respond(200, expirationsBody),
	})
	code, out, errOut := runCLI(f, testKey, "expirations", "aapl")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Path != "/v1/options/AAPL" || len(calls[0].Query) != 0 || calls[0].Key != testKey {
		t.Fatalf("requests = %+v, want one GET /v1/options/AAPL", calls)
	}
	for _, want := range []string{
		"Option expirations for AAPL\n",
		line("Next expiration", "2030-01-11 (first after 2030-01-08, New York date)"),
		line("Expirations", "4"),
		"Expirations (4 of 4, earliest first)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	got := strings.Join(expirationTableRows(out), ",")
	if want := "2030-01-08=2,2030-01-11=3,2030-01-18=4,2030-02-15=5"; got != want {
		t.Errorf("rows = %s, want %s:\n%s", got, want, out)
	}
	if strings.Contains(out, "--all") {
		t.Errorf("the --all hint is shown when every expiration is listed:\n%s", out)
	}
}

func TestExpirationsNextUsesNewYorkDate(t *testing.T) {
	// 21:30 in New York on 2030-01-10 is already 2030-01-11 in UTC; the New
	// York date decides, so 2030-01-11 is still next.
	fixClock(t, time.Date(2030, 1, 11, 2, 30, 0, 0, time.UTC))
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/options/AAPL": respond(200, expirationsBody),
	})
	code, out, errOut := runCLI(f, testKey, "expirations", "AAPL", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if got["next_expiration"] != "2030-01-11" {
		t.Errorf("next_expiration = %v, want 2030-01-11", got["next_expiration"])
	}
}

func TestExpirationsJSONShape(t *testing.T) {
	fixClock(t, expirationsClock)
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/options/AAPL": respond(200, expirationsBody),
	})
	code, out, errOut := runCLI(f, testKey, "expirations", "AAPL", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(got) != 4 {
		t.Errorf("JSON keys = %v, want symbol, next_expiration, expirations, expiration_count", got)
	}
	if got["symbol"] != "AAPL" || got["next_expiration"] != "2030-01-11" || got["expiration_count"] != 4.0 {
		t.Errorf("JSON = %v", got)
	}
	rows, ok := got["expirations"].([]interface{})
	if !ok || len(rows) != 4 {
		t.Fatalf("expirations = %v", got["expirations"])
	}
	var pairs []string
	for _, r := range rows {
		m, ok := r.(map[string]interface{})
		if !ok || len(m) != 2 {
			t.Fatalf("row = %v, want expiration and strike_count", r)
		}
		pairs = append(pairs, fmt.Sprintf("%v=%v", m["expiration"], m["strike_count"]))
	}
	if g, want := strings.Join(pairs, ","), "2030-01-08=2,2030-01-11=3,2030-01-18=4,2030-02-15=5"; g != want {
		t.Errorf("expirations = %s, want %s (ascending)", g, want)
	}
	if !strings.Contains(out, "\n  \"next_expiration\": \"2030-01-11\"") {
		t.Errorf("output is not indented JSON:\n%s", out)
	}
}

func TestExpirationsEmptyListNullNext(t *testing.T) {
	fixClock(t, expirationsClock)
	// Sample data: no listed expirations, then only a same-day one.
	for _, body := range []string{
		`{"symbol": "AAPL", "expirations": [], "expiration_count": 0, "total_contracts": 0}`,
		`{"symbol": "AAPL", "expirations": [{"expiration": "2030-01-08", "strikes": [120.0]}], "expiration_count": 1, "total_contracts": 1}`,
	} {
		f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
			"/v1/options/AAPL": respond(200, body),
		})
		code, out, errOut := runCLI(f, testKey, "expirations", "AAPL", "--json")
		if code != exitOK {
			t.Fatalf("%s: exit = %d, stderr = %q", body, code, errOut)
		}
		if !strings.Contains(out, "\"next_expiration\": null") {
			t.Errorf("%s: next_expiration is not null:\n%s", body, out)
		}
		var got map[string]interface{}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, out)
		}
		if _, ok := got["expirations"].([]interface{}); !ok {
			t.Errorf("%s: expirations = %v, want a list", body, got["expirations"])
		}

		code, out, errOut = runCLI(f, testKey, "expirations", "AAPL")
		if code != exitOK || !strings.Contains(out, line("Next expiration", "none after 2030-01-08 (New York date)")) {
			t.Errorf("%s: exit = %d, stderr = %q, out:\n%s", body, code, errOut, out)
		}
	}
	// The empty list prints no table.
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/options/AAPL": respond(200, `{"symbol": "AAPL", "expirations": []}`),
	})
	_, out, _ := runCLI(f, testKey, "expirations", "AAPL")
	if strings.Contains(out, "earliest first") || !strings.Contains(out, line("Expirations", "0")) {
		t.Errorf("empty list output:\n%s", out)
	}
}

func TestExpirationsAll(t *testing.T) {
	fixClock(t, expirationsClock)
	// Sample data: 12 weekly expiries in 2030, listed latest first.
	var exps []string
	for i := 12; i >= 1; i-- {
		d := time.Date(2030, 1, 4, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 7*i).Format("2006-01-02")
		exps = append(exps, fmt.Sprintf(`{"expiration": %q, "strikes": [100.0, 110.0]}`, d))
	}
	body := `{"symbol": "AAPL", "expirations": [` + strings.Join(exps, ",") + `]}`
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/v1/options/AAPL": respond(200, body),
	})
	code, out, errOut := runCLI(f, testKey, "expirations", "AAPL")
	if code != exitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errOut)
	}
	rows := expirationTableRows(out)
	if len(rows) != 10 || rows[0] != "2030-01-11=2" || rows[9] != "2030-03-15=2" {
		t.Errorf("default rows = %v, want the first 10 earliest first:\n%s", rows, out)
	}
	if !strings.Contains(out, "Expirations (10 of 12, earliest first)") || !strings.Contains(out, "--all lists every expiration.") {
		t.Errorf("output:\n%s", out)
	}

	code, out, errOut = runCLI(f, testKey, "expirations", "--all", "AAPL")
	if code != exitOK {
		t.Fatalf("--all: exit = %d, stderr = %q", code, errOut)
	}
	rows = expirationTableRows(out)
	if len(rows) != 12 || rows[11] != "2030-03-29=2" || strings.Contains(out, "--all lists") {
		t.Errorf("--all rows = %v:\n%s", rows, out)
	}
	if !strings.Contains(out, "Expirations (12 of 12, earliest first)") {
		t.Errorf("--all output:\n%s", out)
	}

	// --json always lists every expiration.
	_, out, _ = runCLI(f, testKey, "expirations", "AAPL", "--json")
	var got expirationsView
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Expirations) != 12 || got.ExpirationCount != 12 {
		t.Errorf("--json = %+v, %v", got, err)
	}
}

// ── quote and expirations: usage, key and errors ─────────────────────────────

func quoteExpirationRoutes(status int, body string) map[string]func(http.ResponseWriter, *http.Request) {
	return map[string]func(http.ResponseWriter, *http.Request){
		"/stockquote/AAPL": respond(status, body),
		"/v1/options/AAPL": respond(status, body),
	}
}

func TestQuoteExpirationsBadUsageExits2(t *testing.T) {
	f := newFakeAPI(t, quoteExpirationRoutes(200, quoteBody))
	for _, args := range [][]string{
		{"quote"},
		{"quote", ""},
		{"quote", "AA PL"},
		{"quote", "AAPL/../account"},
		{"quote", "AAPL?x=1"},
		{"quote", "AAPL#1"},
		{"quote", ".."},
		{"expirations", "."},
		{"quote", "AAPL", "MSFT"},
		{"quote", "AAPL", "--all"},
		{"quote", "AAPL", "--expiration", "2030-01-11"},
		{"expirations"},
		{"expirations", " "},
		{"expirations", "AAPL/x"},
		{"expirations", "AAPL", "MSFT"},
		{"expirations", "AAPL", "--top", "3"},
		{"expirations", "AAPL", "--all=maybe"},
	} {
		code, out, errOut := runCLI(f, testKey, args...)
		if code != exitUsage || out != "" || errOut == "" {
			t.Errorf("%q: exit = %d, stdout = %q, stderr = %q", args, code, out, errOut)
		}
		if strings.Contains(errOut, testKey) {
			t.Errorf("%q: stderr contains the key", args)
		}
	}
	// A missing key is a usage error too, also before any request.
	for _, args := range [][]string{{"quote", "AAPL"}, {"expirations", "AAPL"}} {
		code, out, errOut := runCLI(f, "", args...)
		if code != exitUsage || out != "" || !strings.Contains(errOut, "FLASHALPHA_API_KEY is not set") {
			t.Errorf("%v without a key: exit = %d, stdout = %q, stderr = %q", args, code, out, errOut)
		}
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestQuoteExpirationsUnauthorizedMasksKey(t *testing.T) {
	body := `{"title": "Unauthorized", "status": 401, "detail": "Invalid API key ` + testKey + `."}`
	f := newFakeAPI(t, quoteExpirationRoutes(401, body))
	for _, args := range [][]string{
		{"quote", "AAPL"}, {"quote", "AAPL", "--json"},
		{"expirations", "AAPL"}, {"expirations", "AAPL", "--json"},
	} {
		code, out, errOut := runCLI(f, testKey, args...)
		if code != exitAPI || out != "" {
			t.Errorf("%v: exit = %d, stdout = %q", args, code, out)
		}
		if strings.Contains(errOut, testKey) {
			t.Errorf("%v: stderr contains the key: %q", args, errOut)
		}
		if !strings.Contains(errOut, "HTTP 401") || !strings.Contains(errOut, "Invalid API key ***.") {
			t.Errorf("%v: stderr = %q", args, errOut)
		}
	}
}

func TestQuoteExpirations403NamesPlan(t *testing.T) {
	// The API names the plan and a try_instead.
	body := `{"status": "ERROR", "error": "tier_restricted",
	  "message": "ETF symbols require the Basic plan or higher.",
	  "current_plan": "Free", "required_plan": "Basic", "try_instead": "/v1/options/AAPL"}`
	for _, cmd := range []string{"quote", "expirations"} {
		f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
			"/stockquote/SPY": respond(403, body),
			"/v1/options/SPY": respond(403, body),
		})
		code, out, errOut := runCLI(f, testKey, cmd, "SPY")
		if code != exitAPI || out != "" {
			t.Fatalf("%s: exit = %d, stdout = %q", cmd, code, out)
		}
		for _, want := range []string{"HTTP 403", "current plan:  Free", "required plan: Basic\n", "try instead:   /v1/options/AAPL"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("%s: stderr missing %q:\n%s", cmd, want, errOut)
			}
		}
	}

	// Without required_plan and try_instead, the command names the plans by symbol kind.
	bare := `{"error": "tier_restricted", "message": "Upgrade required.", "current_plan": "Free"}`
	for _, c := range []struct{ cmd, sym, path, want string }{
		{"quote", "QQQ", "/stockquote/QQQ", "required plan: " + symbolPlans},
		{"expirations", "QQQ", "/v1/options/QQQ", "required plan: " + symbolPlans},
		{"quote", "ES=F", "/stockquote/ES=F", "required plan: Growth\n"},
		{"expirations", "ES=F", "/v1/options/ES=F", "required plan: Growth\n"},
	} {
		f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){c.path: respond(403, bare)})
		code, _, errOut := runCLI(f, testKey, c.cmd, c.sym, "--json")
		if code != exitAPI || !strings.Contains(errOut, c.want) || strings.Contains(errOut, "try instead") {
			t.Errorf("%s %s: exit = %d, stderr = %q", c.cmd, c.sym, code, errOut)
		}
	}
}

func TestQuoteExpirationsEmptyResponseExits1(t *testing.T) {
	fixClock(t, expirationsClock)
	for _, body := range []string{"", "{}", "not json"} {
		f := newFakeAPI(t, quoteExpirationRoutes(200, body))
		for _, args := range [][]string{
			{"quote", "AAPL"}, {"quote", "AAPL", "--json"},
			{"expirations", "AAPL"}, {"expirations", "AAPL", "--json"},
		} {
			code, out, errOut := runCLI(f, testKey, args...)
			if code != exitAPI || out != "" || !strings.Contains(errOut, "empty or invalid response") {
				t.Errorf("body %q %v: exit = %d, stdout = %q, stderr = %q", body, args, code, out, errOut)
			}
		}
	}
}

func TestQuoteExpirationsOtherErrorsExit1(t *testing.T) {
	echo := `{"status": "ERROR", "message": "No options data for key ` + testKey + `."}`
	for _, status := range []int{404, 429, 500} {
		f := newFakeAPI(t, quoteExpirationRoutes(status, echo))
		for _, args := range [][]string{{"quote", "AAPL"}, {"expirations", "AAPL", "--json"}} {
			code, out, errOut := runCLI(f, testKey, args...)
			if code != exitAPI || out != "" || strings.Contains(errOut, testKey) || !strings.Contains(errOut, fmt.Sprintf("HTTP %d", status)) {
				t.Errorf("%d %v: exit = %d, stdout = %q, stderr = %q", status, args, code, out, errOut)
			}
		}
	}
}

// TestReadmeQuoteExpirationsSamples checks that the README's Sample data
// blocks for quote and expirations are what the CLI prints for the same
// Sample data.
func TestReadmeQuoteExpirationsSamples(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := strings.ReplaceAll(string(b), "\r\n", "\n")

	fixClock(t, expirationsClock)
	f := newFakeAPI(t, map[string]func(http.ResponseWriter, *http.Request){
		"/stockquote/AAPL": respond(200, quoteBody),
		"/v1/options/AAPL": respond(200, expirationsBody),
	})
	_, quoteOut, _ := runCLI(f, testKey, "quote", "AAPL")
	_, expOut, _ := runCLI(f, testKey, "expirations", "AAPL")
	block := "```text\n$ flashalpha quote AAPL\n" + quoteOut + "\n$ flashalpha expirations AAPL\n" + expOut + "```\n"
	if !strings.Contains(readme, block) {
		t.Errorf("README does not contain the CLI's output:\n%s", block)
	}

	_, jsonOut, _ := runCLI(f, testKey, "expirations", "AAPL", "--json")
	start := strings.Index(readme, "```json\n{\n  \"symbol\": \"AAPL\",\n  \"next_expiration\"")
	if start < 0 {
		t.Fatal("README has no expirations --json sample")
	}
	body := readme[start+len("```json\n"):]
	body = body[:strings.Index(body, "```")]
	var inReadme, printed interface{}
	if err := json.Unmarshal([]byte(body), &inReadme); err != nil {
		t.Fatalf("README JSON sample: %v", err)
	}
	if err := json.Unmarshal([]byte(jsonOut), &printed); err != nil {
		t.Fatal(err)
	}
	rb, _ := json.Marshal(inReadme)
	pb, _ := json.Marshal(printed)
	if string(rb) != string(pb) {
		t.Errorf("README JSON sample = %s\nCLI prints          %s", rb, pb)
	}
}

func TestQuoteExpirationsHelp(t *testing.T) {
	f := newFakeAPI(t, nil)
	for cmd, want := range map[string]string{
		"quote":       "usage: flashalpha quote SYMBOL [--json]",
		"expirations": "usage: flashalpha expirations SYMBOL [--all] [--json]",
	} {
		code, out, _ := runCLI(f, "", cmd, "-h")
		if code != exitOK || !strings.Contains(out, want) {
			t.Errorf("%s -h: exit = %d, out = %q", cmd, code, out)
		}
	}
	_, out, _ := runCLI(f, "", "help")
	for _, want := range []string{"flashalpha quote SYMBOL [--json]", "flashalpha expirations SYMBOL [--all] [--json]", "quote    Stock quote", "expirations\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("help missing %q", want)
		}
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}
