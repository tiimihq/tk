package mcp

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
)

// SchemaOf builds a JSON Schema for a Go type from the same struct tags the service decodes with, so the
// schema an agent sees cannot drift from what the service accepts. Objects refuse unknown properties, as the
// service does. int64 fields tagged ",string" are strings on the wire; the schema allows a number as well
// and the server converts it (see FixStringInts).
func SchemaOf(t reflect.Type) map[string]any {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 { // []byte and json.RawMessage
			return map[string]any{}
		}
		return map[string]any{"type": "array", "items": SchemaOf(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": SchemaOf(t.Elem())}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		if t == reflect.TypeOf(json.RawMessage{}) {
			return map[string]any{}
		}
		props := map[string]any{}
		for _, f := range fieldsOf(t) {
			s := SchemaOf(f.typ)
			if f.opts["string"] && (s["type"] == "integer") {
				s = map[string]any{"type": []string{"string", "integer"}, "description": "a whole number; sent as a string on the wire, a number is accepted"}
			}
			props[f.name] = s
		}
		return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	}
	return map[string]any{}
}

// field is one JSON property of a struct, with embedded structs flattened as encoding/json does.
type field struct {
	name string
	opts map[string]bool
	typ  reflect.Type
}

func fieldsOf(t reflect.Type) []field {
	var out []field
	for n := 0; n < t.NumField(); n++ {
		f := t.Field(n)
		if f.Anonymous && f.Tag.Get("json") == "" {
			ft := f.Type
			for ft.Kind() == reflect.Ptr {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				out = append(out, fieldsOf(ft)...)
				continue
			}
		}
		name, opts, skip := jsonName(f)
		if !skip {
			out = append(out, field{name, opts, f.Type})
		}
	}
	return out
}

func jsonName(f reflect.StructField) (name string, opts map[string]bool, skip bool) {
	if !f.IsExported() {
		return "", nil, true
	}
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", nil, true
	}
	parts := strings.Split(tag, ",")
	name = parts[0]
	if name == "" {
		name = f.Name
	}
	opts = map[string]bool{}
	for _, o := range parts[1:] {
		opts[o] = true
	}
	return name, opts, false
}

// FixStringInts converts a JSON number to the string the service expects for every int64 field tagged
// ",string", anywhere in the structure. Agents naturally send a revision as a number.
func FixStringInts(t reflect.Type, v any) any {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	switch x := v.(type) {
	case map[string]any:
		switch t.Kind() {
		case reflect.Struct:
			for _, f := range fieldsOf(t) {
				val, ok := x[f.name]
				if !ok {
					continue
				}
				if f.opts["string"] {
					if n, isNum := val.(float64); isNum && n == float64(int64(n)) {
						x[f.name] = strconv.FormatInt(int64(n), 10)
						continue
					}
				}
				x[f.name] = FixStringInts(f.typ, val)
			}
		case reflect.Map:
			for k, val := range x {
				x[k] = FixStringInts(t.Elem(), val)
			}
		}
		return x
	case []any:
		if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
			for i := range x {
				x[i] = FixStringInts(t.Elem(), x[i])
			}
		}
		return x
	}
	return v
}
