package codescript

import (
	"math"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	rankK1              = 1.2
	rankB               = 0.75
	rankNameWeight      = 3.0
	rankNamespaceWeight = 0.5
)

var rankStopWords = map[string]struct{}{
	"a": {}, "an": {}, "and": {}, "are": {}, "as": {}, "at": {}, "be": {}, "by": {},
	"for": {}, "from": {}, "in": {}, "is": {}, "it": {}, "of": {}, "on": {}, "or": {},
	"that": {}, "the": {}, "this": {}, "to": {}, "with": {},
}

type searchDoc struct {
	name          string
	text          string
	namespaceText string
}

type indexedDoc struct {
	name           string
	nameTerms      map[string]struct{}
	localNameTerms []string
	textCounts     map[string]int
	textLength     int
	namespaceTerms map[string]struct{}
}

// rankAPI returns up to limit tool names, best first, using the api() BM25 rules.
func rankAPI(query string, docs []searchDoc, limit int) []string {
	queryTerms := uniqueTerms(tokenizeAPI(query))
	if len(queryTerms) == 0 || len(docs) == 0 || limit <= 0 {
		return nil
	}
	indexed := make([]indexedDoc, len(docs))
	totalLen := 0
	for i, doc := range docs {
		indexed[i] = indexDoc(doc)
		totalLen += indexed[i].textLength
	}
	avg := float64(totalLen) / float64(len(docs))
	if avg == 0 {
		avg = 1
	}
	idf := map[string]float64{}
	for _, term := range queryTerms {
		df := 0
		for _, doc := range indexed {
			if _, ok := doc.nameTerms[term]; ok {
				df++
				continue
			}
			if doc.textCounts[term] > 0 {
				df++
				continue
			}
			if _, ok := doc.namespaceTerms[term]; ok {
				df++
			}
		}
		n := float64(len(docs))
		idf[term] = math.Log(1 + (n-float64(df)+0.5)/(float64(df)+0.5))
	}
	fullNameBonus := 0.0
	for _, v := range idf {
		fullNameBonus += v
	}
	exactQuery := normalizeRankName(query)
	type match struct {
		name    string
		score   float64
		covered int
		exact   bool
		idx     int
	}
	var matches []match
	for i, doc := range indexed {
		normLen := rankK1 * (1 - rankB + (rankB*float64(doc.textLength))/avg)
		score := 0.0
		covered := 0
		for _, term := range queryTerms {
			count := doc.textCounts[term]
			weight := 0.0
			if _, ok := doc.nameTerms[term]; ok {
				weight += rankNameWeight
			}
			if _, ok := doc.namespaceTerms[term]; ok {
				weight += rankNamespaceWeight
			}
			weight += (float64(count) * (rankK1 + 1)) / (float64(count) + normLen)
			if weight > 0 {
				covered++
			}
			score += idf[term] * weight
		}
		if score == 0 {
			continue
		}
		if len(doc.localNameTerms) > 0 && allTermsPresent(doc.localNameTerms, queryTerms) {
			score += fullNameBonus
		}
		matches = append(matches, match{
			name:    doc.name,
			score:   score,
			covered: covered,
			exact:   isExactNameQuery(exactQuery, doc.name),
			idx:     i,
		})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].exact != matches[j].exact {
			return matches[i].exact
		}
		if matches[i].covered != matches[j].covered {
			return matches[i].covered > matches[j].covered
		}
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].idx < matches[j].idx
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]string, len(matches))
	for i, m := range matches {
		out[i] = m.name
	}
	return out
}

func indexDoc(doc searchDoc) indexedDoc {
	textCounts := map[string]int{}
	for _, term := range tokenizeAPI(doc.text) {
		textCounts[term]++
	}
	length := 0
	for _, n := range textCounts {
		length += n
	}
	nameTerms := map[string]struct{}{}
	for _, term := range tokenizeAPI(doc.name) {
		nameTerms[term] = struct{}{}
	}
	nsTerms := map[string]struct{}{}
	for _, term := range tokenizeAPI(doc.namespaceText) {
		nsTerms[term] = struct{}{}
	}
	segments := strings.Split(doc.name, "__")
	local := uniqueTermList(tokenizeAPI(segments[len(segments)-1]))
	return indexedDoc{
		name:           doc.name,
		nameTerms:      nameTerms,
		localNameTerms: local,
		textCounts:     textCounts,
		textLength:     length,
		namespaceTerms: nsTerms,
	}
}

func tokenizeAPI(text string) []string {
	normalized := splitCamelAPI(norm.NFC.String(text))
	normalized = strings.ToLower(normalized)
	var words []string
	if asciiOnly(normalized) {
		words = strings.FieldsFunc(normalized, func(r rune) bool {
			return r < 'a' || r > 'z' && (r < '0' || r > '9')
		})
	} else {
		words = splitUnicodeWords(normalized)
	}
	out := make([]string, 0, len(words))
	for _, word := range words {
		if word == "" {
			continue
		}
		if _, stop := rankStopWords[word]; stop {
			continue
		}
		if asciiWord(word) {
			word = stemAPI(word)
		}
		out = append(out, word)
	}
	return out
}

func splitCamelAPI(text string) string {
	runes := []rune(text)
	var b strings.Builder
	for i, r := range runes {
		if i > 0 && camelBoundary(runes, i) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func camelBoundary(runes []rune, i int) bool {
	prev, cur := runes[i-1], runes[i]
	if unicode.IsLower(prev) && unicode.IsUpper(cur) {
		return true
	}
	if unicode.IsDigit(prev) && unicode.IsUpper(cur) {
		return true
	}
	if unicode.IsUpper(prev) && unicode.IsUpper(cur) && i+1 < len(runes) && unicode.IsLower(runes[i+1]) {
		return true
	}
	return false
}

func asciiOnly(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

func asciiWord(s string) bool {
	for _, r := range s {
		if r < 'a' || r > 'z' {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return s != ""
}

func splitUnicodeWords(text string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		out = append(out, b.String())
		b.Reset()
	}
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) || unicode.Is(unicode.Thai, r):
			flush()
			out = append(out, string(r))
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			b.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	return out
}

func stemAPI(term string) string {
	if len(term) > 4 && strings.HasSuffix(term, "ies") {
		return term[:len(term)-3] + "y"
	}
	if len(term) > 4 && (strings.HasSuffix(term, "ches") || strings.HasSuffix(term, "shes") || strings.HasSuffix(term, "sses") || strings.HasSuffix(term, "xes") || strings.HasSuffix(term, "zes")) {
		return term[:len(term)-2]
	}
	if len(term) > 3 && strings.HasSuffix(term, "s") && !strings.HasSuffix(term, "ss") {
		return term[:len(term)-1]
	}
	return term
}

func uniqueTerms(terms []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, term := range terms {
		if _, ok := seen[term]; ok {
			continue
		}
		seen[term] = struct{}{}
		out = append(out, term)
	}
	return out
}

func uniqueTermList(terms []string) []string {
	return uniqueTerms(terms)
}

func allTermsPresent(need, have []string) bool {
	set := map[string]struct{}{}
	for _, term := range have {
		set[term] = struct{}{}
	}
	for _, term := range need {
		if _, ok := set[term]; !ok {
			return false
		}
	}
	return true
}

func normalizeRankName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '$' {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	return b.String()
}

func isExactNameQuery(query, name string) bool {
	normalized := normalizeRankName(name)
	return normalized == query || strings.HasSuffix(normalized, "__"+query)
}

func toolSearchText(t Tool) string {
	parts := []string{t.Description}
	schemaText(t.Schema, t.Schema, &parts, map[string]struct{}{})
	var kept []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " ")
}
