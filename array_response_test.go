package flashalpha

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The API returns a bare JSON array from /optionquote/{ticker} when fewer than
// all three filters are set. An array has nowhere to carry the envelope, so the
// API sends it in headers. These tests run against a local stub server only.

const arrayDataAsOfHeader = `{"node":"api-1","equity_feed":"2026-08-25T18:48:58.204Z",` +
	`"equity_options_feed":"2026-08-25T18:48:57.900Z","index_feed":null,` +
	`"index_options_feed":null,"futures_feed":null,"futures_options_feed":null,` +
	`"flow_feed":null,"oi_feed":"2026-08-24T20:00:00.000Z","macro_feed":null,` +
	`"live_oi_feed":null,"futures_live_oi_feed":null}`

const twoQuotes = `[{"type":"C","expiry":"2026-03-20","strike":590,"bid":15.25,"ask":15.35},` +
	`{"type":"P","expiry":"2026-03-20","strike":595,"bid":4.1,"ask":4.2}]`

type stubResponse struct {
	status  int
	headers map[string]string
	body    string
}

// stubServer serves one fixed response and records the last request URL.
func stubServer(t *testing.T, r stubResponse) (*Client, *url.URL) {
	t.Helper()
	seen := &url.URL{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		*seen = *req.URL
		for k, v := range r.headers {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/json")
		status := r.status
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(r.body))
	}))
	t.Cleanup(srv.Close)
	return NewClientWithURL("test-key", srv.URL), seen
}

func arrayWithHeaders() stubResponse {
	return stubResponse{
		headers: map[string]string{
			"X-Endpoint-Version": "2026.08.25",
			"X-Data-As-Of":       arrayDataAsOfHeader,
		},
		body: twoQuotes,
	}
}

// Regression: the array used to go through map[string]interface{}, which dropped
// it and returned one zero-valued quote. Fewer than 2 rows means that path is back.
func TestOptionQuoteTypedReturnsEveryRowOfAnArray(t *testing.T) {
	client, seen := stubServer(t, arrayWithHeaders())

	quotes, err := client.OptionQuoteTyped(context.Background(), "SPY", WithOptionExpiry("2026-03-20"))
	if err != nil {
		t.Fatalf("OptionQuoteTyped: %v", err)
	}
	if len(quotes) != 2 {
		t.Fatalf("got %d quotes, want 2 (1 means the array was dropped)", len(quotes))
	}
	if quotes[0].Strike == nil || *quotes[0].Strike != 590 {
		t.Errorf("quotes[0].Strike = %v, want 590", quotes[0].Strike)
	}
	if quotes[1].Strike == nil || *quotes[1].Strike != 595 {
		t.Errorf("quotes[1].Strike = %v, want 595", quotes[1].Strike)
	}
	if seen.Path != "/optionquote/SPY" {
		t.Errorf("path = %q, want /optionquote/SPY", seen.Path)
	}
	if got := seen.Query().Get("expiry"); got != "2026-03-20" {
		t.Errorf("expiry = %q, want 2026-03-20", got)
	}
}

func TestOptionQuoteWithMetadataReadsTheEnvelopeFromHeaders(t *testing.T) {
	client, _ := stubServer(t, arrayWithHeaders())

	quotes, env, err := client.OptionQuoteWithMetadata(context.Background(), "SPY")
	if err != nil {
		t.Fatalf("OptionQuoteWithMetadata: %v", err)
	}
	if len(quotes) != 2 {
		t.Fatalf("got %d quotes, want 2", len(quotes))
	}
	if env.EndpointVersion != "2026.08.25" {
		t.Errorf("EndpointVersion = %q, want 2026.08.25", env.EndpointVersion)
	}
	if env.DataAsOf == nil {
		t.Fatal("DataAsOf is nil; the X-Data-As-Of header was not parsed")
	}
	if env.DataAsOf.Node != "api-1" {
		t.Errorf("Node = %q, want api-1", env.DataAsOf.Node)
	}
	if got := deref(env.DataAsOf.EquityOptionsFeed); got != "2026-08-25T18:48:57.900Z" {
		t.Errorf("EquityOptionsFeed = %q", got)
	}
	if got := deref(env.DataAsOf.OiFeed); got != "2026-08-24T20:00:00.000Z" {
		t.Errorf("OiFeed = %q", got)
	}
	if env.DataAsOf.IndexFeed != nil {
		t.Errorf("IndexFeed = %q, want nil for a feed the node has not seen", *env.DataAsOf.IndexFeed)
	}
}

// Provenance describes the response. A bad or missing header must not turn good
// rows into an error.
func TestOptionQuoteWithMetadataToleratesABadOrMissingHeader(t *testing.T) {
	cases := []struct {
		name        string
		headers     map[string]string
		wantVersion string
	}{
		{"malformed", map[string]string{"X-Endpoint-Version": "2026.08.25", "X-Data-As-Of": "not json"}, "2026.08.25"},
		{"absent", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := stubServer(t, stubResponse{headers: tc.headers, body: twoQuotes})

			quotes, env, err := client.OptionQuoteWithMetadata(context.Background(), "SPY")
			if err != nil {
				t.Fatalf("the call should not fail: %v", err)
			}
			if len(quotes) != 2 {
				t.Errorf("got %d quotes, want 2", len(quotes))
			}
			if env.DataAsOf != nil {
				t.Errorf("DataAsOf = %+v, want nil", env.DataAsOf)
			}
			if env.EndpointVersion != tc.wantVersion {
				t.Errorf("EndpointVersion = %q, want %q", env.EndpointVersion, tc.wantVersion)
			}
		})
	}
}

// An empty chain is an empty slice, not an error and not one zero-valued quote.
func TestOptionQuoteTypedEmptyArrayIsEmpty(t *testing.T) {
	client, _ := stubServer(t, stubResponse{body: `[]`})

	quotes, err := client.OptionQuoteTyped(context.Background(), "SPY")
	if err != nil {
		t.Fatalf("OptionQuoteTyped: %v", err)
	}
	if len(quotes) != 0 {
		t.Errorf("got %d quotes, want 0", len(quotes))
	}
}

// A null or empty body has no rows to return. It must fail rather than come back
// as one zero-valued quote.
func TestOptionQuoteTypedNullOrEmptyBodyFails(t *testing.T) {
	for _, body := range []string{`null`, ``} {
		client, _ := stubServer(t, stubResponse{body: body})

		quotes, err := client.OptionQuoteTyped(context.Background(), "SPY")
		if err == nil {
			t.Errorf("body %q: got %d quotes and no error, want an error", body, len(quotes))
		}
	}
}

// With all three filters the API returns one object and puts the envelope in the
// body, as it does for every object response, and sends no envelope headers.
func TestOptionQuoteWithMetadataSingleObjectReadsTheEnvelopeFromTheBody(t *testing.T) {
	client, seen := stubServer(t, stubResponse{body: `{"underlying":"SPY","type":"C","expiry":"2026-03-20",` +
		`"strike":590,"bid":15.25,"ask":15.35,"endpoint_version":"2026.08.25",` +
		`"data_as_of":{"node":"api-2","equity_options_feed":"2026-08-25T18:48:57.900Z"}}`})

	quotes, env, err := client.OptionQuoteWithMetadata(context.Background(), "SPY",
		WithOptionExpiry("2026-03-20"), WithStrike(590), WithOptionType("C"))
	if err != nil {
		t.Fatalf("OptionQuoteWithMetadata: %v", err)
	}
	if len(quotes) != 1 {
		t.Fatalf("got %d quotes, want 1", len(quotes))
	}
	if deref(quotes[0].Underlying) != "SPY" || quotes[0].Strike == nil || *quotes[0].Strike != 590 {
		t.Errorf("quote = %+v, want SPY 590", quotes[0])
	}
	if env.EndpointVersion != "2026.08.25" {
		t.Errorf("EndpointVersion = %q, want 2026.08.25", env.EndpointVersion)
	}
	if env.DataAsOf == nil || env.DataAsOf.Node != "api-2" {
		t.Errorf("DataAsOf = %+v, want node api-2 from the body", env.DataAsOf)
	}
	q := seen.Query()
	if q.Get("expiry") != "2026-03-20" || q.Get("strike") != "590" || q.Get("type") != "C" {
		t.Errorf("query = %q, want expiry, strike and type", seen.RawQuery)
	}
}

// The older wrapped shape keeps decoding as it did before.
func TestOptionQuoteTypedWrappedListStillDecodes(t *testing.T) {
	client, _ := stubServer(t, stubResponse{body: `{"quotes":` + twoQuotes + `}`})

	quotes, err := client.OptionQuoteTyped(context.Background(), "SPY")
	if err != nil {
		t.Fatalf("OptionQuoteTyped: %v", err)
	}
	if len(quotes) != 2 {
		t.Errorf("got %d quotes, want 2", len(quotes))
	}
}

// The untyped method returns map[string]interface{}, which cannot hold an array.
// It used to return an empty map and no error; it now returns ErrArrayResponse
// and names the methods that return the rows.
func TestOptionQuoteUntypedArrayReturnsAnError(t *testing.T) {
	client, _ := stubServer(t, arrayWithHeaders())

	got, err := client.OptionQuote(context.Background(), "SPY")
	if !errors.Is(err, ErrArrayResponse) {
		t.Fatalf("err = %v, want ErrArrayResponse", err)
	}
	if got != nil {
		t.Errorf("map = %v, want nil", got)
	}
	if !strings.Contains(err.Error(), "OptionQuoteTyped") || !strings.Contains(err.Error(), "OptionQuoteWithMetadata") {
		t.Errorf("error %q should name OptionQuoteTyped and OptionQuoteWithMetadata", err)
	}
}

// /historical/optionquote/{ticker} is relayed from the historical service, which
// also returns an array unless expiry, strike and type are all set.
func TestHistoricalOptionQuoteArray(t *testing.T) {
	client, seen := stubServer(t, arrayWithHeaders())
	ctx := context.Background()

	got, err := client.HistoricalOptionQuote(ctx, "SPY", "2026-03-05", WithHistExpiry("2026-03-20"))
	if !errors.Is(err, ErrArrayResponse) {
		t.Fatalf("HistoricalOptionQuote err = %v, want ErrArrayResponse", err)
	}
	if got != nil {
		t.Errorf("map = %v, want nil", got)
	}
	if !strings.Contains(err.Error(), "HistoricalOptionQuoteTyped") {
		t.Errorf("error %q should name HistoricalOptionQuoteTyped", err)
	}

	quotes, err := client.HistoricalOptionQuoteTyped(ctx, "SPY", "2026-03-05",
		WithHistExpiry("2026-03-20"), WithHistTime("15:30"))
	if err != nil {
		t.Fatalf("HistoricalOptionQuoteTyped: %v", err)
	}
	if len(quotes) != 2 {
		t.Fatalf("got %d quotes, want 2", len(quotes))
	}
	if seen.Path != "/historical/optionquote/SPY" {
		t.Errorf("path = %q, want /historical/optionquote/SPY", seen.Path)
	}
	q := seen.Query()
	if q.Get("date") != "2026-03-05" || q.Get("expiry") != "2026-03-20" || q.Get("time") != "15:30" {
		t.Errorf("query = %q, want date, expiry and time", seen.RawQuery)
	}
}

func TestHistoricalOptionQuoteTypedSingleObject(t *testing.T) {
	client, _ := stubServer(t, stubResponse{body: `{"type":"C","expiry":"2026-03-06","strike":680,"bid":3.42,"ask":3.44}`})

	quotes, err := client.HistoricalOptionQuoteTyped(context.Background(), "SPY", "2026-03-05",
		WithHistExpiry("2026-03-06"), WithHistStrike(680), WithHistType("C"))
	if err != nil {
		t.Fatalf("HistoricalOptionQuoteTyped: %v", err)
	}
	if len(quotes) != 1 || quotes[0].Strike == nil || *quotes[0].Strike != 680 {
		t.Errorf("quotes = %+v, want one quote at 680", quotes)
	}
}

// Object-bodied endpoints go through the same handleRaw and must decode exactly as
// before, including a body that is empty or not JSON.
func TestObjectBodiesDecodeAsBefore(t *testing.T) {
	cases := []struct {
		name string
		body string
		want map[string]interface{}
	}{
		{"object", `{"symbol":"SPY","net_gex":1234.5}`, map[string]interface{}{"symbol": "SPY", "net_gex": 1234.5}},
		{"empty", ``, map[string]interface{}{}},
		{"null", `null`, map[string]interface{}{}},
		{"not json", `ok`, map[string]interface{}{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := stubServer(t, stubResponse{body: tc.body})

			got, err := client.Gex(context.Background(), "SPY")
			if err != nil {
				t.Fatalf("Gex: %v", err)
			}
			if got == nil {
				t.Fatal("map is nil, want a non-nil map")
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}

// The typed accessors share handleRaw, so they return the same error types as the
// map-returning methods.
func TestOptionQuoteWithMetadataReturnsTypedErrors(t *testing.T) {
	client, _ := stubServer(t, stubResponse{
		status: http.StatusForbidden,
		body:   `{"error":"tier_restricted","message":"Requires Growth","current_plan":"Basic","required_plan":"Growth"}`,
	})

	_, _, err := client.OptionQuoteWithMetadata(context.Background(), "SPY")
	var tre *TierRestrictedError
	if !errors.As(err, &tre) {
		t.Fatalf("err = %v (%T), want *TierRestrictedError", err, err)
	}
	if tre.CurrentPlan != "Basic" || tre.RequiredPlan != "Growth" || tre.StatusCode != http.StatusForbidden {
		t.Errorf("error = %+v, want Basic/Growth/403", tre)
	}

	client, _ = stubServer(t, stubResponse{
		status:  http.StatusTooManyRequests,
		headers: map[string]string{"Retry-After": "30"},
		body:    `{"message":"slow down"}`,
	})
	_, err = client.HistoricalOptionQuoteTyped(context.Background(), "SPY", "2026-03-05")
	var rle *RateLimitError
	if !errors.As(err, &rle) || rle.RetryAfter != 30 {
		t.Errorf("err = %v, want *RateLimitError with RetryAfter 30", err)
	}
}

// Below the Alpha plan the API withholds svi_vol and sends svi_vol_gated as a
// string. A *bool field failed the whole decode on every such row.
func TestOptionQuoteTypedDecodesAGatedSviVol(t *testing.T) {
	client, _ := stubServer(t, stubResponse{body: `[{"type":"C","strike":590,"svi_vol":null,` +
		`"svi_vol_gated":"requires_alpha_tier"},{"type":"P","strike":595,"svi_vol":0.182,"svi_vol_gated":null}]`})

	quotes, err := client.OptionQuoteTyped(context.Background(), "SPY")
	if err != nil {
		t.Fatalf("OptionQuoteTyped: %v", err)
	}
	if len(quotes) != 2 {
		t.Fatalf("got %d quotes, want 2", len(quotes))
	}
	if got := deref(quotes[0].SviVolGated); got != "requires_alpha_tier" {
		t.Errorf("quotes[0].SviVolGated = %q, want requires_alpha_tier", got)
	}
	if quotes[0].SviVol != nil {
		t.Errorf("quotes[0].SviVol = %v, want nil", *quotes[0].SviVol)
	}
	if quotes[1].SviVolGated != nil {
		t.Errorf("quotes[1].SviVolGated = %q, want nil", *quotes[1].SviVolGated)
	}
	if quotes[1].SviVol == nil || *quotes[1].SviVol != 0.182 {
		t.Errorf("quotes[1].SviVol = %v, want 0.182", quotes[1].SviVol)
	}
}
