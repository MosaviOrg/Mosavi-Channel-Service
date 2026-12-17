package alphabetic

import "testing"

// TestSortKey locks down the AlphabeticIndex total-order contract: role segment -> fixed group order -> lower(romaji) (A-Z)
// -> original name code point -> pubkey fallback; chr(1) separators guarantee the segment boundaries. Go string comparison is byte order (== UTF-8 code point order),
// aligned with SQL COLLATE "C". The repo SQL sort key and the assembleChannel subset sort share this order.
func TestSortKey(t *testing.T) {
	// The role segment takes priority: a member name, however early, sorts after owner / admin.
	owner := SortKey(0, GroupZh, "zhang", "zhang", "ffff")
	admin := SortKey(1, GroupEn, "aaa", "aaa", "0000")
	member := SortKey(2, GroupEn, "aaa", "aaa", "0000")
	if !(owner < admin && admin < member) {
		t.Errorf("role segment order wrong: owner=%q admin=%q member=%q", owner, admin, member)
	}

	// Fixed group order within the same segment: en < zh < ja < ru < th < # < ?.
	groups := []string{GroupEn, GroupZh, GroupJa, GroupRu, GroupTh, GroupDigit, GroupOther}
	for i := 0; i+1 < len(groups); i++ {
		a := SortKey(1, groups[i], "x", "x", "00")
		b := SortKey(1, groups[i+1], "x", "x", "00")
		if !(a < b) {
			t.Errorf("group order wrong: %s should be < %s (a=%q b=%q)", groups[i], groups[i+1], a, b)
		}
	}

	// Within a group, by romaji (case-insensitive).
	if !(SortKey(1, GroupEn, "Alice", "Alice", "00") < SortKey(1, GroupEn, "bob", "bob", "00")) {
		t.Error("romaji order wrong: Alice should be < bob")
	}
	// Same romaji -> original name code point tie-break (takes priority over pubkey): U+674E < U+7406 (two Han characters both read "li"),
	// even if the pubkey of U+674E is larger it must sort first, proving the code point segment takes effect before pubkey.
	if !(SortKey(1, GroupZh, "li", "李", "ffff") < SortKey(1, GroupZh, "li", "理", "0000")) {
		t.Error("original name code point tie-break order wrong: U+674E should be < U+7406")
	}
	// Same romaji and same original name (same name, different users) -> the pubkey fallback guarantees a strict total order.
	if !(SortKey(1, GroupEn, "amy", "amy", "00aa") < SortKey(1, GroupEn, "amy", "amy", "00bb")) {
		t.Error("pubkey fallback order wrong")
	}
	// chr(1) separators guarantee prefix boundaries: romaji "a" should be < "ab" (not disturbed by later segments).
	if !(SortKey(1, GroupEn, "a", "a", "zzzz") < SortKey(1, GroupEn, "ab", "ab", "0000")) {
		t.Error("romaji prefix boundary wrong: 'a' should be < 'ab'")
	}
}

func TestConvert(t *testing.T) {
	cases := []struct {
		name      string
		wantGroup string
	}{
		{"Alice", GroupEn},
		{"alice", GroupEn},
		{"张三", GroupZh},     // Han only, no kana -> default zh (pinyin)
		{"山田太郎", GroupZh},   // Han only -> zh
		{"やまだ", GroupJa},    // hiragana -> ja
		{"タナカ", GroupJa},    // katakana -> ja
		{"田中さん", GroupJa},   // starts with Han and contains kana -> ja
		{"Иван", GroupRu},   // Cyrillic -> ru
		{"สวัสดี", GroupTh}, // Thai -> th
		{"123", GroupDigit},
		{"  42", GroupDigit}, // skips leading spaces -> digit
		{"😀hi", GroupOther},  // the first valid character is an emoji -> ?
		{"", GroupOther},
		{"   ", GroupOther}, // all spaces -> ?
	}
	for _, c := range cases {
		romaji, group := Convert(c.name)
		if group != c.wantGroup {
			t.Errorf("Convert(%q) group = %q, want %q (romaji=%q)", c.name, group, c.wantGroup, romaji)
		}
		t.Logf("Convert(%q) → group=%q romaji=%q", c.name, group, romaji)
	}
}
