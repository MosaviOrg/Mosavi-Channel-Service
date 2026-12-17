package repo

import (
	"fmt"
	"strings"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/alphabetic"
)

// isKnownLangGroup only allows known group codes to be inlined into SQL (anti-injection; lang comes from NormalizeLang and is already a fixed enum).
// The source of truth for the fixed group order is alphabetic.GroupOrder (shared by the Go-side subset sort and SQL, to avoid the two definitions drifting apart).
func isKnownLangGroup(g string) bool {
	for _, x := range alphabetic.GroupOrder {
		if x == g {
			return true
		}
	}
	return false
}

// groupRankCaseSQL maps the fixed group order to a 2-digit fixed-width rank string (en='01' ... th='05', `#`='98', `?`='99', unknown='97'),
// and the fixed width guarantees string lexicographic order == numeric order. The group order uses the same definition as alphabetic.groupRank (same source alphabetic.GroupOrder).
func groupRankCaseSQL(groupExpr string) string {
	var b strings.Builder
	b.WriteString("CASE " + groupExpr)
	for i, g := range alphabetic.GroupOrder {
		fmt.Fprintf(&b, " WHEN '%s' THEN '%02d'", g, i+1)
	}
	// The '?' group uses chr(63) (= '?') instead of a literal, to avoid it being treated as the placeholder ? in a gorm Where condition string.
	b.WriteString(" WHEN '#' THEN '98' WHEN chr(63) THEN '99' ELSE '97' END")
	return b.String()
}

// alphabeticSortKeySQL generates a single-column text sort key expression (the whole key embeds COLLATE "C"):
//
//	([roleRank 1 digit] || [pin 1 digit] || [fixed group order 2 digits] || lower(romaji) || \x01 || original || \x01 || pubkey) COLLATE "C"
//
// Its string lexicographic order is exactly the full AlphabeticIndex order (role segment -> pin -> fixed group order -> A-Z within group -> tie-break pubkey),
// usable directly in ORDER BY, and with "WHERE this expression > :cursor" gives stable cursor pagination (cursor = this key value of the last row of the previous page).
//
// When roleExpr is an empty string the role segment is omitted (the 018 blocklist has no role segment); when lang is invalid/empty the pin digit is always '1' (not pinned).
// romaji uses LOWER so that A-Z sorting is case-insensitive; originalExpr is the effective original name (code point tie-break, spec section 3).
// The chr(1) separator guarantees the romaji|original|pubkey boundaries; the whole key COLLATE "C" makes comparison byte-ordered (== UTF-8 code point order),
// so the original-name segment implements the code point tie-break, and the byte order of the ascii segment matches the original order. ORDER BY and the cursor WHERE share this expression, hence the same order.
func alphabeticSortKeySQL(roleExpr, groupExpr, romajiExpr, originalExpr, pubkeyCol, lang string) string {
	var b strings.Builder
	b.WriteString("(")
	if roleExpr != "" {
		b.WriteString("(" + roleExpr + ") || ")
	}
	if isKnownLangGroup(lang) {
		fmt.Fprintf(&b, "(CASE WHEN %s = '%s' THEN '0' ELSE '1' END) || ", groupExpr, lang)
	} else {
		b.WriteString("'1' || ")
	}
	b.WriteString("(" + groupRankCaseSQL(groupExpr) + ") || ")
	// Within group: lower(romaji) (A-Z) -> chr(1) -> original name (code point tie-break) -> chr(1) -> pubkey.
	// Use chr(1) rather than E'\x01' to avoid the backslash triggering escape/syntax errors in a gorm Where condition string.
	b.WriteString("LOWER(" + romajiExpr + ") || chr(1) || (" + originalExpr + ") || chr(1) || " + pubkeyCol)
	// The whole key is compared in byte order (UTF-8 byte order == Unicode code point order), implementing the original-name code point tie-break.
	b.WriteString(") COLLATE \"C\"")
	return b.String()
}
