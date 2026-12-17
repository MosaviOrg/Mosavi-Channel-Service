package util

// assert.go: all assertions and parsing -- response weak assertions, SQL result assertions, JSON path lookup.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// --------------------------------------------------------------------
// Response weak assertions
// --------------------------------------------------------------------

// WeakRules describes the set of weak assertion rules: JSON path -> mini-DSL string.
//
// Closed DSL prefixes:
//   - regex:<re>
//   - length-ge:<N>
//   - timestamp:near
//   - prefix-join:<prefix>;<JSON path of another field>
//   - equals:<literal>            ← force equality with the literal (overrides the default stringified full-equality comparison)
//   - nonzero                     ← numeric field is non-zero (int/float)
//
// Fields not in the table are always compared for full equality.
//
// Note: paths support the array wildcard `*` -- e.g. `data.metadataList.*.metadata.createdAt`
// hits all array indexes; a non-wildcard path (`data.metadataList.0.metadata.createdAt`) matches only the exact index.
type WeakRules = map[string]string

// AssertResponseBody applies weak assertions per rules, and compares fields not listed for full equality.
// t0 = the moment the test started, used as the lower bound of timestamp:near.
func AssertResponseBody(t *testing.T, got, expected []byte, rules WeakRules, t0 time.Time) {
	t.Helper()
	var gotAny, expAny any
	if err := json.Unmarshal(got, &gotAny); err != nil {
		t.Fatalf("util.AssertResponseBody: response not JSON: %v\nbody=%s", err, string(got))
	}
	if err := json.Unmarshal(expected, &expAny); err != nil {
		t.Fatalf("util.AssertResponseBody: expected not JSON: %v", err)
	}
	compareJSON(t, "", gotAny, expAny, gotAny, rules, t0)
}

func compareJSON(t *testing.T, path string, got, expected, root any, rules WeakRules, t0 time.Time) {
	t.Helper()
	if rule, ok := matchWeakRule(rules, path); ok {
		applyWeakRule(t, path, rule, got, expected, root, t0)
		return
	}
	switch e := expected.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			t.Fatalf("path %q: expected object, got %T", path, got)
		}
		for k, ev := range e {
			sub := k
			if path != "" {
				sub = path + "." + k
			}
			gv, exists := g[k]
			if !exists {
				t.Fatalf("path %q: missing key %q", path, k)
			}
			compareJSON(t, sub, gv, ev, root, rules, t0)
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			t.Fatalf("path %q: expected array, got %T", path, got)
		}
		if len(g) != len(e) {
			t.Fatalf("path %q: array length got=%d want=%d", path, len(g), len(e))
		}
		for i := range e {
			sub := fmt.Sprintf("%s.%d", path, i)
			compareJSON(t, sub, g[i], e[i], root, rules, t0)
		}
	default:
		if fmt.Sprint(got) != fmt.Sprint(expected) {
			t.Fatalf("path %q: got=%v want=%v", path, got, expected)
		}
	}
}

// bracketPrefixRe matches a `[...]` short code prefix at the start of a string (including the whitespace after it).
var bracketPrefixRe = regexp.MustCompile(`^\[[^\]]*\]\s*`)

func applyWeakRule(t *testing.T, path, rule string, got, expected, root any, t0 time.Time) {
	t.Helper()
	switch {
	case rule == "strip-bracket-eq":
		// After removing the `[XX]` short code prefix at the start of the got string, compare it for full equality with expected.
		// Used for msg: the server returns xerror.Msg with a prefix, fixtures use the plain short text.
		gs, ok := got.(string)
		if !ok {
			t.Fatalf("path %q: strip-bracket-eq on non-string %T", path, got)
		}
		want := bracketPrefixRe.ReplaceAllString(fmt.Sprint(expected), "")
		stripped := bracketPrefixRe.ReplaceAllString(gs, "")
		if stripped != want {
			t.Fatalf("path %q: strip-bracket-eq got=%q (stripped=%q) want=%q", path, gs, stripped, want)
		}
	case strings.HasPrefix(rule, "regex:"):
		s, ok := got.(string)
		if !ok {
			t.Fatalf("path %q: regex on non-string %T", path, got)
		}
		re := strings.TrimPrefix(rule, "regex:")
		if !regexp.MustCompile(re).MatchString(s) {
			t.Fatalf("path %q: regex %q not matched by %q", path, re, s)
		}
	case strings.HasPrefix(rule, "length-ge:"):
		s, ok := got.(string)
		if !ok {
			t.Fatalf("path %q: length-ge on non-string %T", path, got)
		}
		want, err := strconv.Atoi(strings.TrimPrefix(rule, "length-ge:"))
		if err != nil {
			t.Fatalf("path %q: malformed length-ge %q: %v", path, rule, err)
		}
		if len(s) < want {
			t.Fatalf("path %q: length %d < %d", path, len(s), want)
		}
	case rule == "timestamp:near":
		f, ok := got.(float64)
		if !ok {
			t.Fatalf("path %q: timestamp:near on non-number %T", path, got)
		}
		gt := time.UnixMilli(int64(f))
		if gt.Before(t0.Add(-time.Second)) || gt.After(time.Now().Add(time.Second)) {
			t.Fatalf("path %q: timestamp %v not in [%v, %v]", path, gt, t0, time.Now())
		}
	case strings.HasPrefix(rule, "prefix-join:"):
		parts := strings.SplitN(strings.TrimPrefix(rule, "prefix-join:"), ";", 2)
		if len(parts) != 2 {
			t.Fatalf("path %q: malformed prefix-join %q (expected prefix;refPath)", path, rule)
		}
		s, ok := got.(string)
		if !ok {
			t.Fatalf("path %q: prefix-join on non-string %T", path, got)
		}
		want := parts[0] + fmt.Sprint(lookupPath(root, parts[1]))
		if s != want {
			t.Fatalf("path %q: prefix-join got=%q want=%q", path, s, want)
		}
	case strings.HasPrefix(rule, "equals:"):
		want := strings.TrimPrefix(rule, "equals:")
		if fmt.Sprint(got) != want {
			t.Fatalf("path %q: equals got=%v want=%v", path, got, want)
		}
	case rule == "nonzero":
		f, ok := got.(float64)
		if !ok {
			t.Fatalf("path %q: nonzero on non-number %T", path, got)
		}
		if f == 0 {
			t.Fatalf("path %q: expected non-zero, got 0", path)
		}
	default:
		t.Fatalf("path %q: unknown weak rule %q", path, rule)
	}
}

// matchWeakRule looks up the weak rule corresponding to path, supporting the array wildcard `*`.
// Exact match first, otherwise tries matching by replacing array indexes with `*`.
func matchWeakRule(rules WeakRules, path string) (string, bool) {
	if rule, ok := rules[path]; ok {
		return rule, true
	}
	// Try replacing numeric indexes with `*`
	parts := strings.Split(path, ".")
	for i, p := range parts {
		if _, err := strconv.Atoi(p); err == nil {
			parts[i] = "*"
		}
	}
	wildcard := strings.Join(parts, ".")
	if wildcard != path {
		if rule, ok := rules[wildcard]; ok {
			return rule, true
		}
	}
	return "", false
}

// --------------------------------------------------------------------
// SQL result assertions (including ${var} substitution)
// --------------------------------------------------------------------

// AssertResultSQL executes result.sql assertions as literal constants, after ${var} substitution.
//
// Flow:
//  1. read <caseDir>/output/result.sql
//  2. do ${var} text substitution on the content (placeholders without a corresponding key in vars are kept as is)
//  3. split statements by `;`, skipping pure comments / whitespace
//  4. for each SELECT: execute -> take the first row -> compare the literal columns carrying an `AS expect_<name>` alias
func AssertResultSQL(t *testing.T, db *sql.DB, caseDir string, vars map[string]string) {
	t.Helper()
	p := filepath.Join(caseDir, "output", "result.sql")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("util.AssertResultSQL: read %s: %v", p, err)
	}
	content := substituteVars(string(raw), vars)
	for i, stmt := range strings.Split(content, ";") {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" || isAllComment(stmt) {
			continue
		}
		expectCols := parseExpectColumns(stmt)
		assertSelectMatches(t, db, caseDir, i, stmt, expectCols)
	}
}

func substituteVars(s string, vars map[string]string) string {
	for k, v := range vars {
		s = strings.ReplaceAll(s, "${"+k+"}", v)
	}
	return s
}

func isAllComment(s string) bool {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "--") {
			return false
		}
	}
	return true
}

// expectClauseRe matches the `<literal> AS expect_<name>` form in a SELECT list.
// Literal recognition: string 'xxx' / integer / float / boolean TRUE|FALSE / NULL.
var expectClauseRe = regexp.MustCompile(`(?i)(?:'([^']*)'|(-?\d+(?:\.\d+)?)|(TRUE|FALSE|NULL))\s+AS\s+(expect_[a-z0-9_]+)`)

func parseExpectColumns(stmt string) map[string]string {
	out := map[string]string{}
	upper := strings.ToUpper(stmt)
	from := strings.Index(upper, " FROM ")
	head := stmt
	if from > 0 {
		head = stmt[:from]
	}
	for _, m := range expectClauseRe.FindAllStringSubmatch(head, -1) {
		var val string
		switch {
		case m[2] != "":
			val = m[2]
		case m[3] != "":
			val = strings.ToLower(m[3])
		default:
			val = m[1]
		}
		out[m[4]] = val
	}
	return out
}

func assertSelectMatches(t *testing.T, db *sql.DB, caseDir string, idx int, stmt string, expectCols map[string]string) {
	t.Helper()
	rows, err := db.Query(stmt)
	if err != nil {
		t.Fatalf("%s result.sql[%d] exec: %v\nSQL: %s", caseDir, idx, err, stmt)
	}
	defer rows.Close()

	cols, _ := rows.Columns()
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for j := range vals {
		ptrs[j] = &vals[j]
	}
	if !rows.Next() {
		t.Fatalf("%s result.sql[%d] returned 0 rows\nSQL: %s", caseDir, idx, stmt)
	}
	if err := rows.Scan(ptrs...); err != nil {
		t.Fatalf("%s result.sql[%d] scan: %v", caseDir, idx, err)
	}
	for j, col := range cols {
		expected, ok := expectCols[col]
		if !ok {
			continue
		}
		// When the DB returns NULL vals[j] == nil; aligned with the SELECT literal `NULL` (parseExpectColumns
		// has already lowered it to "null") literal representation.
		var actual string
		if vals[j] == nil {
			actual = "null"
		} else {
			actual = fmt.Sprintf("%v", vals[j])
		}
		if actual != expected {
			t.Fatalf("%s result.sql[%d] col %q: got %q want %q\nSQL: %s",
				caseDir, idx, col, actual, expected, stmt)
		}
	}
}

// --------------------------------------------------------------------
// JSON path lookup (extracting derived fields, prefix-join cross-field references)
// --------------------------------------------------------------------

// LookupJSONString looks up a string field by a JSON path separated with `.`.
// The path supports object keys and numeric array indexes (e.g. `data.memberList.0.pubkey`).
// A missing field / type mismatch returns "" without error (the caller decides based on context).
func LookupJSONString(t *testing.T, body []byte, path string) string {
	t.Helper()
	v := LookupJSONValue(t, body, path)
	s, _ := v.(string)
	return s
}

// LookupJSONValue returns a JSON value of any type; returns nil if it does not exist.
func LookupJSONValue(t *testing.T, body []byte, path string) any {
	t.Helper()
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil
	}
	return lookupPath(root, path)
}

func lookupPath(root any, path string) any {
	cur := root
	for _, key := range strings.Split(path, ".") {
		switch v := cur.(type) {
		case map[string]any:
			cur = v[key]
		case []any:
			idx, err := strconv.Atoi(key)
			if err != nil || idx < 0 || idx >= len(v) {
				return nil
			}
			cur = v[idx]
		default:
			return nil
		}
	}
	return cur
}
