// Package alphabetic provides the precomputed conversion for AlphabeticIndex multilingual username sorting.
//
// Convert(name) -> (romaji, group):
//   - group is the grouping bucket (by the script of the first valid character): en / zh / ja / ru / th / # / ?;
//   - romaji is the in-group A-Z sort key (transliterated into Latin letters).
//
// The romanization engine (kana + pinyin + kagome tokenization + Russian transliteration) mirrors the implementations shared within the organization
// (Mosavi-Wallet-Service internal/i18n, Mosavi-Api-Service internal/service), keeping transliteration consistent across services.
// Han character attribution: if the name can be judged as Japanese (contains kana) -> ja (Japanese readings); otherwise default to zh (pinyin).
package alphabetic

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/gojp/kana"
	"github.com/ikawaha/kagome-dict/ipa"
	"github.com/ikawaha/kagome/v2/tokenizer"
	"github.com/mozillazg/go-pinyin"
)

// kagome IPA tokenizer: loading the IPA dictionary is heavy, so a package-level lazily loaded singleton is reused (the kagome tokenizer is concurrency-safe),
// avoiding a rebuild on every Convert / per-row backfill. It is only used for Japanese-reading transliteration (Han-character names containing kana); if construction fails it stays
// nil, and toRomaji degrades accordingly by returning the original name (best-effort, does not block the backfill).
var (
	jpTokenizerOnce sync.Once
	jpTokenizer     *tokenizer.Tokenizer
)

func japaneseTokenizer() *tokenizer.Tokenizer {
	jpTokenizerOnce.Do(func() {
		if t, err := tokenizer.New(ipa.Dict(), tokenizer.OmitBosEos()); err == nil {
			jpTokenizer = t
		}
	})
	return jpTokenizer
}

// Grouping bucket codes (script level). The fixed group order is maintained by the sorting layer; this package only produces the codes.
const (
	GroupEn    = "en" // Latin letters (English / Malay and other Latin-script languages)
	GroupZh    = "zh" // Han characters by default (Simplified and Traditional not distinguished)
	GroupJa    = "ja" // kana, or Han-character names containing kana that can be judged as Japanese
	GroupRu    = "ru" // Cyrillic (Russian)
	GroupTh    = "th" // Thai
	GroupDigit = "#"  // digits
	GroupOther = "?"  // symbols / emoji / no valid character
)

// GroupOrder is the second-layer fixed language group order; `#` / `?` are placed last by the fixed large value fallback of groupRank.
// The sorting layer (the repo SQL sort key and the Go-side subset sort) shares this slice, to avoid the group order drifting between two definitions;
// new languages added later are simply appended in the order added (no schema change, existing ones are not reordered).
var GroupOrder = []string{GroupEn, GroupZh, GroupJa, GroupRu, GroupTh}

// groupRank maps the fixed group order -> a 2-digit fixed-width rank (en='01' ... th='05', `#`='98', `?`='99', unknown='97'),
// the fixed width guarantees string lexicographic order == inter-group display order; same convention as the SQL groupRankCaseSQL.
func groupRank(group string) string {
	for i, g := range GroupOrder {
		if g == group {
			return fmt.Sprintf("%02d", i+1)
		}
	}
	switch group {
	case GroupDigit:
		return "98"
	case GroupOther:
		return "99"
	default:
		return "97"
	}
}

// SortKey generates a comparable string isomorphic to the API-018/024 SQL sort key, so that Go-side subset sorting
// (e.g. assembleChannel) reuses the same total order, keeping the sort convention consistent across interfaces:
//
//	[roleRank] || fixed group order 2 digits || lower(romaji) || \x01 || original || \x01 || pubkey
//
// tie-break: in-group lower(romaji) (A-Z) -> original name by Unicode code point -> pubkey.
// original is the effective original name (COALESCE(alias, user name)); comparing by UTF-8 byte order equals code point order -- Go's
// string comparison is naturally byte order; on the SQL side COLLATE "C" aligns with it (see alphabeticSortKeySQL). "Name length (shorter first)"
// is naturally covered by comparing the original name by code point + the low-valued \x01 separator (the shorter prefix comes first; identical names have identical length and are not distinguished further). The "registration time" layer
// is omitted because the channel side has no user registration time source (not projected by the mv); same-name different users fall back to pubkey.
// The \x01 separator is lower than any visible character, keeping the romaji|original|pubkey boundaries clear; pubkey is absolutely unique, guaranteeing a strict total order.
func SortKey(roleRank int, group, romaji, original, pubkey string) string {
	return strconv.Itoa(roleRank) + groupRank(group) + strings.ToLower(romaji) + "\x01" + original + "\x01" + pubkey
}

// NormalizeLang normalizes the caller UI locale (e.g. "ja", "zh-Hans", "en-US") to a grouping bucket group code,
// used for the sort pin-to-top layer. If it cannot be recognized (including empty) it returns "" (no pinning). Simplified and Traditional both map to zh.
func NormalizeLang(locale string) string {
	if locale == "" {
		return ""
	}
	// Take the primary language subtag ("zh-Hans" -> "zh"), lowercase.
	primary := locale
	for i, r := range locale {
		if r == '-' || r == '_' {
			primary = locale[:i]
			break
		}
	}
	switch toLowerASCII(primary) {
	case "en", "ms": // Malay belongs to the Latin group en
		return GroupEn
	case "zh":
		return GroupZh
	case "ja", "jp":
		return GroupJa
	case "ru":
		return GroupRu
	case "th":
		return GroupTh
	default:
		return ""
	}
}

func toLowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// Convert computes a name's grouping bucket and in-group sort key.
func Convert(name string) (romaji, group string) {
	group, language := classify(name)
	romaji = toRomaji(name, language)
	return romaji, group
}

// classify determines the group: only the script of the first non-blank character counts; it also gives the language needed for romanization
// (ja -> "jp" uses Japanese readings, otherwise -> "" uses pinyin/pass-through). Han characters with kana -> ja, otherwise default zh.
func classify(name string) (group, language string) {
	hasKana := false
	for _, r := range name {
		if isHiraganaRune(r) || isKatakanaRune(r) {
			hasKana = true
			break
		}
	}
	for _, r := range name {
		if unicode.IsSpace(r) {
			continue
		}
		switch {
		case isHiraganaRune(r) || isKatakanaRune(r):
			return GroupJa, "jp"
		case isChinese(r):
			if hasKana {
				return GroupJa, "jp"
			}
			return GroupZh, ""
		case isRussian(r):
			return GroupRu, ""
		case isThai(r):
			return GroupTh, ""
		case isAsciiLetter(r) || isFullWidthLetter(r):
			return GroupEn, ""
		case unicode.IsDigit(r):
			return GroupDigit, ""
		default:
			return GroupOther, "" // the first valid character is a symbol / emoji
		}
	}
	return GroupOther, "" // all spaces / empty name
}

// toRomaji transliterates character by character into Latin letters, mirroring the shared engine. When language=="jp" Han characters use Japanese readings,
// otherwise Han characters use pinyin; kana, Russian, full-width and Latin are each transliterated; characters that cannot be transliterated are kept as is (sorting naturally places them after letters).
func toRomaji(word, language string) string {
	t := japaneseTokenizer()
	if t == nil {
		return word // tokenizer unavailable: degrade by returning the original name (best-effort, does not block the backfill)
	}
	args := pinyin.NewArgs()

	var parsed string
	var prevChar string
	for i, r := range word {
		if isSokuon(r) || isYouon(r) || isSmallKana(r) {
			if i == 0 {
				parsed += convertSmallKanaToNormalKana(r)
			} else if isSokuon(r) && len(prevChar) > 0 {
				parsed += string(prevChar[len(prevChar)-1])
			} else if isYouon(r) {
				parsed = handleYouon(parsed, prevChar, r)
			}
		} else {
			romaji := convertRune(r, language, args, t)
			parsed += romaji
			prevChar = romaji
		}
	}
	return parsed
}

// convertRune transliterates a single rune into Latin letters.
func convertRune(r rune, language string, args pinyin.Args, t *tokenizer.Tokenizer) string {
	switch {
	case isKatakanaRune(r) || isHiraganaRune(r):
		return kana.KanaToRomaji(string(r))
	case isChinese(r):
		if language == "jp" {
			return convertChineseToRomaji(r, t)
		}
		return getPinyinForChinese(string(r), args)
	case isRussian(r):
		if translit, ok := translitMap[r]; ok {
			return translit
		}
		return string(r)
	case isFullWidthLetter(r) || isFullWidthDigit(r):
		return convertFullWidthToHalfWidth(r)
	case isAsciiLetter(r):
		return string(r)
	default:
		return string(r) // keep the original character (spaces, symbols, Thai and other characters that cannot be transliterated)
	}
}

// convertChineseToRomaji transliterates Han characters by Japanese readings (kagome tokenization takes the reading, then converts to romaji).
func convertChineseToRomaji(r rune, t *tokenizer.Tokenizer) string {
	var romaji string
	for _, token := range t.Tokenize(string(r)) {
		if token.Class == tokenizer.DUMMY {
			continue
		}
		if features := token.Features(); len(features) > 7 {
			romaji += kana.KanaToRomaji(features[7])
		}
	}
	return romaji
}

// getPinyinForChinese transliterates Han characters by Mandarin pinyin.
func getPinyinForChinese(word string, args pinyin.Args) string {
	var out string
	for _, slice := range pinyin.Pinyin(word, args) {
		if len(slice) > 0 {
			out += slice[0]
		}
	}
	return out
}

// ---- kana sokuon / yoon / small kana handling (mirrors the shared engine) ----

func isSokuon(r rune) bool { return r == 'っ' || r == 'ッ' } // っ / ッ

func isYouon(r rune) bool {
	return r == 'ょ' || r == 'ゅ' || r == 'ゃ' || // ょ ゅ ゃ
		r == 'ョ' || r == 'ュ' || r == 'ャ' // ョ ュ ャ
}

func isSmallKana(r rune) bool {
	return r == 'ぁ' || r == 'ぃ' || r == 'ぅ' || r == 'ぇ' || r == 'ぉ' ||
		r == 'ァ' || r == 'ィ' || r == 'ゥ' || r == 'ェ' || r == 'ォ' ||
		isSokuon(r) || isYouon(r)
}

func convertSmallKanaToNormalKana(r rune) string {
	switch r {
	case 'ぁ', 'ァ':
		return "a"
	case 'ぃ', 'ィ':
		return "i"
	case 'ぅ', 'ゥ':
		return "u"
	case 'ぇ', 'ェ':
		return "e"
	case 'ぉ', 'ォ':
		return "o"
	case 'ゃ', 'ャ':
		return "ya"
	case 'ゅ', 'ュ':
		return "yu"
	case 'ょ', 'ョ':
		return "yo"
	case 'っ', 'ッ':
		return "tsu"
	default:
		return string(r)
	}
}

func handleYouon(parsed, prevChar string, r rune) string {
	if len(prevChar) > len(parsed) {
		return parsed
	}
	parsed = parsed[:len(parsed)-len(prevChar)]
	switch r {
	case 'ょ', 'ョ':
		parsed += prevChar + "yo"
	case 'ゅ', 'ュ':
		parsed += prevChar + "yu"
	case 'ゃ', 'ャ':
		parsed += prevChar + "ya"
	}
	return parsed
}

// ---- script detection ----

func isChinese(r rune) bool { return unicode.Is(unicode.Han, r) }

func isThai(r rune) bool { return unicode.Is(unicode.Thai, r) }

func isHiraganaRune(r rune) bool { return r >= '぀' && r <= 'ゟ' }

func isKatakanaRune(r rune) bool { return r >= '゠' && r <= 'ヿ' }

func isAsciiLetter(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
}

func isRussian(r rune) bool { return (r >= 'А' && r <= 'я') || r == 'Ё' || r == 'ё' }

func isFullWidthLetter(r rune) bool {
	return (r >= 'Ａ' && r <= 'Ｚ') || (r >= 'ａ' && r <= 'ｚ')
}

func isFullWidthDigit(r rune) bool { return r >= '０' && r <= '９' }

func convertFullWidthToHalfWidth(r rune) string {
	switch {
	case r >= '０' && r <= '９':
		return string(r - '０' + '0')
	case r >= 'Ａ' && r <= 'Ｚ':
		return string(r - 'Ａ' + 'A')
	case r >= 'ａ' && r <= 'ｚ':
		return string(r - 'ａ' + 'a')
	}
	return string(r)
}

// Russian letters -> Latin letter transliteration (mirrors the shared engine).
var translitMap = map[rune]string{
	'А': "A", 'а': "a", 'Б': "B", 'б': "b", 'В': "V", 'в': "v",
	'Г': "G", 'г': "g", 'Д': "D", 'д': "d", 'Е': "E", 'е': "e",
	'Ё': "E", 'ё': "e", 'Ж': "Zh", 'ж': "zh", 'З': "Z", 'з': "z",
	'И': "I", 'и': "i", 'Й': "Y", 'й': "y", 'К': "K", 'к': "k",
	'Л': "L", 'л': "l", 'М': "M", 'м': "m", 'Н': "N", 'н': "n",
	'О': "O", 'о': "o", 'П': "P", 'п': "p", 'Р': "R", 'р': "r",
	'С': "S", 'с': "s", 'Т': "T", 'т': "t", 'У': "U", 'у': "u",
	'Ф': "F", 'ф': "f", 'Х': "Kh", 'х': "kh", 'Ц': "Ts", 'ц': "ts",
	'Ч': "Ch", 'ч': "ch", 'Ш': "Sh", 'ш': "sh", 'Щ': "Shch", 'щ': "shch",
	'Ъ': "", 'ъ': "", 'Ы': "Y", 'ы': "y", 'Ь': "", 'ь': "",
	'Э': "E", 'э': "e", 'Ю': "Yu", 'ю': "yu", 'Я': "Ya", 'я': "ya",
}
