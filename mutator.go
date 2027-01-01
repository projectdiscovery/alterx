package alterx

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/projectdiscovery/alterx/internal/patternmining"
	"github.com/projectdiscovery/fasttemplate"
	"github.com/projectdiscovery/gologger"
	"github.com/projectdiscovery/utils/errkit"
	sliceutil "github.com/projectdiscovery/utils/slice"
)

var (
	extractNumbers   = regexp.MustCompile(`[0-9]+`)
	extractWords     = regexp.MustCompile(`[a-zA-Z0-9]+`)
	extractWordsOnly = regexp.MustCompile(`[a-zA-Z]{3,}`)
	DedupeResults    = true // Dedupe all results (default: true)
)

// Mutator Options
type Options struct {
	// list of Domains to use as base
	Domains []string
	// list of words to use while creating permutations
	// if empty DefaultConfig.Payloads is used. New works on its own copy,
	// so the map passed in and DefaultConfig.Payloads stay unchanged.
	Payloads map[string][]string
	// list of patterns to use while creating permutations
	// if empty DefaultPatterns are used
	Patterns []string
	// Limits output results (0 = no limit)
	Limit int
	// Exclude lists names never emitted, such as names already resolved or
	// tried in an earlier round. They do not count toward Limit.
	Exclude []string
	// Enrich when true alterx extra possible words from input
	// and adds them to default payloads word,number
	Enrich bool
	// MaxSize limits output data size
	MaxSize int
	// Mode specifies the operation mode: "default" (default), "discover" (pattern mining only), "both" (combined)
	// Empty string defaults to "default" mode for backwards compatibility
	Mode string
	// MinDistance is the minimum levenshtein distance for clustering
	MinDistance int
	// MaxDistance is the maximum levenshtein distance for clustering
	MaxDistance int
	// PatternThreshold is the threshold for pattern quality filtering
	PatternThreshold int
	// QualityRatio is the maximum ratio of synthetic/observed for pattern validation
	QualityRatio float64
	// NgramsLimit limits the number of n-grams to process (0 = no limit)
	NgramsLimit int
	// MaxLength is the maximum pattern length
	MaxLength int
	// AI adds LLM suggested words to the labels, or to the word payload with
	// custom patterns. Nil disables it.
	// Input subdomains are sent to the configured provider.
	AI *AIOptions
	// JSONL makes ExecuteWithWriter write one JSON object per name, with its
	// root domain and the source that produced it, instead of plain lines.
	JSONL bool
	// Rules are patterns saved by SaveRules, read with LoadRules. In discover
	// and both modes they are tried under every root of Domains, after the
	// patterns mined from Domains.
	Rules []string
}

func (v *Options) Validate() error {
	// Default to "default" mode if not specified (backwards compatibility)
	if v.Mode == "" {
		v.Mode = "default"
	}
	if v.Mode != "default" && v.Mode != "discover" && v.Mode != "both" {
		return fmt.Errorf("invalid mode: %s (must be 'default', 'discover', or 'both')", v.Mode)
	}
	if len(v.Rules) > 0 && v.Mode == "default" {
		return fmt.Errorf("rules need 'discover' or 'both' mode")
	}
	// auto fill default values
	if v.MinDistance == 0 {
		v.MinDistance = 2
	}
	if v.MaxDistance == 0 {
		v.MaxDistance = 10
	}
	if v.QualityRatio == 0 {
		v.QualityRatio = 25
	}
	if v.PatternThreshold == 0 {
		v.PatternThreshold = 500
	}
	if v.NgramsLimit == 0 {
		v.NgramsLimit = 0
	}
	if v.MaxLength == 0 {
		v.MaxLength = 1000
	}
	return nil
}

// Mutator
type Mutator struct {
	Options      *Options
	payloadCount int
	Inputs       []*Input // all processed inputs
	timeTaken    int64    // atomic access only (stores nanoseconds as int64)
	// internal or unexported variables
	maxkeyLenInBytes int
	miners           []*rootMiner
	// siblings drives sibling swaps and number steps. It is set only with the
	// default patterns, so custom -p patterns emit nothing else.
	siblings map[string][]string
	// labels are tried under every suffix of the inputs. Like siblings, they
	// are set only with the default patterns.
	labels []string
	// rules hold the labels part of each loaded rule, without its root.
	rules []string
}

// rootMiner mines the inputs of one root domain. Patterns are anchored to a
// single target, so mixed input is mined per root.
type rootMiner struct {
	root   string
	miner  *patternmining.Miner
	result *patternmining.Result
}

// mined reports whether mining this root already found pattern.
func (rm *rootMiner) mined(pattern string) bool {
	if rm.result == nil {
		return false
	}
	_, ok := rm.result.Metadata[pattern]
	return ok
}

// New creates and returns new mutator instance from options.
// New does not modify opts, so one Options value can be reused for several
// calls. The returned Mutator works on its own copy, Mutator.Options, which
// holds the resolved defaults and, in default and both modes, the payloads
// it uses. The copy is shallow, so do not change the contents of slices or
// maps in opts while the Mutator is in use.
func New(opts *Options) (*Mutator, error) {
	// From here on, opts is the Mutator's copy. Defaults and working payloads
	// are written to it, so they never reach the caller's Options.
	owned := *opts
	opts = &owned

	// strip the trailing dot of absolute names so every mode sees the same
	// host names. Use a new slice so the caller's Domains stay unchanged.
	domains := make([]string, len(opts.Domains))
	for i, domain := range opts.Domains {
		domains[i] = strings.TrimSuffix(domain, ".")
	}
	opts.Domains = domains

	if err := opts.Validate(); err != nil {
		return nil, err
	}

	m := &Mutator{
		Options: opts,
	}

	if opts.Mode == "discover" || opts.Mode == "both" {
		roots, groups, skipped := groupByRootDomain(m.Options.Domains)
		if len(skipped) > 0 {
			gologger.Warning().Msgf("skipping pattern mining for %d domains without a registrable root: %v", len(skipped), skipped)
		}
		if len(roots) == 0 && opts.Mode == "discover" {
			return nil, fmt.Errorf("no domains with a registrable root found for pattern mining")
		}
		for _, root := range roots {
			m.miners = append(m.miners, &rootMiner{root: root, miner: patternmining.NewMiner(&patternmining.Options{
				Domains:          groups[root],
				Target:           root,
				MinDistance:      m.Options.MinDistance,
				MaxDistance:      m.Options.MaxDistance,
				PatternThreshold: m.Options.PatternThreshold,
				QualityRatio:     m.Options.QualityRatio,
				MaxLength:        m.Options.MaxLength,
				NgramsLimit:      m.Options.NgramsLimit,
			})})
		}
		var invalid []string
		for _, rule := range opts.Rules {
			labels, ok := ruleLabels(rule)
			if !ok {
				invalid = append(invalid, rule)
				continue
			}
			m.rules = append(m.rules, labels)
		}
		m.rules = sliceutil.Dedupe(m.rules)
		if len(invalid) > 0 {
			gologger.Warning().Msgf("skipping %d invalid rules: %v", len(invalid), invalid)
		}
	}

	if opts.Mode == "default" || opts.Mode == "both" {
		// validate payloads and patterns for default and both modes
		payloads := opts.Payloads
		if len(payloads) == 0 {
			if len(DefaultConfig.Payloads) == 0 {
				return nil, fmt.Errorf("something went wrong, `DefaultWordList` and input wordlist are empty")
			}

			payloads = DefaultConfig.Payloads
		}
		// Dedupe and enrichment below replace map entries. Work on a copy so
		// they never change DefaultConfig.Payloads or the caller's map.
		opts.Payloads = maps.Clone(payloads)

		if len(opts.Patterns) == 0 {
			if len(DefaultConfig.Patterns) == 0 {
				return nil, fmt.Errorf("something went wrong,`DefaultPatters` and input patterns are empty")
			}
			opts.Patterns = DefaultConfig.Patterns
			m.siblings = DefaultSiblings
			m.labels = DefaultLabels
		}
		// purge duplicates if any
		for k, v := range opts.Payloads {
			dedupe := sliceutil.Dedupe(v)
			if len(v) != len(dedupe) {
				gologger.Warning().Msgf("%v duplicate payloads found in %v. purging them..", len(v)-len(dedupe), k)
				opts.Payloads[k] = dedupe
			}
		}

		if err := m.validatePatterns(); err != nil {
			return nil, err
		}
		if err := m.prepareInputs(); err != nil {
			return nil, err
		}
		if opts.Enrich {
			m.enrichPayloads()
		}
		if err := m.validatePatternPlaceholders(); err != nil {
			return nil, err
		}
	}

	if opts.AI != nil {
		if err := m.addAIWords(context.Background()); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// SaveRules saves the pattern mining results of every root domain to one
// file.
func (m *Mutator) SaveRules(filename string) error {
	if len(m.miners) == 0 {
		return fmt.Errorf("pattern mining is not enabled")
	}
	var missing []string
	var results []*patternmining.Result
	patterns := 0
	for _, rm := range m.miners {
		if rm.result == nil {
			missing = append(missing, rm.root)
			continue
		}
		results = append(results, rm.result)
		patterns += len(rm.result.Patterns)
	}
	if len(results) > 0 {
		if err := patternmining.SaveRules(filename, results...); err != nil {
			return err
		}
		gologger.Info().Msgf("Saved %d patterns for %d root domains to %s", patterns, len(results), filename)
	}
	if len(missing) > 0 {
		return fmt.Errorf("pattern mining result is not available for %v", missing)
	}
	return nil
}

// LoadRules reads the patterns of files written by SaveRules, densest first
// across all files, for Options.Rules.
func LoadRules(filenames ...string) ([]string, error) {
	return patternmining.LoadRules(filenames...)
}

// loadedPatterns returns the loaded rules anchored to the root of rm,
// leaving out those mining found again.
func (m *Mutator) loadedPatterns(rm *rootMiner) []string {
	var patterns []string
	for _, labels := range m.rules {
		if pattern := labels + "." + rm.root; !rm.mined(pattern) {
			patterns = append(patterns, pattern)
		}
	}
	return patterns
}

// Execute calculates all permutations using input wordlist and patterns
// and writes them to a string channel. Output is ordered best first, so a
// -limit keeps the likeliest names: mined, sibling and learned label names
// taken in turn, then the configured patterns in order, each across all inputs.
func (m *Mutator) Execute(ctx context.Context) <-chan string {
	candidates := m.generate(ctx)
	names := make(chan string, 100)
	go func() {
		defer close(names)
		for c := range candidates {
			select {
			case <-ctx.Done():
				for range candidates {
				}
				return
			case names <- c.name:
			}
		}
	}()
	return names
}

// generate is Execute with the source of each name, so ExecuteWithWriter can
// report how many names each source added.
func (m *Mutator) generate(ctx context.Context) <-chan candidate {
	results := make(chan candidate, 100)
	keep := m.outputFilter()
	now := time.Now()

	go func() {
		defer func() {
			close(results)
			atomic.StoreInt64(&m.timeTaken, int64(time.Since(now)))
		}()
		interleave(ctx, results, keep,
			source{"mined", m.emitMined, 1, 0},
			// Siblings get two turns: they found the most names per guess at
			// 10K on the recall benchmark, and three or more found fewer.
			source{"siblings", m.emitSiblings, 2, 0},
			source{"labels", m.emitLabels, 1, 0},
			// Patterns join after 10K output names: on the recall benchmark that keeps
			// the first 10K as they were and finds more by 100K than running
			// them after the other sources end, or from the start.
			source{"patterns", m.emitPatterns, 1, 10000},
		)
	}()

	return results
}

// outputFilter reports whether a name should be output, dropping repeats and
// excluded names, or returns nil when nothing is dropped. It filters inside
// interleave, so a source that waits for a number of names counts output ones.
func (m *Mutator) outputFilter() func(name string) bool {
	if !DedupeResults && len(m.Options.Exclude) == 0 && len(m.Options.Domains) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	excluded := make(map[string]struct{}, len(m.Options.Exclude)+len(m.Options.Domains))
	// Inputs are known already, so guessing them again only uses budget.
	for _, name := range m.Options.Exclude {
		excluded[strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")] = struct{}{}
	}
	for _, domain := range m.Options.Domains {
		if host, err := inputHost(domain); err == nil {
			// NewInput generates a wildcard input as its bare name
			excluded[strings.TrimPrefix(host, "*.")] = struct{}{}
		}
	}
	return func(name string) bool {
		if _, dup := seen[name]; dup {
			return false
		}
		if _, skip := excluded[strings.ToLower(name)]; skip {
			return false
		}
		// a candidate with a trailing dot is the same host as its input
		if _, skip := excluded[strings.TrimSuffix(strings.ToLower(name), ".")]; skip {
			return false
		}
		if DedupeResults {
			seen[name] = struct{}{}
		}
		return true
	}
}

// ExecuteWithWriter executes Mutator and writes results directly to type that implements io.Writer interface
func (m *Mutator) ExecuteWithWriter(Writer io.Writer) error {
	if Writer == nil {
		return errkit.New("alterx: writer destination cannot be nil")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	resChan := m.generate(ctx)
	m.payloadCount = 0
	var perSource sourceCounts
	maxFileSize := m.Options.MaxSize
	hasLineLimit := m.Options.Limit > 0
	hasByteBudget := m.Options.MaxSize < math.MaxInt

	for {
		c, ok := <-resChan
		if !ok {
			gologger.Info().Msgf("Generated %v unique subdomains in %v%v", m.payloadCount, m.Time(), perSource)
			return nil
		}
		value := c.name
		if hasLineLimit && m.payloadCount == m.Options.Limit {
			cancel()
			continue
		}
		if maxFileSize <= 0 {
			if hasByteBudget {
				cancel()
			}
			continue
		}

		if strings.HasPrefix(value, "-") {
			continue
		}

		outputData := []byte(value + "\n")
		if m.Options.JSONL {
			outputData = c.jsonLine()
		}
		if len(outputData) > maxFileSize {
			maxFileSize = 0
			if hasByteBudget {
				cancel()
			}
			continue
		}

		n, err := Writer.Write(outputData)
		if err != nil {
			return err
		}
		maxFileSize -= n
		m.payloadCount++
		perSource.add(c.source)

		if hasLineLimit && m.payloadCount == m.Options.Limit {
			cancel()
		}
	}
}

// EstimateCount estimates number of payloads that will be created
// without actually executing/creating permutations
func (m *Mutator) EstimateCount() int {
	counter := 0
	for _, v := range m.patternInputs() {
		varMap := getSampleMap(v.GetMap(), m.Options.Payloads)
		for _, pattern := range m.Options.Patterns {
			if err := checkMissing(pattern, varMap); err == nil {
				// if say patterns is {{sub}}.{{sub1}}-{{word}}.{{root}}
				// and input domain is api.scanme.sh its clear that {{sub1}} here will be empty/missing
				// in such cases `alterx` silently skips that pattern for that specific input
				// this way user can have a long list of patterns but they are only used if all required data is given (much like self-contained templates)
				statement := Replace(pattern, v.GetMap())
				bin := unsafeToBytes(statement)
				if m.maxkeyLenInBytes < len(bin) {
					m.maxkeyLenInBytes = len(bin)
				}
				varsUsed := getAllVars(statement)
				if len(varsUsed) == 0 {
					counter += 1
				} else {
					tmpCounter := 1
					for _, word := range varsUsed {
						tmpCounter *= len(m.Options.Payloads[word])
					}
					counter += tmpCounter
				}
			}
		}
	}
	for _, rm := range m.miners {
		if rm.result != nil {
			counter += int(rm.miner.EstimateCount(rm.result.Patterns))
		}
		counter += int(rm.miner.EstimateCount(m.loadedPatterns(rm)))
	}
	m.walkSiblings(func(string) bool {
		counter++
		return true
	})
	m.walkLabels(func(string) bool {
		counter++
		return true
	})
	return counter
}

// DryRun executes payloads without storing and returns number of payloads created
// this value is also stored in variable and can be accessed via getter `PayloadCount`
func (m *Mutator) DryRun() int {
	m.payloadCount = 0
	err := m.ExecuteWithWriter(io.Discard)
	if err != nil {
		gologger.Error().Msgf("alterx: got %v", err)
	}
	return m.payloadCount
}

// clusterBomb calculates all payloads of clusterbomb attack and sends them to result channel
func (m *Mutator) clusterBomb(ctx context.Context, template string, results chan<- string) {
	// Early Exit: this is what saves clusterBomb from stackoverflows and reduces
	// n*len(n) iterations and n recursions
	varsUsed := getAllVars(template)
	if len(varsUsed) == 0 {
		// clusterBomb is not required
		// just send existing template as result and exit
		select {
		case <-ctx.Done():
			return
		case results <- template:
		}
		return
	}
	payloadSet := map[string][]string{}
	// instead of sending all payloads only send payloads that are used
	// in template/statement
	leftmostSub := strings.Split(template, ".")[0]
	for _, v := range varsUsed {
		payloadSet[v] = []string{}
		for _, word := range m.Options.Payloads[v] {
			if !strings.HasPrefix(leftmostSub, word) && !strings.HasSuffix(leftmostSub, word) {
				// skip all words that are already present in leftmost sub , it is highly unlikely
				// we will ever find api-api.example.com
				payloadSet[v] = append(payloadSet[v], word)
			}
		}
	}
	payloads := NewIndexMap(payloadSet)
	// in clusterBomb attack no of payloads generated are
	// len(first_set)*len(second_set)*len(third_set)....
	callbackFunc := func(varMap map[string]interface{}) bool {
		select {
		case <-ctx.Done():
			return false
		case results <- Replace(template, varMap):
			return true
		}
	}
	ClusterBomb(ctx, payloads, callbackFunc, []string{})
}

// prepares input and patterns and calculates estimations
func (m *Mutator) prepareInputs() error {
	var errors []string
	// prepare input
	var allInputs []*Input
	for _, v := range m.Options.Domains {
		i, err := NewInput(v)
		if err != nil {
			errors = append(errors, err.Error())
			continue
		}
		allInputs = append(allInputs, i)
	}
	m.Inputs = allInputs
	if len(errors) > 0 {
		gologger.Warning().Msgf("errors found when preparing inputs got: %v : skipping errored inputs", strings.Join(errors, " : "))
	}
	return nil
}

// validates all patterns by compiling them
func (m *Mutator) validatePatterns() error {
	for _, v := range m.Options.Patterns {
		// check if all placeholders are correctly used and are valid
		if _, err := fasttemplate.NewTemplate(v, ParenthesisOpen, ParenthesisClose); err != nil {
			return err
		}
	}
	return nil
}

// validatePatternPlaceholders rejects patterns that reference a placeholder alterx never provides.
// A placeholder that is missing for some inputs is skipped by design (see clusterBomb), but a name
// that exists neither as an input variable nor as a payload key is a typo: the pattern is skipped for
// every input, so the command produces no permutations at all and still exits successfully.
func (m *Mutator) validatePatternPlaceholders() error {
	known := map[string]struct{}{
		"tld": {}, "etld": {}, "sld": {}, "root": {}, "sub": {}, "suffix": {},
	}
	for k := range DefaultConfig.Payloads {
		known[k] = struct{}{}
	}
	for k := range m.Options.Payloads {
		known[k] = struct{}{}
	}

	available := make([]string, 0, len(known))
	for k := range known {
		available = append(available, "{{"+k+"}}")
	}
	sort.Strings(available)

	for _, pattern := range m.Options.Patterns {
		for _, match := range anyTagRegex.FindAllStringSubmatch(pattern, -1) {
			placeholder := match[1]
			if _, ok := known[placeholder]; ok {
				continue
			}
			// {{subN}} is documented as an advanced placeholder that only exists for inputs with
			// more than one subdomain level, so any N is valid
			if multiLevelVar.MatchString(placeholder) {
				continue
			}
			return fmt.Errorf("pattern %q uses the unknown placeholder {{%s}} (available placeholders: %s, {{subN}})",
				pattern, placeholder, strings.Join(available, ", "))
		}
	}
	return nil
}

// enrichPayloads extract possible words and adds them to default wordlist
func (m *Mutator) enrichPayloads() {
	var temp bytes.Buffer
	for _, v := range m.Inputs {
		temp.WriteString(v.Sub + " ")
		if len(v.MultiLevel) > 0 {
			temp.WriteString(strings.Join(v.MultiLevel, " ") + " ")
		}
	}
	numbers := extractNumbers.FindAllString(temp.String(), -1)
	extraWords := extractWords.FindAllString(temp.String(), -1)
	extraWordsOnly := extractWordsOnly.FindAllString(temp.String(), -1)
	if len(extraWordsOnly) > 0 {
		extraWords = append(extraWords, extraWordsOnly...)
		extraWords = sliceutil.Dedupe(extraWords)
	}

	if len(m.Options.Payloads["word"]) > 0 {
		extraWords = append(extraWords, m.Options.Payloads["word"]...)
		m.Options.Payloads["word"] = sliceutil.Dedupe(extraWords)
	}
	if len(m.Options.Payloads["number"]) > 0 {
		numbers = append(numbers, m.Options.Payloads["number"]...)
		m.Options.Payloads["number"] = sliceutil.Dedupe(numbers)
	}
}

// PayloadCount returns total estimated payloads count
func (m *Mutator) PayloadCount() int {
	if m.payloadCount == 0 {
		return m.EstimateCount()
	}
	return m.payloadCount
}

// Time returns time taken to create permutations in seconds
func (m *Mutator) Time() string {
	duration := time.Duration(atomic.LoadInt64(&m.timeTaken))
	return fmt.Sprintf("%.4fs", duration.Seconds())
}

// minedPattern is one mined pattern with the density used to rank it.
type minedPattern struct {
	miner   *rootMiner
	pattern string
	density float64
}

// emitMined mines every root and sends mined names, densest pattern first.
// Density is observed names over generated names, so tight patterns that
// explain many inputs come before broad ones. It reports false when ctx ends.
func (m *Mutator) emitMined(ctx context.Context, results chan<- string) bool {
	var ranked []minedPattern
	for _, rm := range m.miners {
		// Mine takes no context, so stop between roots once cancelled.
		if ctx.Err() != nil {
			return false
		}
		gologger.Info().Msgf("Running pattern mining for %s...", rm.root)
		result, err := rm.miner.Mine()
		if err != nil {
			gologger.Error().Msgf("pattern mining failed for %s: %v", rm.root, err)
			continue
		}
		rm.result = result
		gologger.Info().Msgf("Discovered %d patterns for %s", len(result.Patterns), rm.root)
		for _, pattern := range result.Patterns {
			ranked = append(ranked, minedPattern{miner: rm, pattern: pattern, density: patternDensity(result.Metadata[pattern])})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].density > ranked[j].density })
	// Loaded rules come after the rules mined from this input, which fit it
	// best. Each rule is tried under every root before the next one.
	for _, labels := range m.rules {
		for _, rm := range m.miners {
			if pattern := labels + "." + rm.root; !rm.mined(pattern) {
				ranked = append(ranked, minedPattern{miner: rm, pattern: pattern})
			}
		}
	}

	// Mined patterns regenerate mostly inputs, so skip them before they use
	// this source's interleave turns, not only later in generate.
	seen := make(map[string]struct{}, len(m.Options.Domains))
	for _, domain := range m.Options.Domains {
		if host, err := inputHost(domain); err == nil {
			seen[host] = struct{}{}
		}
	}
	for _, mp := range ranked {
		for _, subdomain := range mp.miner.miner.GenerateFromPatternsWithContext(ctx, []string{mp.pattern}) {
			key := strings.ToLower(subdomain)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			select {
			case <-ctx.Done():
				return false
			case results <- subdomain:
			}
		}
	}
	return ctx.Err() == nil
}

// patternInputs is the inputs the configured patterns apply to. Discover mode
// only mines, but its inputs may still be prepared for ai labels, so it
// returns none there.
func (m *Mutator) patternInputs() []*Input {
	if m.Options.Mode == "discover" {
		return nil
	}
	return m.Inputs
}

// emitPatterns expands each configured pattern across all inputs before
// moving to the next, so pattern order is output order.
func (m *Mutator) emitPatterns(ctx context.Context, results chan<- string) bool {
	for _, pattern := range m.Options.Patterns {
		for _, v := range m.patternInputs() {
			if ctx.Err() != nil {
				return false
			}
			varMap := getSampleMap(v.GetMap(), m.Options.Payloads)
			if err := checkMissing(pattern, varMap); err != nil {
				gologger.Warning().Msgf("%v : failed to evaluate pattern %v. skipping", err.Error(), pattern)
				continue
			}
			m.clusterBomb(ctx, Replace(pattern, v.GetMap()), results)
		}
	}
	return ctx.Err() == nil
}

func patternDensity(meta map[string]interface{}) float64 {
	size, nwords := metaNumber(meta["cluster_size"]), metaNumber(meta["nwords"])
	if size <= 0 || nwords <= 0 {
		return 0
	}
	return size / nwords
}

// metaNumber reads a numeric metadata value; the miner stores both int and int64.
func metaNumber(v interface{}) float64 {
	switch n := v.(type) {
	case int:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}
