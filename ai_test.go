package alterx

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/projectdiscovery/utils/llm"
	"github.com/stretchr/testify/require"
)

func TestParseAIWords(t *testing.T) {
	words, err := parseAIWords("```json\n[\"Staging\", \"api\", \"api\", \"bad word\", \"-x\", \"eu-west\", \"too.many\"]\n```", 10)
	require.NoError(t, err)
	require.Equal(t, []string{"staging", "api", "eu-west"}, words)

	words, err = parseAIWords(`{"words":["vpn","sso"]}`, 10)
	require.NoError(t, err)
	require.Equal(t, []string{"vpn", "sso"}, words)

	words, err = parseAIWords(`["a","b","c"]`, 2)
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b"}, words)

	_, err = parseAIWords("no idea", 10)
	require.Error(t, err)
}

func TestAIWordsAreAddedToWordPayload(t *testing.T) {
	var prompt string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.True(t, strings.HasSuffix(r.URL.Path, "/chat/completions"))
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		require.NoError(t, json.Unmarshal(raw, &body))
		prompt = body.Messages[len(body.Messages)-1].Content
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"words\":[\"grafana\",\"dev\"]}"}}]}`))
	}))
	defer server.Close()

	m, err := New(&Options{
		Domains:  []string{"api.scanme.sh", "dev.scanme.sh"},
		Patterns: []string{"{{word}}.{{suffix}}"},
		Payloads: map[string][]string{"word": {"dev"}},
		AI:       &AIOptions{Config: llm.Config{BaseURL: server.URL, Model: "test"}},
	})
	require.NoError(t, err)
	require.Contains(t, prompt, "api.scanme.sh")
	require.ElementsMatch(t, []string{"dev", "grafana"}, m.Options.Payloads["word"])
}

func TestAIRejectsDiscoverMode(t *testing.T) {
	_, err := New(&Options{
		Domains: []string{"api.scanme.sh"},
		Mode:    "discover",
		AI:      &AIOptions{Config: llm.Config{Provider: "ollama", Model: "test"}},
	})
	require.ErrorContains(t, err, "ai words need the word payload")
}
