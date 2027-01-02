package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"golang.org/x/text/language"
)

// The variants that x/text knows, which it has no list of.
var languageVariants = strings.Fields(`
1606nict 1694acad 1901 1959acad 1994 1996 abl1943 akuapem alalc97 aluku ao1990 aranes arevela arevmda arkaika asante
auvern baku1926 balanka barla basiceng bauddha bciav bcizbl biscayan biske bohoric boont bornholm cisaup colb1945
cornu creiss dajnko ekavsk emodeng fonipa fonkirsh fonnapa fonupa fonxsamp gallo gascon grclass grital grmistr
hepburn heploc hognorsk hsistemo ijekavsk itihasa ivanchov jauer jyutping kkcor kociewie kscor laukika lemosin
lengadoc lipaw ltg1929 ltg2007 luna1918 metelko monoton ndyuka nedis newfound nicard njiva nulik osojs oxendict
pahawh2 pahawh3 pahawh4 pamaka peano petr1708 pinyin polyton provenc puter rigik rozaj rumgr scotland scouse simple
solba sotav spanglis surmiran sursilv sutsilv synnejyl tarask tongyong tunumiit uccor ucrcor ulster unifon vaidika
valencia vallader vecdruka vivaraup wadegile xsistemo
`)

// The codes that x/text knows. The file has one line for each two letters
// with the third letters of each language, then the codes that have another
// one, and then the scripts, the regions, the variants, and the old tags that
// have an answer of their own.
func TestTheRecordedLanguagesAreCurrent(t *testing.T) {
	const letters = "abcdefghijklmnopqrstuvwxyz"
	var languages, others, scripts, regions, olds strings.Builder
	code := func(text string) bool {
		base := canonicalLanguage(text)
		if base == "" {
			return false
		}
		if base != text {
			fmt.Fprintf(&others, "%s %s\n", text, base)
		}
		return true
	}
	for _, a := range letters {
		for _, b := range letters {
			two := string(a) + string(b)
			languages.WriteString(two)
			if code(two) {
				languages.WriteByte('.')
			}
			for _, c := range letters {
				if code(two + string(c)) {
					languages.WriteRune(c)
				}
			}
			languages.WriteByte('\n')
			if _, err := language.Parse("en-" + two); err == nil {
				fmt.Fprintf(&regions, "%s\n", two)
			}
			for _, c := range letters {
				// Without the script, three letters are another language.
				if _, err := language.Parse("en-latn-" + two + string(c)); err == nil {
					fmt.Fprintf(&regions, "%s%c\n", two, c)
				}
				for _, d := range letters {
					script := two + string(c) + string(d)
					if _, err := language.Parse("en-" + script); err == nil {
						fmt.Fprintf(&scripts, "%s\n", script)
					}
				}
			}
		}
	}
	for number := range 1000 {
		if _, err := language.Parse(fmt.Sprintf("en-%03d", number)); err == nil {
			fmt.Fprintf(&regions, "%03d\n", number)
		}
	}
	for _, variant := range languageVariants {
		if _, err := language.ParseVariant(variant); err != nil {
			t.Errorf("%s: %v", variant, err)
		}
	}
	for _, old := range oldLanguageTags {
		if base := canonicalLanguage(old); base != "" {
			fmt.Fprintf(&olds, "%s %s\n", old, base)
		}
	}
	keepFile(t, "language/languages.txt", []byte(languages.String()))
	keepFile(t, "language/others.txt", []byte(others.String()))
	keepFile(t, "language/scripts.txt", []byte(scripts.String()))
	keepFile(t, "language/regions.txt", []byte(regions.String()))
	keepFile(t, "language/variants.txt", []byte(strings.Join(languageVariants, "\n")+"\n"))
	keepFile(t, "language/old-tags.txt", []byte(olds.String()))
}

var oldLanguageTags = []string{
	"art-lojban", "i-ami", "i-bnn", "i-hak", "i-klingon", "i-lux", "i-navajo", "i-pwn", "i-tao", "i-tay", "i-tsu",
	"no-bok", "no-nyn", "sgn-be-fr", "sgn-be-nl", "sgn-ch-de", "zh-guoyu", "zh-hakka", "zh-min-nan", "zh-xiang",
	"cel-gaulish", "en-gb-oed", "i-default", "i-enochian", "i-mingo", "zh-min", "root", "en-us-posix",
}

func TestTheRecordedTagsAreCurrent(t *testing.T) {
	type answer struct {
		Tag  string `json:"tag"`
		Base string `json:"base"`
	}
	tags := append([]string{
		"", "und", "UND", "en", "EN", "eng", "Eng", "en-US", "en_US", "en_us", "en-us-posix", "fre", "fra", "pt-BR", "zh-Hans", "zh-Hant-TW",
		"chi", "fil", "not a language", "english", "English", "iw", "heb", "in", "ji", "mo", "sh", "sr-Latn", "tl", "no", "nb", "nn", "cmn", "zh-yue",
		"zh-cmn-Hans", "yue", "es-419", "es-41", "mul", "zxx", "mis", "qaa", "qad", "xx", "xxx", "x-klingon", "en-x-forced", "en-", "-en", "en--US",
		"en-US-", "en-USA", "eng-usa", "en-Latn-US-oxendict", "de-1996", "de-1901-1996", "sl-rozaj-biske-1994", "en-u-ca-gregory", "en-t-de",
		"en-a-bbb-x-c", "en-1", "e", "x", "x-", "i-nothing", "ger ", " ger", "ger\n", "de\x00", "日本", "jpn", "jp", "ja-JP", "kor", "a\u212a", "\u212aor",
		"en-und", "zh-und", "und-US", "und-zh", "en-zzz", "en-ZZ", "en-Zzzz", "zh-yue-HK", "zh-yue-cmn", "aa-aaa-aab-aac", "en-gb-oed", "en-GB-scotland",
	}, oldLanguageTags...)
	random := recordedRandom("tags")
	for range generatedCases(150) {
		tags = append(tags, randomTag(random))
	}
	answers := make([]answer, len(tags))
	for at, tag := range tags {
		answers[at] = answer{Tag: tag, Base: canonicalLanguage(tag)}
	}
	keepCases(t, "language/tags.jsonl", answers)
}

func randomTag(random *rand.Rand) string {
	word := func(shortest, longest int) string {
		out := make([]byte, shortest+random.IntN(longest-shortest+1))
		for at := range out {
			out[at] = byte('a' + random.IntN(26))
		}
		return string(out)
	}
	parts := []string{oneOf(random, "en", "eng", "zh", "de", "pt", "sr", "und", word(2, 3))}
	if random.IntN(6) == 0 {
		parts = append(parts, oneOf(random, "yue", "cmn", word(3, 3)))
	}
	if random.IntN(3) == 0 {
		parts = append(parts, oneOf(random, "Latn", "Hant", "Hans", "cyrl", word(4, 4)))
	}
	if random.IntN(2) == 0 {
		parts = append(parts, oneOf(random, "US", "gb", "419", "001", "999", "USA", word(2, 2)))
	}
	for random.IntN(4) == 0 {
		parts = append(parts, oneOf(random, languageVariants...))
	}
	for random.IntN(4) == 0 {
		parts = append(parts, oneOf(random, "u-ca-gregory", "a-bb",
			"a-b", "x-a", "x-private-use", "1-abc", word(1, 9)))
	}
	tag := strings.Join(parts, oneOf(random, "-", "-", "-", "_"))
	if random.IntN(8) == 0 {
		tag = string(damaged(random, []byte(tag)))
	}
	return strings.ToValidUTF8(tag, "?")
}
