package patternmining

// Pattern Mining for Subdomain Discovery
// This is a Go port of Regulator by @cramppet (https://github.com/cramppet/regulator)
// Regulator uses edit-distance clustering and regex generalization to discover
// subdomain patterns from observed data.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/projectdiscovery/alterx/internal/dank"
	"github.com/projectdiscovery/gologger"
)

var (
	reNum       = regexp.MustCompile(`[0-9]+`)
	reNumeric   = regexp.MustCompile(`^[0-9]+$`)
	reDoubleDot = regexp.MustCompile(`\.{2,}`)
)

const (
	maxDNSNameLength  = 253
	maxDNSLabelLength = 63
)

// Options contains pattern mining configuration
type Options struct {
	// Input domains to analyze
	Domains []string
	// Target domain (e.g., "example.com")
	Target string
	// MinDistance is the minimum levenshtein distance for clustering
	MinDistance int
	// MaxDistance is the maximum levenshtein distance for clustering
	MaxDistance int
	// PatternThreshold is the threshold for pattern quality filtering
	PatternThreshold int
	// QualityRatio is the maximum ratio of synthetic/observed for pattern validation
	QualityRatio float64
	// MaxLength is the maximum pattern length
	MaxLength int
	// NgramsLimit limits the number of n-grams to process (0 = no limit)
	NgramsLimit int
}

// Result contains discovered patterns and metadata
type Result struct {
	Patterns []string
	Metadata map[string]map[string]interface{}
}

// PatternMetadata contains metadata about a discovered pattern
type PatternMetadata struct {
	Mode        string   `json:"mode"`
	K           *int     `json:"k,omitempty"`
	Ngram       string   `json:"ngram,omitempty"`
	Prefix      string   `json:"prefix,omitempty"`
	ClusterSize int      `json:"cluster_size"`
	Nwords      int      `json:"nwords"`
	Ratio       float64  `json:"ratio"`
	Members     []string `json:"members,omitempty"`
}

// RuleEntry represents a pattern with its metadata
type RuleEntry struct {
	Pattern string           `json:"pattern"`
	Meta    *PatternMetadata `json:"meta"`
}

// StepGroup represents a mining step with its discovered patterns
type StepGroup struct {
	Step    string       `json:"step"`
	Entries []*RuleEntry `json:"entries"`
}

// RulesOutput is the top-level structure for saved rules
type RulesOutput struct {
	Steps []*StepGroup `json:"steps"`
}

// Miner performs pattern mining on subdomain data
type Miner struct {
	opts *Options
	// hosts, index and near keep, per known host, only the hosts closer than
	// MaxDistance: farther pairs never join a closure, and keeping every pair
	// grows quadratically (12.5M pairs for 5K hosts).
	hosts []string
	index map[string]int
	near  [][]neighbor
	// tokens holds the tokens of each known host: closures repeat the same
	// hosts, and tokenizing them again took a fifth of mining time. It is
	// filled before mining and only read while closures are mined in
	// parallel.
	tokens map[string][][]string
	// rules holds the rules Mine has found so far. The first rule found for a
	// pattern wins, so a closure whose pattern is already here is not counted:
	// on numbered names such as api1 to api1500, counting such closures again
	// took most of the mining time. Mine adds rules only between parallelEach
	// batches, so workers read it without a lock.
	rules map[string]map[string]any
	// prefixSlots holds as many slots as GOMAXPROCS had when NewMiner ran, one
	// per prefix group closure that ngramRules is mining. With the n-gram
	// workers, at most twice that many closures are then mined at once, which
	// bounds the memory their regexes and word counts hold.
	prefixSlots chan struct{}
}

type neighbor struct {
	host, dist int32
}

// NewMiner creates a new pattern miner
func NewMiner(opts *Options) *Miner {
	return &Miner{
		opts:        opts,
		prefixSlots: make(chan struct{}, runtime.GOMAXPROCS(0)),
	}
}

// Mine discovers patterns from input domains
func (m *Miner) Mine() (*Result, error) {
	if len(m.opts.Domains) == 0 {
		return nil, fmt.Errorf("no domains provided for pattern mining")
	}
	if m.opts.Target == "" {
		return nil, fmt.Errorf("target domain not specified")
	}

	gologger.Info().Msgf("Starting pattern mining on %d observations", len(m.opts.Domains))

	// Validate and filter domains
	knownHosts := m.validateDomains()
	if len(knownHosts) == 0 {
		return nil, fmt.Errorf("no valid domains after filtering")
	}

	gologger.Verbose().Msgf("Building pairwise distance table...")
	m.buildDistanceTable(knownHosts)

	newRules := make(map[string]map[string]interface{})
	m.rules = newRules
	// The first rule found for a pattern wins, so rules are added in the
	// order a sequential run finds them.
	add := func(rules []rule) {
		for _, r := range rules {
			if _, exists := newRules[r.pattern]; !exists {
				newRules[r.pattern] = r.meta
			}
		}
	}

	// Phase 1: No enforced prefix - edit distance clustering
	gologger.Verbose().Msgf("Phase 1: Edit distance clustering...")
	for k := m.opts.MinDistance; k <= m.opts.MaxDistance; k++ {
		closures := m.editClosures(knownHosts, k)
		parallelEach(closures, func(closure []string) []rule { return m.closureRule(closure, k) }, add)
	}

	// Phase 2: N-gram prefix clustering
	gologger.Verbose().Msgf("Phase 2: N-gram prefix clustering...")
	ngrams := m.generateNgrams(m.opts.NgramsLimit)
	parallelEach(ngrams, func(ngram string) []rule { return m.ngramRules(knownHosts, ngram) }, add)

	patterns := make([]string, 0, len(newRules))
	for pattern := range newRules {
		patterns = append(patterns, pattern)
	}
	sort.Strings(patterns)

	gologger.Info().Msgf("Discovered %d unique patterns", len(patterns))

	return &Result{
		Patterns: patterns,
		Metadata: newRules,
	}, nil
}

// rule is a mined pattern and the metadata it was found with.
type rule struct {
	pattern string
	meta    map[string]interface{}
}

// parallelEach applies f to every item on all CPUs and passes the results to
// use in item order. Each closure and n-gram is mined on its own, and together
// they took most of the mining time for large inputs. Items go in batches so
// only a batch of results is held at a time. use runs between batches, never
// while f runs, so f may read what use writes.
func parallelEach[T, R any](items []T, f func(T) R, use func(R)) {
	workers := runtime.GOMAXPROCS(0)
	out := make([]R, min(len(items), 16*workers))
	for start := 0; start < len(items); start += len(out) {
		batch := items[start:min(start+len(out), len(items))]
		var next atomic.Int64
		var wg sync.WaitGroup
		for range min(workers, len(batch)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := int(next.Add(1) - 1); i < len(batch); i = int(next.Add(1) - 1) {
					out[i] = f(batch[i])
				}
			}()
		}
		wg.Wait()
		for i := range batch {
			use(out[i])
		}
	}
}

// closureRule returns the rule of an edit distance closure, if it is good.
func (m *Miner) closureRule(closure []string, k int) []rule {
	if len(closure) <= 1 {
		return nil
	}
	pattern, _ := m.closureToRegex(false, closure)
	if len(pattern) > m.opts.MaxLength {
		return nil
	}

	if _, found := m.rules[pattern]; found {
		return nil
	}
	subdomainPattern := strings.TrimSuffix(pattern, "."+m.opts.Target)
	nwords, ok := m.isGoodRule(subdomainPattern, len(closure))
	if !ok {
		return nil
	}
	return []rule{{pattern, map[string]interface{}{
		"mode":         "no_prefix",
		"k":            k,
		"cluster_size": len(closure),
		"nwords":       nwords,
		"ratio":        float64(nwords) / float64(len(closure)),
		"members":      closure,
	}}}
}

// ngramRules returns the good rules of the hosts starting with ngram, of the
// hosts sharing each of their first tokens, and of the edit distance closures
// within each first token group.
func (m *Miner) ngramRules(knownHosts []string, ngram string) []rule {
	keys := m.prefixKeys(knownHosts, ngram)
	if len(keys) == 0 {
		return nil
	}
	var rules []rule

	// Try ngram as simple prefix
	rUn, _ := m.closureToRegex(false, keys)
	rEsc, _ := m.closureToRegex(true, keys)
	if nwords, ok := m.isGoodRule(rEsc, len(keys)); ok {
		rules = append(rules, rule{rUn, map[string]interface{}{
			"mode":         "ngram",
			"ngram":        ngram,
			"cluster_size": len(keys),
			"nwords":       nwords,
			"ratio":        float64(nwords) / float64(len(keys)),
			"members":      keys,
		}})
	}

	// Try with first token as prefix
	prefixes := m.extractFirstTokens(keys)
	last := ""
	for _, prefix := range prefixes {
		keys2 := m.prefixKeys(knownHosts, prefix)
		rUn, _ := m.closureToRegex(false, keys2)
		rEsc, _ := m.closureToRegex(true, keys2)

		if nwords, ok := m.isGoodRule(rEsc, len(keys2)); ok {
			// Avoid redundant prefixes
			if last == "" || !strings.HasPrefix(prefix, last) {
				last = prefix
			} else {
				continue
			}
			rules = append(rules, rule{rUn, map[string]interface{}{
				"mode":         "ngram_prefix",
				"ngram":        ngram,
				"prefix":       prefix,
				"cluster_size": len(keys2),
				"nwords":       nwords,
				"ratio":        float64(nwords) / float64(len(keys2)),
				"members":      keys2,
			}})
		}

		// Apply edit distance clustering within prefix group
		if len(prefix) > 1 {
			for kk := m.opts.MinDistance; kk <= m.opts.MaxDistance; kk++ {
				// One prefix group can hold most of the names (api1 to
				// api1500 all start with api), so its closures go to all
				// CPUs, not only to the worker mining this n-gram. Other
				// n-grams are mined meanwhile, so the use callback appends
				// only to the rules of this call. A closure holding a slot
				// never waits on anything else, so every slot is freed.
				parallelEach(m.editClosures(keys2, kk), func(closure []string) []rule {
					m.prefixSlots <- struct{}{}
					defer func() { <-m.prefixSlots }()

					rUn, _ := m.closureToRegex(false, closure)
					if _, found := m.rules[rUn]; found {
						return nil
					}
					rEsc, _ := m.closureToRegex(true, closure)
					if nwords, ok := m.isGoodRule(rEsc, len(closure)); ok {
						return []rule{{rUn, map[string]any{
							"mode":         "ngram_prefix",
							"ngram":        ngram,
							"prefix":       prefix,
							"k":            kk,
							"cluster_size": len(closure),
							"nwords":       nwords,
							"ratio":        float64(nwords) / float64(len(closure)),
							"members":      closure,
						}}}
					}

					return nil
				}, func(r []rule) { rules = append(rules, r...) })
			}
		}
	}
	return rules
}

// validateDomains filters and validates input domains
func (m *Miner) validateDomains() []string {
	var knownHosts []string
	m.tokens = make(map[string][][]string, len(m.opts.Domains))
	for _, host := range m.opts.Domains {
		host = strings.TrimSpace(host)
		if host == "" || host == m.opts.Target {
			continue
		}
		if !strings.HasSuffix(host, "."+m.opts.Target) {
			gologger.Verbose().Msgf("Rejecting malformed input: %s", host)
			continue
		}
		// Validate tokenization
		tokens := m.tokenize([]string{host})
		if len(tokens) == 0 || len(tokens[0]) == 0 || len(tokens[0][0]) == 0 {
			gologger.Verbose().Msgf("Rejecting malformed input: %s", host)
			continue
		}
		// see: https://github.com/projectdiscovery/alterx/issues/285
		// due to known blocking issues we add some safety check to skip certain domains
		// this isn't silver bullet but avoids known blocking issues
		if len(tokens[0]) > 5 {
			// if subdomain has more than 5 levels then skip it
			// ex: service.api.dev.home.us1.americas.example.com
			gologger.Verbose().Msgf("Rejecting input: %s since it has more than 5 levels", host)
			continue
		}
		// to avoid expensive computation skip any subdomain that can be tokenized into more than 10 tokens
		tokenCount := 0
		for _, tokenGroup := range tokens[0] {
			tokenCount += len(tokenGroup)
		}
		if tokenCount > 10 {
			// ex: api1dev-home-us1..... basically even if subdomain levels are less than 5 but have too many
			// separators the vector length would become too long
			gologger.Verbose().Msgf("Rejecting input: %s since it has more than 10 tokens (found %d)", host, tokenCount)
			continue
		}
		m.tokens[host] = tokens[0]
		knownHosts = append(knownHosts, host)
	}
	return m.removeDuplicatesAndSort(knownHosts)
}

// buildDistanceTable records each pair of hosts closer than MaxDistance. The
// pairs grow quadratically with the hosts, so the rows are spread over all
// CPUs.
func (m *Miner) buildDistanceTable(hosts []string) {
	m.hosts = hosts
	m.index = make(map[string]int, len(hosts))
	for i, h := range hosts {
		m.index[h] = i
	}
	// later[i] holds the near hosts after i, so each row is written by one
	// worker only.
	later := make([][]neighbor, len(hosts))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			row, prev := []int{}, []int{}
			for i := int(next.Add(1) - 1); i < len(hosts); i = int(next.Add(1) - 1) {
				for j := i + 1; j < len(hosts); j++ {
					var d int
					d, row, prev = levenshteinBelow(hosts[i], hosts[j], m.opts.MaxDistance, row, prev)
					if d < m.opts.MaxDistance {
						later[i] = append(later[i], neighbor{int32(j), int32(d)})
					}
				}
			}
		}()
	}
	wg.Wait()
	m.near = make([][]neighbor, len(hosts))
	for i, row := range later {
		for _, nb := range row {
			m.near[i] = append(m.near[i], nb)
			m.near[nb.host] = append(m.near[nb.host], neighbor{int32(i), nb.dist})
		}
		later[i] = nil
	}
}

// generateNgrams creates unigrams and bigrams
func (m *Miner) generateNgrams(limit int) []string {
	dnsChars := "abcdefghijklmnopqrstuvwxyz0123456789._-"
	ngrams := []string{}

	// Unigrams
	for _, c := range dnsChars {
		ngrams = append(ngrams, string(c))
	}

	// Bigrams
	for _, c1 := range dnsChars {
		for _, c2 := range dnsChars {
			ngrams = append(ngrams, string(c1)+string(c2))
		}
	}

	sort.Strings(ngrams)

	if limit > 0 && len(ngrams) > limit {
		return ngrams[:limit]
	}
	return ngrams
}

// SaveRules writes discovered patterns and metadata to a single JSON file
func (m *Miner) SaveRules(result *Result, filename string) error {
	return SaveRules(filename, result)
}

// SaveRules writes the patterns and metadata of several results to one JSON
// file. Patterns end in their root domain, so results of different roots do
// not collide.
func SaveRules(filename string, results ...*Result) (err error) {
	metadata := map[string]map[string]interface{}{}
	for _, result := range results {
		maps.Copy(metadata, result.Metadata)
	}
	f, err := os.Create(filename)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	return json.NewEncoder(f).Encode(groupRulesByStep(metadata))
}

// LoadRules reads the patterns of files written by SaveRules, densest first
// across all files: a rule that generated few names per name it explained
// fit its inputs tightly, so it is the better guess elsewhere too. Ties keep
// file order.
func LoadRules(filenames ...string) ([]string, error) {
	var entries []*RuleEntry
	for _, filename := range filenames {
		data, err := os.ReadFile(filename)
		if err != nil {
			return nil, err
		}
		var saved RulesOutput
		if err := json.Unmarshal(data, &saved); err != nil {
			return nil, fmt.Errorf("%s: %w", filename, err)
		}
		for _, step := range saved.Steps {
			if step == nil {
				continue
			}
			for _, entry := range step.Entries {
				if entry != nil && entry.Pattern != "" {
					entries = append(entries, entry)
				}
			}
		}
	}
	density := func(e *RuleEntry) float64 {
		if e.Meta == nil || e.Meta.Nwords <= 0 {
			return 0
		}
		return float64(e.Meta.ClusterSize) / float64(e.Meta.Nwords)
	}
	sort.SliceStable(entries, func(i, j int) bool { return density(entries[i]) > density(entries[j]) })
	patterns := make([]string, len(entries))
	for i, entry := range entries {
		patterns[i] = entry.Pattern
	}
	return patterns, nil
}

// EstimateCount estimates the number of subdomains that would be generated from patterns
// This uses the DFA's NumWords method to count without actually generating strings
func (m *Miner) EstimateCount(patterns []string) int64 {
	var totalEstimate int64

	for _, pattern := range patterns {
		subdomainPattern := strings.TrimSuffix(pattern, "."+m.opts.Target)
		if len(subdomainPattern) == 0 {
			continue
		}

		// Count the same lengths and per-pattern cap that generation uses.
		maxLen := maxDNSNameLength - len(m.opts.Target) - 1
		encoder := dank.NewDankEncoder(m.preparePattern(subdomainPattern), maxLen)
		count := encoder.NumWords(1, maxLen)
		if threshold := int64(m.opts.PatternThreshold); threshold > 0 && count > threshold {
			count = threshold
		}
		if count > math.MaxInt64-totalEstimate {
			return math.MaxInt64
		}
		totalEstimate += count
	}

	return totalEstimate
}

// GenerateFromPatterns generates subdomains from discovered patterns
func (m *Miner) GenerateFromPatterns(patterns []string) []string {
	return m.GenerateFromPatternsWithContext(context.Background(), patterns)
}

// GenerateFromPatternsWithContext generates subdomains from discovered patterns with context cancellation support
func (m *Miner) GenerateFromPatternsWithContext(ctx context.Context, patterns []string) []string {
	var results []string
	seen := make(map[string]bool)

	for _, pattern := range patterns {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return results
			}
		}
		subdomainPattern := strings.TrimSuffix(pattern, "."+m.opts.Target)
		if len(subdomainPattern) == 0 {
			continue
		}

		// Like regulator, emit every length the pattern accepts, bounded by the DNS name limit.
		maxLen := maxDNSNameLength - len(m.opts.Target) - 1
		encoder := dank.NewDankEncoder(m.preparePattern(subdomainPattern), maxLen)
		generated, _ := encoder.GenerateUpToLengthWithContextAndLimit(ctx, maxLen, m.opts.PatternThreshold)

		for _, item := range generated {
			fullHost := item + "." + m.opts.Target
			// Remove double dots
			fullHost = reDoubleDot.ReplaceAllString(fullHost, ".")
			if !seen[fullHost] && fullHost != "" && validLabelLengths(fullHost) {
				seen[fullHost] = true
				results = append(results, fullHost)
			}
		}
	}

	sort.Strings(results)
	return results
}

func validLabelLengths(host string) bool {
	for _, label := range strings.Split(host, ".") {
		if len(label) > maxDNSLabelLength {
			return false
		}
	}
	return true
}

// Helper functions

// isGoodRule reports whether a rule generating names from nkeys inputs is
// specific enough to keep, and how many names it generates. The count is
// exact whenever the rule is kept.
func (m *Miner) isGoodRule(regex string, nkeys int) (int64, bool) {
	nwords := m.countWords(regex, nkeys)
	if nwords < int64(m.opts.PatternThreshold) {
		return nwords, true
	}
	if nkeys == 0 {
		return nwords, false
	}
	return nwords, float64(nwords)/float64(nkeys) < m.opts.QualityRatio
}

// maxCountLimit bounds how many names countWords holds in memory; only an
// unusually high threshold needs more, and then the DFA counts instead.
const maxCountLimit = 1 << 20

// countWords returns how many names regex generates, or any count past both
// thresholds of isGoodRule, which then rejects the rule just the same. Rules
// that generate billions of names are common, and building their DFA took
// most of the mining time.
func (m *Miner) countWords(regex string, nkeys int) int64 {
	pattern := m.preparePattern(regex)
	limit := math.Ceil(max(float64(m.opts.PatternThreshold), m.opts.QualityRatio*float64(nkeys))) + 1
	if limit > maxCountLimit {
		return dank.NewDankEncoder(pattern, 256).NumWords(1, 256)
	}
	return int64(dank.CountWords(pattern, int(limit)))
}

// ValidPattern reports whether the generator accepts pattern. Rules mined
// from wildcard inputs hold a literal *, which is valid only once escaped the
// way the generator escapes it.
func ValidPattern(pattern string) (ok bool) {
	escaped := escapeForDankEncoder(pattern)
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	dank.NewDankEncoder(escaped, maxDNSNameLength)
	return true
}

func (m *Miner) preparePattern(p string) string {
	return escapeForDankEncoder(p)
}

func (m *Miner) removeDuplicatesAndSort(hosts []string) []string {
	seen := make(map[string]bool)
	for _, h := range hosts {
		seen[h] = true
	}
	res := make([]string, 0, len(seen))
	for k := range seen {
		res = append(res, k)
	}
	sort.Strings(res)
	return res
}

func (m *Miner) prefixKeys(hosts []string, pre string) []string {
	var res []string
	for _, h := range hosts {
		if strings.HasPrefix(h, pre) {
			res = append(res, h)
		}
	}
	return res
}

func (m *Miner) extractFirstTokens(keys []string) []string {
	firstTokens := make(map[string]bool)
	for _, k := range keys {
		ft := m.firstToken(k)
		if ft != "" {
			firstTokens[ft] = true
		}
	}
	var prefixes []string
	for ft := range firstTokens {
		prefixes = append(prefixes, ft)
	}
	sort.Strings(prefixes)
	return prefixes
}

func (m *Miner) firstToken(host string) string {
	tokens := m.tokenize([]string{host})
	if len(tokens) == 0 || len(tokens[0]) == 0 || len(tokens[0][0]) == 0 {
		return ""
	}
	return tokens[0][0][0]
}

func groupRulesByStep(rules map[string]map[string]interface{}) *RulesOutput {
	groups := map[string][]*RuleEntry{
		"no_prefix":    {},
		"ngram":        {},
		"ngram_prefix": {},
	}
	stepNames := []string{"no_prefix", "ngram", "ngram_prefix"}

	for pattern, meta := range rules {
		mode, ok := meta["mode"].(string)
		if !ok {
			continue
		}

		// Build typed metadata struct
		patternMeta := &PatternMetadata{
			Mode: mode,
		}

		// Extract optional fields with type assertions
		if k, ok := meta["k"].(int); ok {
			patternMeta.K = &k
		}
		if ngram, ok := meta["ngram"].(string); ok {
			patternMeta.Ngram = ngram
		}
		if prefix, ok := meta["prefix"].(string); ok {
			patternMeta.Prefix = prefix
		}
		if clusterSize, ok := meta["cluster_size"].(int); ok {
			patternMeta.ClusterSize = clusterSize
		}
		if nwords, ok := meta["nwords"].(int64); ok {
			patternMeta.Nwords = int(nwords)
		}
		if ratio, ok := meta["ratio"].(float64); ok {
			patternMeta.Ratio = ratio
		}
		// Note: members field is intentionally excluded from output

		entry := &RuleEntry{
			Pattern: pattern,
			Meta:    patternMeta,
		}
		groups[mode] = append(groups[mode], entry)
	}

	// Build ordered steps
	steps := make([]*StepGroup, 0, len(stepNames))
	for _, step := range stepNames {
		entries := groups[step]
		sort.Slice(entries, func(a, b int) bool {
			return entries[a].Pattern < entries[b].Pattern
		})
		stepGroup := &StepGroup{
			Step:    step,
			Entries: entries,
		}
		steps = append(steps, stepGroup)
	}

	return &RulesOutput{
		Steps: steps,
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// levenshteinBelow returns the edit distance of s1 and s2, or limit once the
// distance is known to reach it. row and prev are scratch buffers, returned
// for reuse.
func levenshteinBelow(s1, s2 string, limit int, row, prev []int) (int, []int, []int) {
	if abs(len(s1)-len(s2)) >= limit {
		return limit, row, prev
	}
	prev = slices.Grow(prev[:0], len(s2)+1)[:len(s2)+1]
	row = slices.Grow(row[:0], len(s2)+1)[:len(s2)+1]
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(s1); i++ {
		row[0] = i
		best := i
		for j := 1; j <= len(s2); j++ {
			cost := 0
			if s1[i-1] != s2[j-1] {
				cost = 1
			}
			row[j] = min(row[j-1]+1, min(prev[j]+1, prev[j-1]+cost))
			best = min(best, row[j])
		}
		// Row minima never decrease, so the final distance is at least best.
		if best >= limit {
			return limit, row, prev
		}
		row, prev = prev, row
	}
	return min(prev[len(s2)], limit), row, prev
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func escapeForDankEncoder(pattern string) string {
	var result strings.Builder
	prevWasOp := true

	for _, c := range pattern {
		if c == '(' || c == '|' {
			result.WriteRune(c)
			prevWasOp = true
		} else if c == ')' {
			result.WriteRune(c)
			prevWasOp = false
		} else if c == '*' && prevWasOp {
			result.WriteString("\\*")
			prevWasOp = false
		} else {
			result.WriteRune(c)
			prevWasOp = false
		}
	}
	return result.String()
}
