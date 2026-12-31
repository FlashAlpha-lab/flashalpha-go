package flashalpha_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	flashalpha "github.com/FlashAlpha-lab/flashalpha-go"
)

// Error bodies below are Sample data: synthetic, not real API responses.

const redactKey = "fa-redact-key-7c21"

func errorServer(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestHandleMasksKeyInAPIError(t *testing.T) {
	body := `{"detail": "Invalid API key ` + redactKey + `.",
	  "echo": {"key": "` + redactKey + `", "nested": ["x-` + redactKey + `-y", 7]},
	  "status": 401}`
	client := flashalpha.NewClientWithURL(redactKey, errorServer(t, 401, body))

	_, err := client.ExposureLevels(context.Background(), "AAPL")
	var auth *flashalpha.AuthenticationError
	if !errors.As(err, &auth) {
		t.Fatalf("err = %T %v, want *AuthenticationError", err, err)
	}
	if auth.Message != "Invalid API key ***." {
		t.Errorf("Message = %q", auth.Message)
	}
	if strings.Contains(err.Error(), redactKey) {
		t.Errorf("Error() contains the key: %q", err.Error())
	}
	echo := auth.Response["echo"].(map[string]interface{})
	if echo["key"] != "***" {
		t.Errorf("Response.echo.key = %v", echo["key"])
	}
	nested := echo["nested"].([]interface{})
	if nested[0] != "x-***-y" || nested[1] != 7.0 {
		t.Errorf("Response.echo.nested = %v", nested)
	}
	if auth.Response["status"] != 401.0 {
		t.Errorf("non-string values must be kept: status = %v", auth.Response["status"])
	}
}

func TestHandleMasksKeyInTierAndRawErrors(t *testing.T) {
	body := `{"error": "tier_restricted", "message": "key ` + redactKey + ` is on Free",
	  "current_plan": "Free", "required_plan": "Basic", "try_instead": "/v1/exposure/levels/AAPL"}`
	client := flashalpha.NewClientWithURL(redactKey, errorServer(t, 403, body))
	_, err := client.ExposureLevels(context.Background(), "SPY")
	var tier *flashalpha.TierRestrictedError
	if !errors.As(err, &tier) {
		t.Fatalf("err = %T, want *TierRestrictedError", err)
	}
	if tier.Message != "key *** is on Free" || tier.RequiredPlan != "Basic" || tier.CurrentPlan != "Free" {
		t.Errorf("tier error = %+v", tier)
	}
	if tier.Response["try_instead"] != "/v1/exposure/levels/AAPL" {
		t.Errorf("try_instead = %v", tier.Response["try_instead"])
	}

	// A body that is not JSON becomes the message, and is masked too.
	client = flashalpha.NewClientWithURL(redactKey, errorServer(t, 502, "bad gateway for "+redactKey))
	_, err = client.ExposureLevels(context.Background(), "AAPL")
	if err == nil || strings.Contains(err.Error(), redactKey) || !strings.Contains(err.Error(), "bad gateway for ***") {
		t.Errorf("err = %v", err)
	}
}

func TestRedirectToOtherHostDropsKey(t *testing.T) {
	var gotKey []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = append(gotKey, r.Header.Get("X-Api-Key"))
		_, _ = w.Write([]byte(`{"symbol": "AAPL"}`))
	}))
	t.Cleanup(other.Close)
	var sameHostKey string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/exposure/levels/AAPL":
			http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
		case "/v1/exposure/levels/MSFT":
			http.Redirect(w, r, "/moved/MSFT", http.StatusFound)
		default:
			sameHostKey = r.Header.Get("X-Api-Key")
			_, _ = w.Write([]byte(`{"symbol": "MSFT"}`))
		}
	}))
	t.Cleanup(origin.Close)
	client := flashalpha.NewClientWithURL(redactKey, origin.URL)

	if _, err := client.ExposureLevels(context.Background(), "AAPL"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(gotKey) != 1 || gotKey[0] != "" {
		t.Errorf("the other host got X-Api-Key %q, want none", gotKey)
	}

	if _, err := client.ExposureLevels(context.Background(), "MSFT"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if sameHostKey != redactKey {
		t.Errorf("same-host redirect X-Api-Key = %q, want the key", sameHostKey)
	}
}

func TestHandleWithoutKeyKeepsMessage(t *testing.T) {
	client := flashalpha.NewClientWithURL("", errorServer(t, 401, `{"detail": "Missing API key."}`))
	_, err := client.ExposureLevels(context.Background(), "AAPL")
	var auth *flashalpha.AuthenticationError
	if !errors.As(err, &auth) || auth.Message != "Missing API key." {
		t.Errorf("err = %v", err)
	}
}

func TestHandleMasksKeyInPropertyNames(t *testing.T) {
	body := `{"message": "bad key", "` + redactKey + `": {"inner-` + redactKey + `": 1}}`
	client := flashalpha.NewClientWithURL(redactKey, errorServer(t, 401, body))
	_, err := client.ExposureLevels(context.Background(), "AAPL")
	var auth *flashalpha.AuthenticationError
	if !errors.As(err, &auth) {
		t.Fatalf("err = %T, want *AuthenticationError", err)
	}
	if dump := fmt.Sprintf("%v", auth.Response); strings.Contains(dump, redactKey) {
		t.Errorf("Response keeps the key in a property name: %s", dump)
	}
	inner, ok := auth.Response["***"].(map[string]interface{})
	if !ok || inner["inner-***"] != 1.0 {
		t.Errorf("Response = %v", auth.Response)
	}
}

func TestHandleMasksTrimmedKey(t *testing.T) {
	// The server sees the key without surrounding spaces and may echo it so.
	client := flashalpha.NewClientWithURL("  "+redactKey+"\t", errorServer(t, 401, `{"detail": "Invalid API key `+redactKey+`."}`))
	_, err := client.ExposureLevels(context.Background(), "AAPL")
	if err == nil || strings.Contains(err.Error(), redactKey) || !strings.Contains(err.Error(), "Invalid API key ***.") {
		t.Errorf("err = %v", err)
	}
}

func TestRedirectBackToOriginKeepsKeyDropped(t *testing.T) {
	var originKeys []string
	var originURL string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The other host sends the client back to the original host.
		http.Redirect(w, r, originURL+"/back", http.StatusFound)
	}))
	t.Cleanup(other.Close)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originKeys = append(originKeys, r.Header.Get("X-Api-Key"))
		if r.URL.Path == "/back" {
			_, _ = w.Write([]byte(`{"symbol": "AAPL"}`))
			return
		}
		http.Redirect(w, r, other.URL+"/away", http.StatusFound)
	}))
	t.Cleanup(origin.Close)
	originURL = origin.URL

	client := flashalpha.NewClientWithURL(redactKey, origin.URL)
	if _, err := client.ExposureLevels(context.Background(), "AAPL"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(originKeys) != 2 || originKeys[0] != redactKey || originKeys[1] != "" {
		t.Errorf("origin X-Api-Key per request = %q, want the key then none", originKeys)
	}
}

func TestClientFormattingHidesKey(t *testing.T) {
	client := flashalpha.NewClientWithURL(redactKey, "https://example.invalid")
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		for _, v := range []interface{}{client, *client} {
			if got := fmt.Sprintf(verb, v); strings.Contains(got, redactKey) {
				t.Errorf("%s of %T contains the key: %s", verb, v, got)
			}
		}
	}
}
