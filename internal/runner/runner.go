package runner

import (
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/projectdiscovery/goflags"
	"github.com/projectdiscovery/gologger"
	"github.com/projectdiscovery/gologger/levels"
	fileutil "github.com/projectdiscovery/utils/file"
	updateutils "github.com/projectdiscovery/utils/update"
)

type Options struct {
	Domains            goflags.StringSlice // Subdomains to use as base
	Exclude            goflags.StringSlice // Names never emitted
	Patterns           goflags.StringSlice // Input Patterns
	Payloads           map[string][]string // Input Payloads/WordLists
	Output             string
	Config             string
	PermutationConfig  string
	Estimate           bool
	JSONL              bool
	DisableUpdateCheck bool
	Verbose            bool
	Silent             bool
	Enrich             bool
	Limit              int
	MaxSize            int
	Mode             string
	MinDistance      int
	MaxDistance      int
	PatternThreshold int
	QualityRatio     int
	NgramsLimit      int
	SaveRules        string
	LoadRules        goflags.StringSlice
	AI               bool
	AIProvider       string
	AIModel          string
	AIBaseURL        string
	AIWords          int
	// internal/unexported fields
	wordlists goflags.RuntimeMap
}

func ParseFlags() *Options {
	var maxFileSize goflags.Size
	opts := &Options{}
	flagSet := goflags.NewFlagSet()
	flagSet.SetDescription(`Fast and customizable subdomain wordlist generator using DSL.`)

	flagSet.CreateGroup("input", "Input",
		flagSet.StringSliceVarP(&opts.Domains, "list", "l", nil, "subdomains to use when creating permutations (stdin, comma-separated, file)", goflags.FileCommaSeparatedStringSliceOptions),
		flagSet.StringSliceVarP(&opts.Patterns, "pattern", "p", nil, "custom permutation patterns input to generate (comma-separated, file)", goflags.FileCommaSeparatedStringSliceOptions),
		flagSet.StringSliceVarP(&opts.Exclude, "exclude", "ex", nil, "names to never output, e.g. already resolved or tried (comma-separated, file)", goflags.FileCommaSeparatedStringSliceOptions),
		flagSet.RuntimeMapVarP(&opts.wordlists, "payload", "pp", nil, "custom payload pattern input to replace/use in key=value format (-pp 'word=words.txt')"),
	)

	flagSet.CreateGroup("output", "Output",
		flagSet.BoolVarP(&opts.Estimate, "estimate", "es", false, "estimate permutation count without generating payloads (excludes mined names)"),
		flagSet.StringVarP(&opts.Output, "output", "o", "", "output file to write altered subdomain list"),
		flagSet.SizeVarP(&maxFileSize, "max-size", "ms", "", "Max export data size (kb, mb, gb, tb) (default mb)"),
		flagSet.BoolVarP(&opts.JSONL, "jsonl", "j", false, "write output in JSONL format, with each name's root domain and source"),
		flagSet.BoolVarP(&opts.Verbose, "verbose", "v", false, "display verbose output"),
		flagSet.BoolVar(&opts.Silent, "silent", false, "display results only"),
		flagSet.CallbackVar(printVersion, "version", "display alterx version"),
	)

	flagSet.CreateGroup("config", "Config",
		flagSet.StringVar(&opts.Config, "config", "", `alterx cli config file (default '$HOME/.config/alterx/config.yaml')`),
		flagSet.BoolVarP(&opts.Enrich, "enrich", "en", false, "enrich wordlist by extracting words from input"),
		flagSet.StringVar(&opts.PermutationConfig, "ac", "", fmt.Sprintf(`alterx permutation config file (default '$HOME/.config/alterx/permutation_%v.yaml')`, version)),
		flagSet.IntVar(&opts.Limit, "limit", 0, "limit the number of results to return (default 0)"),
	)

	flagSet.CreateGroup("pattern-mining", "Pattern Mining",
		flagSet.StringVarP(&opts.Mode, "mode", "m", "both", "pattern mode: 'both' (default and mined patterns), 'default' (user/default patterns only), 'discover' (mined only)"),
		flagSet.IntVar(&opts.MinDistance, "min-distance", 2, "minimum levenshtein distance for clustering"),
		flagSet.IntVar(&opts.MaxDistance, "max-distance", 10, "maximum levenshtein distance for clustering"),
		flagSet.IntVar(&opts.PatternThreshold, "pattern-threshold", 500, "pattern threshold for filtering low-quality patterns"),
		flagSet.IntVar(&opts.QualityRatio, "quality-ratio", 25, "pattern quality ratio threshold (synthetic/observed ratio)"),
		flagSet.IntVar(&opts.NgramsLimit, "ngrams-limit", 0, "limit number of n-grams to process (0 = no limit)"),
		flagSet.StringVar(&opts.SaveRules, "save-rules", "", "save discovered patterns and metadata to JSON file (only works with discover/both modes)"),
		flagSet.StringSliceVar(&opts.LoadRules, "load-rules", nil, "try patterns saved with -save-rules under every root of the input (comma-separated)", goflags.CommaSeparatedStringSliceOptions),
	)

	flagSet.CreateGroup("ai", "AI",
		flagSet.BoolVar(&opts.AI, "ai", false, "try llm suggested words as labels under each suffix (sends input subdomains to the provider)"),
		flagSet.StringVarP(&opts.AIProvider, "ai-provider", "aip", "", "llm provider (openai, anthropic, ollama, openrouter, groq, together, ...)"),
		flagSet.StringVarP(&opts.AIModel, "ai-model", "aim", "", "llm model name"),
		flagSet.StringVarP(&opts.AIBaseURL, "ai-base-url", "aiu", "", "custom endpoint url (openai-compatible unless -ai-provider is anthropic)"),
		flagSet.IntVarP(&opts.AIWords, "ai-words", "aiw", 100, "maximum number of llm suggested words"),
	)

	flagSet.CreateGroup("update", "Update",
		flagSet.CallbackVarP(GetUpdateCallback(), "update", "up", "update alterx to latest version"),
		flagSet.BoolVarP(&opts.DisableUpdateCheck, "disable-update-check", "duc", false, "disable automatic alterx update check"),
	)

	if err := flagSet.Parse(); err != nil {
		gologger.Fatal().Msgf("Could not read flags: %s\n", err)
	}

	if opts.Config != "" {
		if err := flagSet.MergeConfigFile(opts.Config); err != nil {
			gologger.Error().Msgf("failed to read config file got %v", err)
		}
	}

	if opts.Silent {
		gologger.DefaultLogger.SetMaxLevel(levels.LevelSilent)
	} else if opts.Verbose {
		gologger.DefaultLogger.SetMaxLevel(levels.LevelVerbose)
	}
	showBanner()

	if !opts.DisableUpdateCheck {
		latestVersion, err := updateutils.GetToolVersionCallback("alterx", version)()
		if err != nil {
			if opts.Verbose {
				gologger.Error().Msgf("alterx version check failed: %v", err.Error())
			}
		} else {
			gologger.Info().Msgf("Current alterx version %v %v", version, updateutils.GetVersionDescription(version, latestVersion))
		}
	}

	opts.MaxSize = math.MaxInt
	if maxFileSize > 0 {
		opts.MaxSize = int(maxFileSize)
	}

	opts.Payloads = map[string][]string{}
	for k, v := range opts.wordlists.AsMap() {
		value, ok := v.(string)
		if !ok {
			continue
		}
		if fileutil.FileExists(value) {
			bin, err := os.ReadFile(value)
			if err != nil {
				gologger.Error().Msgf("failed to read wordlist %v got %v", value, err)
				continue
			}
			wordlist := strings.Fields(string(bin))
			opts.Payloads[k] = wordlist
		} else {
			opts.Payloads[k] = []string{value}
		}
	}

	// Use stdin only when no domains were loaded from flags or config.
	if len(opts.Domains) == 0 && fileutil.HasStdin() {
		bin, err := io.ReadAll(os.Stdin)
		if err != nil {
			gologger.Error().Msgf("failed to read input from stdin got %v", err)
		}
		opts.Domains = strings.Fields(string(bin))
	}

	// TODO: replace Options.Domains with Input String Channel
	if len(opts.Domains) == 0 {
		gologger.Fatal().Msgf("alterx: no input found")
	}

	return opts
}

func printVersion() {
	gologger.Info().Msgf("Current version: %s", version)
	os.Exit(0)
}
