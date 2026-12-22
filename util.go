package alterx

import (
	"fmt"
	"regexp"
	"strings"
	"unsafe"

	"github.com/projectdiscovery/alterx/internal/patternmining"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

var varRegex = regexp.MustCompile(`\{\{([a-zA-Z0-9]+)\}\}`)

// anyTagRegex matches every {{...}} tag, including names varRegex does not accept
// (underscores, dashes, spaces), so a typo cannot slip past placeholder validation.
var anyTagRegex = regexp.MustCompile(`\{\{([^{}]+)\}\}`)

// multiLevelVar matches the advanced {{subN}} placeholders, where N is a subdomain level.
var multiLevelVar = regexp.MustCompile(`^sub[0-9]+$`)

// returns no of variables present in statement
func getVarCount(data string) int {
	return len(varRegex.FindAllStringSubmatch(data, -1))
}

// returns names of all variables
func getAllVars(data string) []string {
	var values []string
	for _, v := range varRegex.FindAllStringSubmatch(data, -1) {
		if len(v) >= 2 {
			values = append(values, v[1])
		}
	}
	return values
}

// getSampleMap returns a sample map containing input variables and payload variable
func getSampleMap(inputVars map[string]interface{}, payloadVars map[string][]string) map[string]interface{} {
	sMap := map[string]interface{}{}
	for k, v := range inputVars {
		sMap[k] = v
	}
	for k, v := range payloadVars {
		if k != "" && len(v) > 0 {
			sMap[k] = "temp"
		}
	}
	return sMap
}

// checkMissing checks if all variables/placeholders are successfully replaced
// if not error is thrown with description
func checkMissing(template string, data map[string]interface{}) error {
	got := Replace(template, data)
	if res := varRegex.FindAllString(got, -1); len(res) > 0 {
		return fmt.Errorf("values of `%v` variables not found", strings.Join(res, ","))
	}
	return nil
}

// TODO: add this to utils
// unsafeToBytes converts a string to byte slice and does it with
// zero allocations.
//
// Reference - https://stackoverflow.com/questions/59209493/how-to-use-unsafe-get-a-byte-slice-from-a-string-without-memory-copy
func unsafeToBytes(data string) []byte {
	return unsafe.Slice(unsafe.StringData(data), len(data))
}

// The public suffix table holds IDNA ASCII labels, so names under a Unicode
// suffix such as 公司.cn are looked up in their ASCII form. Both helpers return
// the matching labels of the name itself, keeping its own form.

// registrableDomain is publicsuffix.EffectiveTLDPlusOne for Unicode names too.
func registrableDomain(name string) (string, error) {
	return lastLabelsOf(name, publicsuffix.EffectiveTLDPlusOne)
}

// publicSuffix is publicsuffix.PublicSuffix for Unicode names too.
func publicSuffix(name string) string {
	suffix, _ := lastLabelsOf(name, func(ascii string) (string, error) {
		suffix, _ := publicsuffix.PublicSuffix(ascii)
		return suffix, nil
	})
	return suffix
}

func lastLabelsOf(name string, lookup func(string) (string, error)) (string, error) {
	ascii, err := idna.Punycode.ToASCII(name)
	if err != nil || ascii == name {
		return lookup(name)
	}
	found, err := lookup(ascii)
	if err != nil || found == "" {
		return found, err
	}
	labels := strings.Split(name, ".")
	n := strings.Count(found, ".") + 1
	return strings.Join(labels[len(labels)-n:], "."), nil
}

// groupByRootDomain groups non-empty domains by their registrable root domain.
// Roots are returned in first-seen order so output stays deterministic.
// Domains without a registrable root, such as localhost, are returned as
// skipped so they can still feed default patterns.
func groupByRootDomain(domains []string) (roots []string, groups map[string][]string, skipped []string) {
	groups = map[string][]string{}
	for _, domain := range domains {
		if strings.TrimSpace(domain) == "" {
			continue
		}
		// Mine the host, so a URL or host:port input does not come back as a
		// guessed name.
		host, err := inputHost(domain)
		if err != nil {
			skipped = append(skipped, domain)
			continue
		}
		root, err := registrableDomain(host)
		if err != nil || root == "" {
			skipped = append(skipped, domain)
			continue
		}
		if _, ok := groups[root]; !ok {
			roots = append(roots, root)
		}
		groups[root] = append(groups[root], host)
	}
	return roots, groups, skipped
}

// ruleLabels returns the part of a saved rule left of its root domain, so the
// rule can be tried under other roots. Every saved rule ends with its root as
// literal text, so the root is the registrable domain of that text.
func ruleLabels(rule string) (string, bool) {
	tail := strings.TrimPrefix(rule[strings.LastIndexAny(rule, `()[]{}|?*+\`)+1:], ".")
	root, err := registrableDomain(tail)
	if err != nil || !strings.HasSuffix(rule, "."+root) {
		return "", false
	}
	labels := strings.TrimSuffix(rule, "."+root)
	if labels == "" {
		return "", false
	}
	if !patternmining.ValidPattern(labels) {
		return "", false
	}
	return labels, true
}
