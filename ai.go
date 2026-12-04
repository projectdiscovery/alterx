package alterx

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/projectdiscovery/utils/llm"
	sliceutil "github.com/projectdiscovery/utils/slice"
)

const (
	// DefaultAIWords is the number of words requested when AIOptions.Words is zero.
	DefaultAIWords = 100
	// maxAIInputs bounds the prompt so large inputs do not run up token costs.
	maxAIInputs = 300
)

var validAIWord = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

const aiSystemPrompt = `You help security teams enumerate subdomains they are authorized to test.
Given known subdomains of an organization, infer words the organization is likely to use in other subdomain labels:
environments, services, products, regions, teams, and naming conventions visible in the input.
Answer with a JSON object {"words": [...]} holding lowercase strings. Each string is one DNS label fragment, not a full hostname.
Do not repeat words that already appear in the input.`

// AIOptions configures LLM word suggestions. A nil *AIOptions disables them.
type AIOptions struct {
	llm.Config
	// Words caps how many words the model is asked for. Zero uses DefaultAIWords.
	Words int
}

// aiWords asks the model for extra {{word}} payloads inferred from the inputs.
func (m *Mutator) aiWords(ctx context.Context) ([]string, error) {
	config := m.Options.AI.Config
	// One prompt per run, so the budget guards against a caller retrying in a loop.
	if config.MaxCalls == 0 {
		config.MaxCalls = 1
	}
	client, err := llm.New(config)
	if err != nil {
		return nil, err
	}

	limit := m.Options.AI.Words
	if limit <= 0 {
		limit = DefaultAIWords
	}
	hosts := m.Options.Domains
	if len(hosts) > maxAIInputs {
		hosts = hosts[:maxAIInputs]
	}

	answer, err := client.Complete(ctx, llm.Request{
		System: aiSystemPrompt,
		Prompt: fmt.Sprintf("Suggest up to %d words.\n\nKnown subdomains:\n%s", limit, strings.Join(hosts, "\n")),
		Format: llm.Format{JSON: true},
	})
	if err != nil {
		return nil, err
	}
	return parseAIWords(answer, limit)
}

// parseAIWords keeps only valid, unique DNS label fragments from the model answer.
func parseAIWords(answer string, limit int) ([]string, error) {
	raw, err := decodeAIWords(answer)
	if err != nil {
		return nil, err
	}

	words := make([]string, 0, len(raw))
	for _, word := range raw {
		word = strings.ToLower(strings.TrimSpace(word))
		if validAIWord.MatchString(word) {
			words = append(words, word)
		}
	}
	words = sliceutil.Dedupe(words)
	if len(words) > limit {
		words = words[:limit]
	}
	return words, nil
}

// decodeAIWords reads {"words": [...]} or a bare array. OpenAI JSON mode only
// returns objects, and models often wrap JSON in a markdown fence anyway.
func decodeAIWords(answer string) ([]string, error) {
	var object struct {
		Words []string `json:"words"`
	}
	if start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}"); start >= 0 && end > start {
		if err := json.Unmarshal([]byte(answer[start:end+1]), &object); err == nil && object.Words != nil {
			return object.Words, nil
		}
	}
	var array []string
	if start, end := strings.Index(answer, "["), strings.LastIndex(answer, "]"); start >= 0 && end > start {
		if err := json.Unmarshal([]byte(answer[start:end+1]), &array); err == nil {
			return array, nil
		}
	}
	return nil, fmt.Errorf("llm answer has no words list")
}
