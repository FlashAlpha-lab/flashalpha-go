package ai_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/FlashAlpha-lab/flashalpha-go/ai"
)

// ExampleToolSchemas lists the Free-plan tools in the Anthropic shape. It
// makes no request and needs no API key.
func ExampleToolSchemas() {
	tools, err := ai.ToolSchemas(ai.FormatAnthropic, ai.TierFree)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(tools), "tools")
	for _, tool := range tools {
		fmt.Println(tool["name"])
	}
	// Output:
	// 6 tools
	// flashalpha_key_levels
	// flashalpha_option_expirations
	// flashalpha_gex
	// flashalpha_stock_quote
	// flashalpha_bsm_greeks
	// flashalpha_implied_volatility
}

// The two functions below are the README's agent-loop snippet, as written
// there, so that it compiles.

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

// TestReadmeAgentLoopSnippet runs the README snippet against a local server
// with Sample data (synthetic values).
func TestReadmeAgentLoopSnippet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/stockquote/AAPL" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ticker":"AAPL","bid":249.9,"ask":250.1,"mid":250.0}`))
	}))
	defer srv.Close()
	runner, err := ai.NewRunner("sample-key", ai.TierFree, ai.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(freeTools()); n != 6 {
		t.Errorf("freeTools() = %d tools, want 6", n)
	}
	var got map[string]any
	if err := json.Unmarshal(toolResult(context.Background(), runner, "flashalpha_stock_quote", []byte(`{"symbol":"AAPL"}`)), &got); err != nil {
		t.Fatal(err)
	}
	if got["mid"] != 250.0 {
		t.Errorf("tool result = %v", got)
	}
}
