package tsgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Check reports how a JSON body differs from the shape Generate writes for
// the Go type t: a field that is missing, one the type does not have, and
// null where the TypeScript says an array, an object or a value, as for a
// nil slice or map, which encoding/json writes as null. It is for tests of
// the handlers, whose answers the web UI is typed by. Fields with a ts tag
// are checked only for null.
func Check(t reflect.Type, body []byte) error {
	var v any
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&v); err != nil {
		return err
	}
	return check(t, v, "the body")
}

func check(t reflect.Type, v any, at string) error {
	here := at
	if v == nil {
		if t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface {
			return nil
		}
		return fmt.Errorf("%s is null, but is typed as %s", here, t)
	}
	switch t.Kind() {
	case reflect.Pointer:
		return check(t.Elem(), v, at)
	case reflect.Bool:
		return kind[bool](v, here, "a boolean")
	case reflect.String:
		return kind[string](v, here, "a string")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return kind[float64](v, here, "a number")
	case reflect.Interface:
		return nil
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return kind[string](v, here, "base64 text")
		}
		list, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s is not an array", here)
		}
		for i, e := range list {
			if err := check(t.Elem(), e, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	case reflect.Map:
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s is not an object", here)
		}
		for _, k := range sortedKeys(obj) {
			if err := check(t.Elem(), obj[k], at+"."+k); err != nil {
				return err
			}
		}
	case reflect.Struct:
		if t == timeType {
			return kind[string](v, here, "a string")
		}
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s is not an object", here)
		}
		known := map[string]bool{}
		var walk func(t reflect.Type) error
		walk = func(t reflect.Type) error {
			for i := range t.NumField() {
				f := t.Field(i)
				tag := f.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name, opts, _ := strings.Cut(tag, ",")
				if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct && f.Type != timeType {
					if err := walk(f.Type); err != nil {
						return err
					}
					continue
				}
				if !f.IsExported() {
					continue
				}
				if name == "" {
					name = f.Name
				}
				known[name] = true
				val, present := obj[name]
				switch {
				case !present && omittable(f.Type, opts):
					continue
				case !present:
					return fmt.Errorf("%s has no %q", here, name)
				case f.Tag.Get("ts") != "":
					if val == nil && !strings.Contains(f.Tag.Get("ts"), "null") {
						return fmt.Errorf("%s.%s is null, but is typed as %s", at, name, f.Tag.Get("ts"))
					}
				default:
					if err := check(f.Type, val, at+"."+name); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err := walk(t); err != nil {
			return err
		}
		for _, k := range sortedKeys(obj) {
			if !known[k] {
				return fmt.Errorf("%s has %q, which %s does not", here, k, t)
			}
		}
	}
	return nil
}

func kind[T any](v any, here, want string) error {
	if _, ok := v.(T); !ok {
		return fmt.Errorf("%s is not %s", here, want)
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
