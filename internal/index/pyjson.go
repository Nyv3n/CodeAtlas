package index

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// pyJSON writes v as Python's json.dumps does by default: ", " and ": " separators, every character outside ASCII
// escaped as \uXXXX, no HTML escaping. Entry fingerprints and the JSON columns are written this way, so entries
// indexed by the Python era and by this service share their content hashes. v holds strings, integers, booleans,
// nil, *string, []string, []Param and []any.
func pyJSON(v any) string {
	var b strings.Builder
	writePy(&b, v)
	return b.String()
}

func writePy(b *strings.Builder, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case *string:
		if x == nil {
			b.WriteString("null")
		} else {
			writePyString(b, *x)
		}
	case string:
		writePyString(b, x)
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case int:
		b.WriteString(strconv.Itoa(x))
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case []string:
		items := make([]any, len(x))
		for i, s := range x {
			items[i] = s
		}
		writePy(b, items)
	case []Param:
		b.WriteByte('[')
		for i, p := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(`{"type": `)
			writePyString(b, p.Type)
			b.WriteString(`, "name": `)
			writePyString(b, p.Name)
			b.WriteString(`, "varargs": `)
			b.WriteString(strconv.FormatBool(p.Varargs))
			b.WriteByte('}')
		}
		b.WriteByte(']')
	case []any:
		b.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			writePy(b, item)
		}
		b.WriteByte(']')
	default:
		panic(fmt.Sprintf("pyJSON: unsupported %T", v))
	}
}

func writePyString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20 || r > 0x7e:
			if r > 0xffff {
				hi, lo := utf16.EncodeRune(r)
				fmt.Fprintf(b, `\u%04x\u%04x`, hi, lo)
			} else {
				fmt.Fprintf(b, `\u%04x`, r)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}
