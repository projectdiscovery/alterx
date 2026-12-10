package alterx

import (
	"context"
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

// aiServer answers every completion with the words grafana and dev, and
// records the last prompt.
func aiServer(t *testing.T, prompt *string) *AIOptions {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.True(t, strings.HasSuffix(r.URL.Path, "/chat/completions"))
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		require.NoError(t, json.Unmarshal(raw, &body))
		*prompt = body.Messages[len(body.Messages)-1].Content
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"words\":[\"grafana\",\"dev\"]}"}}]}`))
	}))
	t.Cleanup(server.Close)
	return &AIOptions{Config: llm.Config{BaseURL: server.URL, Model: "test"}}
}

func TestAIWordsAreAddedToWordPayload(t *testing.T) {
	var prompt string
	m, err := New(&Options{
		Domains:  []string{"api.scanme.sh", "dev.scanme.sh"},
		Patterns: []string{"{{word}}.{{suffix}}"},
		Payloads: map[string][]string{"word": {"dev"}},
		AI:       aiServer(t, &prompt),
	})
	require.NoError(t, err)
	require.Contains(t, prompt, "api.scanme.sh")
	require.ElementsMatch(t, []string{"dev", "grafana"}, m.Options.Payloads["word"])
}

func TestAIWordsAreTriedAsLabels(t *testing.T) {
	var prompt string
	m, err := New(&Options{Domains: []string{"api.scanme.sh"}, AI: aiServer(t, &prompt)})
	require.NoError(t, err)
	require.Equal(t, []string{"grafana", "dev"}, m.labels[:2])
	require.NotContains(t, m.Options.Payloads["word"], "grafana")
}

func TestAIWordsInDiscoverMode(t *testing.T) {
	var prompt string
	m, err := New(&Options{
		Domains:  []string{"api.scanme.sh", "web.scanme.sh"},
		Mode:     "discover",
		Patterns: []string{"{{word}}-internal.{{suffix}}"},
		Payloads: map[string][]string{"word": {"foo"}},
		AI:       aiServer(t, &prompt),
	})
	require.NoError(t, err)
	estimate := m.EstimateCount()
	var got []string
	for name := range m.Execute(context.Background()) {
		got = append(got, name)
	}
	require.Equal(t, len(got), estimate)
	require.Contains(t, got, "grafana.scanme.sh")
	require.NotContains(t, got, "foo-internal.scanme.sh", "discover mode only mines, even with ai inputs prepared")
}
