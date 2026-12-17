// Package tsgen writes TypeScript types for Go structs that are encoded as
// JSON, from the structs themselves by reflection, so that the web UI's
// types follow the Go code that answers it.
//
// It follows encoding/json: field names and omitempty and omitzero come
// from the json tags, embedded structs are flattened (or, when they are
// listed too, extended), json:"-" and unexported fields are left out. A
// field is optional in TypeScript when it can be left out of the JSON, and
// otherwise required. A pointer is null when nil, and a slice or map is
// typed as one, not as null: the handlers must never encode a nil one,
// which Check finds in a test.
//
// A struct tag ts:"..." gives the TypeScript type of a field in place of
// the one found, for a string that is one of a few (a union, listed with
// Union) or for a map by those.
package tsgen

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

// Def is one TypeScript type to write.
type Def struct {
	// Name is the TypeScript name.
	Name string
	// Go is the struct it describes; nil for a union.
	Go reflect.Type
	// Values are the strings a union is of.
	Values []string
	// Request is a struct the server reads from a request: its pointer
	// fields may be left out, as nil is what leaves them as they are.
	Request bool
}

// Of is the TypeScript type of the struct T, as the server answers with it.
func Of[T any](name string) Def { return Def{Name: name, Go: reflect.TypeFor[T]()} }

// RequestOf is the TypeScript type of the struct T, as the server reads it.
func RequestOf[T any](name string) Def {
	return Def{Name: name, Go: reflect.TypeFor[T](), Request: true}
}

// Union is a TypeScript type of a few strings.
func Union(name string, values ...string) Def { return Def{Name: name, Values: values} }

// Generate writes the TypeScript for defs, in their order. A struct that is
// not in defs is written where it is used, as an object type. Comments are
// taken from the Go source under root, where the module's packages are
// found by their path after module; with an empty root there are none.
func Generate(defs []Def, module, root string) ([]byte, error) {
	g := &gen{names: map[reflect.Type]string{}, docs: newDocs(module, root)}
	for _, d := range defs {
		if d.Go != nil {
			if prev, dup := g.names[d.Go]; dup {
				return nil, fmt.Errorf("%s and %s are the same Go type %s", prev, d.Name, d.Go)
			}
			g.names[d.Go] = d.Name
		}
	}
	var out bytes.Buffer
	for i, d := range defs {
		if i > 0 {
			out.WriteString("\n")
		}
		if d.Go == nil {
			quoted := make([]string, len(d.Values))
			for j, v := range d.Values {
				quoted[j] = "'" + v + "'"
			}
			fmt.Fprintf(&out, "export type %s = %s\n", d.Name, strings.Join(quoted, " | "))
			continue
		}
		body, err := g.iface(d)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Name, err)
		}
		out.WriteString(body)
	}
	return out.Bytes(), nil
}

type gen struct {
	names map[reflect.Type]string
	docs  *docs
}

var timeType = reflect.TypeFor[time.Time]()

// iface is a def as an interface.
func (g *gen) iface(d Def) (string, error) {
	if d.Go.Kind() != reflect.Struct {
		return "", fmt.Errorf("%s is not a struct", d.Go)
	}
	fields, extends, err := g.fields(d.Go, d.Request, "")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if doc := g.docs.typeDoc(d.Go, d.Name); doc != "" {
		b.WriteString(comment(doc, ""))
	}
	b.WriteString("export interface " + d.Name)
	if len(extends) > 0 {
		b.WriteString(" extends " + strings.Join(extends, ", "))
	}
	if len(fields) == 0 {
		b.WriteString(" {}\n")
		return b.String(), nil
	}
	b.WriteString(" {\n")
	for _, f := range fields {
		b.WriteString(f)
	}
	b.WriteString("}\n")
	return b.String(), nil
}

// fields are the lines of a struct's fields, indented, and the listed
// structs it embeds, which it extends.
func (g *gen) fields(t reflect.Type, request bool, indent string) (lines, extends []string, err error) {
	seen := map[string]bool{}
	var walk func(t reflect.Type, top bool) error
	walk = func(t reflect.Type, top bool) error {
		for i := range t.NumField() {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			if f.Anonymous && name == "" {
				et := f.Type
				if et.Kind() == reflect.Pointer {
					et = et.Elem()
				}
				if et.Kind() == reflect.Struct && et != timeType {
					if n, ok := g.names[et]; ok && top {
						extends = append(extends, n)
						for j := range et.NumField() {
							if jn, _, _ := strings.Cut(et.Field(j).Tag.Get("json"), ","); jn != "" {
								seen[jn] = true
							}
						}
						continue
					}
					if err := walk(et, false); err != nil {
						return err
					}
					continue
				}
			}
			if !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			if seen[name] {
				return fmt.Errorf("field %s is there twice", name)
			}
			seen[name] = true
			typ, err := g.typeOf(f.Type, f.Tag.Get("ts"), request, indent+"  ")
			if err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
			optional := omittable(f.Type, opts)
			if f.Type.Kind() == reflect.Pointer {
				if optional {
					// Left out, not null, when nil.
					typ = strings.TrimSuffix(typ, " | null")
				} else if request {
					optional = true
				}
			}
			q := ""
			if optional {
				q = "?"
			}
			doc := ""
			if d := g.docs.fieldDoc(t, f.Name); d != "" {
				doc = comment(d, indent+"  ")
			}
			lines = append(lines, doc+indent+"  "+name+q+": "+typ+"\n")
		}
		return nil
	}
	return lines, extends, walk(t, true)
}

// omittable reports whether encoding/json may leave a field out, given the
// options of its json tag.
func omittable(t reflect.Type, opts string) bool {
	for _, o := range strings.Split(opts, ",") {
		switch o {
		case "omitzero":
			return true
		case "omitempty":
			// Without effect on a struct, which is never empty.
			if t.Kind() != reflect.Struct {
				return true
			}
		}
	}
	return false
}

// typeOf is the TypeScript for a Go type; override is the field's ts tag.
func (g *gen) typeOf(t reflect.Type, override string, request bool, indent string) (string, error) {
	if override != "" {
		return override, nil
	}
	if t == timeType {
		return "string", nil
	}
	if n, ok := g.names[t]; ok {
		return n, nil
	}
	switch t.Kind() {
	case reflect.Bool:
		return "boolean", nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number", nil
	case reflect.String:
		return "string", nil
	case reflect.Interface:
		return "unknown", nil
	case reflect.Pointer:
		elem, err := g.typeOf(t.Elem(), "", request, indent)
		return elem + " | null", err
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return "string", nil // base64
		}
		elem, err := g.typeOf(t.Elem(), "", request, indent)
		if topLevelUnion(elem) {
			elem = "(" + elem + ")"
		}
		return elem + "[]", err
	case reflect.Map:
		var key string
		switch k := t.Key().Kind(); {
		case k == reflect.String:
			key = "string"
		case k >= reflect.Int && k <= reflect.Uint64:
			key = "number"
		default:
			return "", fmt.Errorf("a map by %s", t.Key())
		}
		elem, err := g.typeOf(t.Elem(), "", request, indent)
		return "Record<" + key + ", " + elem + ">", err
	case reflect.Struct:
		fields, extends, err := g.fields(t, request, indent)
		if err != nil {
			return "", err
		}
		if len(extends) > 0 {
			return "", fmt.Errorf("%s embeds a listed struct, so it should be listed too", t)
		}
		if len(fields) == 0 {
			return "{}", nil
		}
		return "{\n" + strings.Join(fields, "") + indent + "}", nil
	}
	return "", fmt.Errorf("no TypeScript for %s", t)
}

// topLevelUnion reports whether a TypeScript type has a | or & outside any
// braces, brackets or parentheses, so that an array of it needs parentheses.
func topLevelUnion(t string) bool {
	depth := 0
	for _, c := range t {
		switch c {
		case '{', '(', '<', '[':
			depth++
		case '}', ')', '>', ']':
			depth--
		case '|', '&':
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

// comment is text as a doc comment.
func comment(text, indent string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 1 {
		return indent + "/** " + lines[0] + " */\n"
	}
	var b strings.Builder
	b.WriteString(indent + "/**\n")
	for _, l := range lines {
		b.WriteString(strings.TrimRight(indent+" * "+l, " ") + "\n")
	}
	b.WriteString(indent + " */\n")
	return b.String()
}

// docs are the comments of the Go source, by struct and field.
type docs struct {
	module, root string
	pkgs         map[string]*pkgDocs
}

type pkgDocs struct {
	types  map[string]string
	fields map[string]map[string]string
}

func newDocs(module, root string) *docs {
	return &docs{module: module, root: root, pkgs: map[string]*pkgDocs{}}
}

func (d *docs) pkg(path string) *pkgDocs {
	if d.root == "" {
		return nil
	}
	if p, ok := d.pkgs[path]; ok {
		return p
	}
	p := &pkgDocs{types: map[string]string{}, fields: map[string]map[string]string{}}
	d.pkgs[path] = p
	rel, ok := strings.CutPrefix(path, d.module+"/")
	if !ok {
		return p
	}
	files, err := parser.ParseDir(token.NewFileSet(), filepath.Join(d.root, rel), nil, parser.ParseComments)
	if err != nil {
		return p
	}
	for _, pkg := range files {
		for fname, file := range pkg.Files {
			if strings.HasSuffix(fname, "_test.go") {
				continue
			}
			for _, decl := range file.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok {
					continue
				}
				for _, spec := range gd.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					doc := ts.Doc
					if doc == nil {
						doc = gd.Doc
					}
					p.types[ts.Name.Name] = strings.TrimSpace(doc.Text())
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					fields := map[string]string{}
					for _, f := range st.Fields.List {
						text := strings.TrimSpace(f.Doc.Text())
						if text == "" {
							text = strings.TrimSpace(f.Comment.Text())
						}
						for _, n := range f.Names {
							fields[n.Name] = text
						}
					}
					p.fields[ts.Name.Name] = fields
				}
			}
		}
	}
	return p
}

// typeDoc is a struct's comment, which starts with its Go name, with the
// TypeScript name instead.
func (d *docs) typeDoc(t reflect.Type, name string) string {
	p := d.pkg(t.PkgPath())
	if p == nil {
		return ""
	}
	doc := p.types[t.Name()]
	if rest, ok := strings.CutPrefix(doc, t.Name()+" "); ok {
		doc = name + " " + rest
	}
	return doc
}

func (d *docs) fieldDoc(t reflect.Type, field string) string {
	if p := d.pkg(t.PkgPath()); p != nil {
		return p.fields[t.Name()][field]
	}
	return ""
}
