package llm

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// span is a part of the brief, counted in characters.
type span struct{ start, end int }

func (s span) join(other span) span {
	return span{min(s.start, other.start), max(s.end, other.end)}
}

func (s span) contains(other span) bool {
	return s.start <= other.start && other.end <= s.end
}

// text is a brief prepared for matching. The folded copy has exactly one ASCII
// letter per character, so a match in it also points at the original words.
type text struct {
	original []rune
	folded   string
	// free is the folded copy with everything that is already understood
	// blanked out, so that nothing is matched twice.
	free []byte
}

const blank = '|'

func newText(brief string) *text {
	original := []rune(brief)
	folded := make([]byte, len(original))
	for i, r := range original {
		folded[i] = fold(r)
	}
	return &text{original: original, folded: string(folded), free: folded}
}

var foldedLetters = map[rune]byte{
	'ç': 'c', 'ğ': 'g', 'ı': 'i', 'ö': 'o', 'ş': 's', 'ü': 'u', 'â': 'a', 'î': 'i', 'û': 'u',
	'Ç': 'c', 'Ğ': 'g', 'İ': 'i', 'Ö': 'o', 'Ş': 's', 'Ü': 'u', 'Â': 'a', 'Î': 'i', 'Û': 'u',
	'’': '\'', '‘': '\'', '´': '\'', '`': '\'', '–': '-', '—': '-', '₺': '#',
}

// fold makes "İSTANBUL", "Istanbul" and "istanbul" equal, because many people
// type Turkish without Turkish letters.
func fold(r rune) byte {
	if b, ok := foldedLetters[r]; ok {
		return b
	}
	switch {
	case r >= 'A' && r <= 'Z':
		return byte(r - 'A' + 'a')
	case r == blank:
		return '~'
	case r < unicode.MaxASCII:
		return byte(r)
	case unicode.IsSpace(r):
		return ' '
	case unicode.IsLetter(r) || unicode.IsDigit(r):
		return 'x' // Still a word, so it can be reported.
	}
	return '~'
}

func (t *text) quote(s span) string {
	return strings.TrimSpace(string(t.original[s.start:s.end]))
}

// onlySpace reports whether nothing but white space separates two parts.
func (t *text) onlySpace(from, to int) bool {
	return from <= to && strings.TrimSpace(t.folded[from:to]) == ""
}

// match is one place where a phrase was found.
type match struct {
	span
	text   string
	groups map[string]string
	spans  map[string]span
}

// find returns where a phrase is, without marking it as understood.
func (t *text) find(re *regexp.Regexp, in span) []match {
	var found []match
	free := string(t.free[in.start:in.end])
	for _, at := range re.FindAllStringSubmatchIndex(free, -1) {
		m := match{span: span{in.start + at[0], in.start + at[1]}, text: free[at[0]:at[1]],
			groups: map[string]string{}, spans: map[string]span{}}
		for i, name := range re.SubexpNames() {
			if name != "" && at[2*i] >= 0 {
				m.groups[name] = free[at[2*i]:at[2*i+1]]
				m.spans[name] = span{in.start + at[2*i], in.start + at[2*i+1]}
			}
		}
		found = append(found, m)
	}
	return found
}

// take finds a phrase and marks it as understood.
func (t *text) take(re *regexp.Regexp, in span) []match {
	found := t.find(re, in)
	for _, m := range found {
		t.use(m.span)
	}
	return found
}

func (t *text) use(s span) {
	for i := s.start; i < s.end; i++ {
		t.free[i] = blank
	}
}

// sentences splits the brief, because a time window only covers its own
// sentence. A single line break can be in the middle of one.
func (t *text) sentences() []span {
	var all []span
	start := 0
	cut := func(end int) {
		if strings.TrimSpace(t.folded[start:end]) != "" {
			all = append(all, span{start, end})
		}
		start = end
	}
	for i := range len(t.folded) {
		rest := t.folded[i+1:]
		switch t.folded[i] {
		case '.', '!', '?', ';':
			if rest == "" || rest[0] == ' ' || rest[0] == '\n' || rest[0] == '\t' {
				cut(i + 1)
			}
		case '\n':
			if next := strings.TrimLeft(rest, " \t"); next == "" || strings.ContainsRune("\n-*~", rune(next[0])) {
				cut(i + 1)
			}
		}
	}
	cut(len(t.folded))
	return all
}

const numberWord = `(?:bir|iki|uc|dort|bes|alti|yedi|sekiz|dokuz|on|yirmi|otuz|kirk|elli|altmis|yetmis|seksen|doksan|yuz|bin|` +
	`one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|fifteen|twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety|hundred|thousand)`

const number = `(?:\d+(?:[.,]\d+)*(?:\s*(?:bin|thousand|k)\b)?|` + numberWord + `(?:[\s-]+` + numberWord + `)*)`

var numberValues = map[string]int64{
	"bir": 1, "iki": 2, "uc": 3, "dort": 4, "bes": 5, "alti": 6, "yedi": 7, "sekiz": 8, "dokuz": 9, "on": 10,
	"yirmi": 20, "otuz": 30, "kirk": 40, "elli": 50, "altmis": 60, "yetmis": 70, "seksen": 80, "doksan": 90,
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "fifteen": 15, "twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60,
	"seventy": 70, "eighty": 80, "ninety": 90,
}

var (
	numberPart = regexp.MustCompile(`\d+(?:[.,]\d+)*|[a-z]+`)
	grouped    = regexp.MustCompile(`^\d{1,3}(?:[.,]\d{3})+$`)
)

// parseNumber reads "5.000", "5 bin", "otuz" and "twenty-one". It refuses
// fractions and numbers that are too large.
func parseNumber(s string) (int64, bool) {
	var total, current int64
	for _, part := range numberPart.FindAllString(s, -1) {
		switch part {
		case "yuz", "hundred":
			current = max(current, 1) * 100
		case "bin", "thousand", "k":
			total, current = total+max(current, 1)*1000, 0
		default:
			value, ok := numberValues[part]
			if !ok {
				if grouped.MatchString(part) {
					part = strings.NewReplacer(".", "", ",", "").Replace(part)
				}
				var err error
				if value, err = strconv.ParseInt(part, 10, 32); err != nil {
					return 0, false
				}
			}
			current += value
		}
	}
	return total + current, true
}
