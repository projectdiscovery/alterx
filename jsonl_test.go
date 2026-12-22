package alterx

import (
	"bufio"
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJSONLMatchesPlainOutput(t *testing.T) {
	run := func(jsonl bool) string {
		m, err := New(&Options{
			Mode:        "both",
			Domains:     []string{"api-prod-1.example.com", "api-prod-2.example.com", "api-dev-1.example.com"},
			MinDistance: 1,
			MaxDistance: 3,
			Limit:       300,
			MaxSize:     math.MaxInt,
			JSONL:       jsonl,
		})
		require.NoError(t, err)
		var buff bytes.Buffer
		require.NoError(t, m.ExecuteWithWriter(&buff))
		return buff.String()
	}

	var hosts []string
	sources := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(run(true)))
	for scanner.Scan() {
		var record struct{ Host, Root, Source string }
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &record), scanner.Text())
		require.Equal(t, "example.com", record.Root, record.Host)
		require.Contains(t, []string{"mined", "siblings", "labels", "patterns"}, record.Source, record.Host)
		hosts = append(hosts, record.Host)
		sources[record.Source] = true
	}
	require.Equal(t, strings.Fields(run(false)), hosts)
	require.True(t, sources["mined"] && sources["siblings"] && sources["labels"], sources)
}

func TestJSONLRootOfMixedCaseName(t *testing.T) {
	require.JSONEq(t, `{"host":"API.EXAMPLE.CO.UK","root":"example.co.uk","source":"mined"}`, string(candidate{"API.EXAMPLE.CO.UK", "mined"}.jsonLine()))
}

func TestJSONLRootOfAbsoluteName(t *testing.T) {
	require.JSONEq(t, `{"host":"API.example.com.","root":"example.com","source":"patterns"}`, string(candidate{"API.example.com.", "patterns"}.jsonLine()))
}

func TestJSONLRootOfNameWithoutRegistrableDomain(t *testing.T) {
	require.JSONEq(t, `{"host":"co.uk","source":"patterns"}`, string(candidate{"co.uk", "patterns"}.jsonLine()))
}

func TestJSONLRootOfUnicodeSuffix(t *testing.T) {
	require.JSONEq(t, `{"host":"api.example.公司.cn","root":"example.公司.cn","source":"mined"}`, string(candidate{"api.example.公司.cn", "mined"}.jsonLine()))
}
