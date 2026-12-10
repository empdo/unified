package config

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Saving settings must not cost the user their comments, blank lines and
// key order. So instead of writing the encoder's output over the file, the
// file is edited: the encoder's output says what the settings now are, and
// mergeTOML changes the file's lines to match, touching only values that
// differ, adding keys and tables that are new and removing those that are
// gone. Everything else, comments included, stays as the user wrote it.
//
// This needs a scanner that knows where tables, keys and values start and
// end, which is much less than a TOML parser: the real decoding is left to
// the toml package, which mergeTOML uses to check its own result.

// tomlLines is a TOML text split into blocks: the keys before the first
// header, then each [table] or [[array of tables]] element.
type tomlLines struct {
	lines  []string
	blocks []*tomlBlock
}

type tomlBlock struct {
	path   string // the header's dotted key, "" before the first header
	array  bool   // [[path]] rather than [path]
	header int    // line of the header, -1 for the keys before the first
	start  int    // first line, counting the comments right above the header
	end    int    // one past the last line: the next block's start
	keys   []*tomlKey
}

// tomlKey is a "key = value" with the lines it takes.
type tomlKey struct {
	table      string // path of the block it is in
	path       string // the dotted key, with the block's path in front
	rel        string // the dotted key within its block
	start      int    // first line, counting the comments right above it
	first      int    // line of the key
	last       int    // line where the value ends
	valueFrom  int    // column in line first where the value starts
	valueUntil int    // column in line last where the value ends
	value      string
}

// keySep joins the parts of a dotted key, which a part cannot contain.
const keySep = "\x00"

// scanTOML splits text into blocks and keys. It reports an error for
// anything it does not understand, and the caller then gives up on merging.
func scanTOML(text string) (*tomlLines, error) {
	if strings.Contains(text, "\r") {
		return nil, fmt.Errorf("carriage returns")
	}
	t := &tomlLines{lines: strings.Split(text, "\n")}
	cur := &tomlBlock{header: -1}
	t.blocks = append(t.blocks, cur)
	for i := 0; i < len(t.lines); i++ {
		line := t.lines[i]
		s := strings.TrimSpace(line)
		switch {
		case s == "" || s[0] == '#':
		case s[0] == '[':
			array := strings.HasPrefix(s, "[[")
			closer := "]"
			col := strings.Index(line, "[") + 1
			if array {
				closer = "]]"
				col++
			}
			parts, next, err := scanKeyPath(line, col)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", i+1, err)
			}
			rest := strings.TrimSpace(line[next:])
			if !strings.HasPrefix(rest, closer) {
				return nil, fmt.Errorf("line %d: bad table header", i+1)
			}
			rest = strings.TrimSpace(rest[len(closer):])
			if rest != "" && rest[0] != '#' {
				return nil, fmt.Errorf("line %d: bad table header", i+1)
			}
			cur = &tomlBlock{path: strings.Join(parts, keySep), array: array, header: i, start: i}
			t.blocks = append(t.blocks, cur)
		default:
			parts, next, err := scanKeyPath(line, 0)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", i+1, err)
			}
			rest := line[next:]
			eq := strings.Index(rest, "=")
			if eq < 0 || strings.TrimSpace(rest[:eq]) != "" {
				return nil, fmt.Errorf("line %d: expected key = value", i+1)
			}
			from := next + eq + 1
			from += len(line[from:]) - len(strings.TrimLeft(line[from:], " \t"))
			last, until, err := scanValue(t.lines, i, from)
			if err != nil {
				return nil, err
			}
			rel := strings.Join(parts, keySep)
			full := rel
			if cur.path != "" {
				full = cur.path + keySep + rel
			}
			k := &tomlKey{table: cur.path, path: full, rel: rel, start: i, first: i, last: last, valueFrom: from, valueUntil: until}
			if last == i {
				k.value = line[from:until]
			} else {
				parts := slices.Clone(t.lines[i : last+1])
				parts[0] = parts[0][from:]
				parts[len(parts)-1] = parts[len(parts)-1][:until]
				k.value = strings.Join(parts, "\n")
			}
			cur.keys = append(cur.keys, k)
			i = last
		}
	}
	// A comment directly above a header or a key belongs to it.
	floor := 0
	for bi, b := range t.blocks {
		if bi > 0 {
			for b.start > floor && isComment(t.lines[b.start-1]) {
				b.start--
			}
			t.blocks[bi-1].end = b.start
		}
		floor = b.header + 1
		for _, k := range b.keys {
			for k.start > floor && isComment(t.lines[k.start-1]) {
				k.start--
			}
			floor = k.last + 1
		}
	}
	t.blocks[len(t.blocks)-1].end = len(t.lines)
	return t, nil
}

func isComment(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "#") }

// scanKeyPath reads a possibly dotted and quoted key from line at col, and
// returns its parts and the column after it.
func scanKeyPath(line string, col int) ([]string, int, error) {
	var parts []string
	for {
		for col < len(line) && (line[col] == ' ' || line[col] == '\t') {
			col++
		}
		if col >= len(line) {
			return nil, 0, fmt.Errorf("missing key")
		}
		if c := line[col]; c == '"' || c == '\'' {
			end := col + 1
			for end < len(line) && line[end] != c {
				if c == '"' && line[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(line) {
				return nil, 0, fmt.Errorf("unterminated quoted key")
			}
			part := line[col+1 : end]
			if c == '"' {
				var v struct{ K string }
				if _, err := toml.Decode("k = "+line[col:end+1], &v); err != nil {
					return nil, 0, err
				}
				part = v.K
			}
			parts = append(parts, part)
			col = end + 1
		} else {
			end := col
			for end < len(line) && (line[end] == '-' || line[end] == '_' ||
				line[end] >= '0' && line[end] <= '9' || line[end] >= 'a' && line[end] <= 'z' || line[end] >= 'A' && line[end] <= 'Z') {
				end++
			}
			if end == col {
				return nil, 0, fmt.Errorf("bad key")
			}
			parts = append(parts, line[col:end])
			col = end
		}
		after := col
		for after < len(line) && (line[after] == ' ' || line[after] == '\t') {
			after++
		}
		if after < len(line) && line[after] == '.' {
			col = after + 1
			continue
		}
		return parts, col, nil
	}
}

// scanValue finds where the value starting at column col of lines[i] ends:
// the line, and the column after its last character. A value goes on over
// several lines inside an array, an inline table or a multi-line string.
func scanValue(lines []string, i, col int) (last, until int, err error) {
	depth := 0
	seen := false
	for l := i; l < len(lines); l++ {
		line := lines[l]
		c := 0
		if l == i {
			c = col
		}
		for c < len(line) {
			ch := line[c]
			switch {
			case ch == ' ' || ch == '\t':
				c++
				continue
			case ch == '#':
				c = len(line)
				continue
			case strings.HasPrefix(line[c:], `"""`) || strings.HasPrefix(line[c:], `'''`):
				q := line[c : c+3]
				c += 3
				for closed := false; !closed; {
					switch {
					case c >= len(line):
						l++
						if l >= len(lines) {
							return 0, 0, fmt.Errorf("line %d: unterminated string", i+1)
						}
						line, c = lines[l], 0
					case q[0] == '"' && line[c] == '\\':
						c += 2
					case strings.HasPrefix(line[c:], q):
						c += 3
						// Up to two more quotes can end the string.
						for n := 0; n < 2 && c < len(line) && line[c] == q[0]; n++ {
							c++
						}
						closed = true
					default:
						c++
					}
				}
			case ch == '"' || ch == '\'':
				c++
				for c < len(line) && line[c] != ch {
					if ch == '"' && line[c] == '\\' {
						c++
					}
					c++
				}
				if c >= len(line) {
					return 0, 0, fmt.Errorf("line %d: unterminated string", l+1)
				}
				c++
			default:
				if ch == '[' || ch == '{' {
					depth++
				} else if ch == ']' || ch == '}' {
					depth--
				}
				c++
			}
			seen = true
			last, until = l, c
		}
		if depth == 0 {
			if !seen {
				return 0, 0, fmt.Errorf("line %d: missing value", i+1)
			}
			return last, until, nil
		}
	}
	return 0, 0, fmt.Errorf("line %d: unterminated value", i+1)
}

// sameValue says whether two TOML values, as written, mean the same.
func sameValue(a, b string) bool {
	if strings.TrimSpace(a) == strings.TrimSpace(b) {
		return true
	}
	var x, y struct{ V any }
	if _, err := toml.Decode("v = "+a, &x); err != nil {
		return false
	}
	if _, err := toml.Decode("v = "+b, &y); err != nil {
		return false
	}
	return equalAny(x.V, y.V)
}

// equalAny is reflect.DeepEqual, except that 2 equals 2.0: a person writes
// a whole number for a float setting, and it is the same setting.
func equalAny(a, b any) bool {
	switch x := a.(type) {
	case int64:
		if y, ok := b.(float64); ok {
			return float64(x) == y
		}
	case float64:
		if y, ok := b.(int64); ok {
			return x == float64(y)
		}
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equalAny(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k := range x {
			if v, ok := y[k]; !ok || !equalAny(x[k], v) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

// edits collects changes to a file's lines, to apply in one go.
type edits struct {
	drop   map[int]bool
	set    map[int]string
	before map[int][]string
	after  map[int][]string
}

func newEdits() *edits {
	return &edits{drop: map[int]bool{}, set: map[int]string{}, before: map[int][]string{}, after: map[int][]string{}}
}

func (e *edits) dropRange(from, to int) {
	for i := from; i < to; i++ {
		e.drop[i] = true
	}
}

// insertAfter adds lines after line at, or at the top for -1.
func (e *edits) insertAfter(at int, lines ...string) {
	if at < 0 {
		e.before[0] = append(e.before[0], lines...)
		return
	}
	e.after[at] = append(e.after[at], lines...)
}

func (e *edits) apply(lines []string) string {
	var out []string
	for i, line := range lines {
		out = append(out, e.before[i]...)
		if s, ok := e.set[i]; ok {
			out = append(out, s)
		} else if !e.drop[i] {
			out = append(out, line)
		}
		out = append(out, e.after[i]...)
	}
	return strings.Join(out, "\n")
}

// replaceValue makes key k hold value, keeping what is around the value.
func (t *tomlLines) replaceValue(e *edits, k *tomlKey, value string) {
	e.set[k.first] = t.lines[k.first][:k.valueFrom] + value + t.lines[k.last][k.valueUntil:]
	e.dropRange(k.first+1, k.last+1)
}

// lastContent is the line after which a key can be added to b: its last
// key, else its header, else for the keys before any header the last line
// that is not blank.
func (t *tomlLines) lastContent(b *tomlBlock) int {
	if n := len(b.keys); n > 0 {
		return b.keys[n-1].last
	}
	if b.header >= 0 {
		return b.header
	}
	return t.lastLine(b)
}

// lastLine is the last line of b that is not blank.
func (t *tomlLines) lastLine(b *tomlBlock) int {
	end := b.end
	for end > b.start && strings.TrimSpace(t.lines[end-1]) == "" {
		end--
	}
	return end - 1
}

// blockText is a block's lines, without the blank lines after it.
func (t *tomlLines) blockText(b *tomlBlock) []string {
	return t.lines[b.start : t.lastLine(b)+1]
}

// addKeys adds lines, as "key = value", to the end of b's keys, indented as
// the last of them is.
func (t *tomlLines) addKeys(e *edits, b *tomlBlock, lines []string) {
	indent := ""
	if n := len(b.keys); n > 0 {
		l := t.lines[b.keys[n-1].first]
		indent = l[:len(l)-len(strings.TrimLeft(l, " \t"))]
	}
	at := t.lastContent(b)
	for _, l := range lines {
		e.insertAfter(at, indent+l)
	}
}

func (t *tomlLines) keyLine(k *tomlKey) string { return strings.TrimSpace(t.lines[k.first]) }

func keyIndex(b *tomlBlock) map[string]*tomlKey {
	m := map[string]*tomlKey{}
	for _, k := range b.keys {
		m[k.rel] = k
	}
	return m
}

// sameElement says whether two elements of an array of tables are the same
// one: the keys they both have hold the same values. A key only one has, as
// when the program has a setting the file does not, does not tell them apart.
func sameElement(a, b *tomlBlock) bool {
	ka := keyIndex(a)
	common := 0
	for _, k := range b.keys {
		if o, ok := ka[k.rel]; ok {
			if !sameValue(o.value, k.value) {
				return false
			}
			common++
		}
	}
	return common > 0
}

// pairElements says which of the old elements of an array of tables each
// new one is: nil for one that is added. With as many as before, the nth is
// the nth. Otherwise the elements that are unchanged keep their place, as
// many as possible without changing the order, and the rest are added or
// removed.
func pairElements(old, fresh []*tomlBlock) []*tomlBlock {
	pairs := make([]*tomlBlock, len(fresh))
	if len(old) == len(fresh) {
		copy(pairs, old)
		return pairs
	}
	// Longest common subsequence of unchanged elements.
	lcs := make([][]int, len(old)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(fresh)+1)
	}
	for i := len(old) - 1; i >= 0; i-- {
		for j := len(fresh) - 1; j >= 0; j-- {
			if sameElement(old[i], fresh[j]) {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	for i, j := 0, 0; i < len(old) && j < len(fresh); {
		switch {
		case sameElement(old[i], fresh[j]):
			pairs[j] = old[i]
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			i++
		default:
			j++
		}
	}
	return pairs
}

// mergeTOML returns old with the changes that make it say what fresh, the
// encoder's output for the new settings, says. It fails when old holds
// something it cannot merge into or the result does not decode to the same
// settings as fresh; the caller then writes fresh itself.
func mergeTOML(old, fresh string) (string, error) {
	o, err := scanTOML(old)
	if err != nil {
		return "", err
	}
	n, err := scanTOML(fresh)
	if err != nil {
		return "", err
	}
	e := newEdits()

	// Plain tables and the keys before the first header: keys are matched
	// by their whole dotted name, wherever the file has them.
	oldKeys := map[string]bool{}
	oldBlock := map[string]*tomlBlock{} // by path, the first of each
	for _, b := range o.blocks {
		if b.array {
			continue
		}
		if _, ok := oldBlock[b.path]; !ok {
			oldBlock[b.path] = b
		}
		for _, k := range b.keys {
			oldKeys[k.path] = true
		}
	}
	newKeys := map[string]*tomlKey{}
	newTables := map[string]bool{}
	for _, b := range n.blocks {
		if b.array {
			continue
		}
		for _, k := range b.keys {
			newKeys[k.path] = k
			newTables[b.path] = true
		}
	}
	for _, b := range o.blocks {
		if b.array {
			continue
		}
		kept := 0
		for _, k := range b.keys {
			if f, ok := newKeys[k.path]; !ok {
				e.dropRange(k.start, k.last+1)
			} else {
				kept++
				if !sameValue(k.value, f.value) {
					o.replaceValue(e, k, f.value)
				}
			}
		}
		if b.header >= 0 && len(b.keys) > 0 && kept == 0 && !newTables[b.path] {
			// Nothing is left of the table, so neither is a use for its header.
			e.dropRange(b.start, b.end)
		}
	}
	var tail []string
	for _, b := range n.blocks {
		if b.array {
			continue
		}
		var added []string
		for _, k := range b.keys {
			if !oldKeys[k.path] {
				added = append(added, n.keyLine(k))
			}
		}
		if len(added) == 0 {
			continue
		}
		if ob, ok := oldBlock[b.path]; ok {
			o.addKeys(e, ob, added)
		} else {
			tail = append(tail, "", n.lines[b.header])
			tail = append(tail, added...)
		}
	}

	// Arrays of tables: the elements of each, old and new, in order.
	var paths []string
	seen := map[string]bool{}
	for _, bs := range [][]*tomlBlock{o.blocks, n.blocks} {
		for _, b := range bs {
			if b.array && !seen[b.path] {
				seen[b.path] = true
				paths = append(paths, b.path)
			}
		}
	}
	for _, p := range paths {
		var oe, ne []*tomlBlock
		for _, b := range o.blocks {
			if b.array && b.path == p {
				oe = append(oe, b)
			}
		}
		for _, b := range n.blocks {
			if b.array && b.path == p {
				ne = append(ne, b)
			}
		}
		pairs := pairElements(oe, ne)
		used := map[*tomlBlock]bool{}
		const top, end = -2, -3 // places for a new element with no old one before it
		prev := end
		if len(oe) > 0 {
			prev = top
		}
		for i, nb := range ne {
			ob := pairs[i]
			if ob == nil {
				text := n.blockText(nb)
				switch prev {
				case top:
					e.before[oe[0].start] = append(e.before[oe[0].start], append(append([]string{}, text...), "")...)
				case end:
					tail = append(tail, append([]string{""}, text...)...)
				default:
					e.insertAfter(prev, append([]string{""}, text...)...)
				}
				continue
			}
			used[ob] = true
			fresh := keyIndex(nb)
			for _, k := range ob.keys {
				if f, ok := fresh[k.rel]; !ok {
					e.dropRange(k.start, k.last+1)
				} else if !sameValue(k.value, f.value) {
					o.replaceValue(e, k, f.value)
				}
			}
			have := keyIndex(ob)
			var added []string
			for _, k := range nb.keys {
				if _, ok := have[k.rel]; !ok {
					added = append(added, n.keyLine(k))
				}
			}
			o.addKeys(e, ob, added)
			prev = o.lastLine(ob)
		}
		for _, ob := range oe {
			if !used[ob] {
				e.dropRange(ob.start, ob.end)
			}
		}
	}

	out := e.apply(o.lines)
	if len(tail) > 0 {
		out = strings.TrimRight(out, "\n") + "\n" + strings.Join(tail, "\n") + "\n"
	}

	// The result has to be exactly the settings that were asked for.
	var want, got Config
	if _, err := toml.Decode(fresh, &want); err != nil {
		return "", err
	}
	md, err := toml.Decode(out, &got)
	if err != nil {
		return "", fmt.Errorf("merged file does not parse: %w", err)
	}
	if u := md.Undecoded(); len(u) > 0 {
		return "", fmt.Errorf("merged file has unknown keys %v", u)
	}
	if !reflect.DeepEqual(want, got) {
		return "", fmt.Errorf("merged file differs from the settings")
	}
	return out, nil
}
