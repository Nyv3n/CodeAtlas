// Package index turns source code into the facts CodeAtlas stores: the language-neutral model, the extractors per
// language (tree-sitter) and what is derived from them. Facts come only from the parser; nothing is generated.
package index

import (
	"encoding/json"
	"slices"
	"strings"
)

// TypeKinds are the kinds of type declarations across languages; everything else is a member (method,
// constructor or field).
var TypeKinds = []string{"class", "interface", "enum", "record", "annotation", "struct"}

// MaxSource is the longest source text kept for a member, in characters.
const MaxSource = 6000

// Param is one parameter of a method or constructor.
type Param struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Varargs bool   `json:"varargs"`
}

// Symbol is one declared entry: a type or a member. Field names keep Java's words (package, javadoc, throws);
// other languages map onto them (a C# namespace is the package, an XML doc comment the javadoc).
type Symbol struct {
	Kind        string   `json:"kind"`
	Package     string   `json:"package"`
	Owner       string   `json:"owner"` // enclosing type path, "" for top-level types
	Name        string   `json:"name"`
	Modifiers   []string `json:"modifiers"`
	File        string   `json:"file"`
	LineStart   int      `json:"line_start"`
	LineEnd     int      `json:"line_end"`
	Javadoc     string   `json:"javadoc"`
	Annotations []string `json:"annotations"`
	TypeParams  string   `json:"type_params"`
	ReturnType  string   `json:"return_type"`
	Params      []Param  `json:"params"`
	Throws      []string `json:"throws"`
	Extends     []string `json:"extends"`
	Source      string   `json:"source"`
	Calls       []string `json:"calls"`
	Accessors   string   `json:"accessors"` // C# properties: "{ get; set; }"
	Style       string   `json:"style"`     // how Signature writes it: "java" or "csharp"
}

// MarshalJSON writes empty lists as [] rather than null.
func (s Symbol) MarshalJSON() ([]byte, error) {
	type plain Symbol
	p := plain(s)
	for _, l := range []*[]string{&p.Modifiers, &p.Annotations, &p.Throws, &p.Extends, &p.Calls} {
		if *l == nil {
			*l = []string{}
		}
	}
	if p.Params == nil {
		p.Params = []Param{}
	}
	return json.Marshal(p)
}

// IsType reports whether the symbol declares a type.
func (s *Symbol) IsType() bool { return slices.Contains(TypeKinds, s.Kind) }

// TypePath is the dotted path, without package, of the type the symbol is or belongs to.
func (s *Symbol) TypePath() string {
	if s.IsType() {
		if s.Owner != "" {
			return s.Owner + "." + s.Name
		}
		return s.Name
	}
	return s.Owner
}

// FQN is the fully qualified name: "pkg.Type" for types, "pkg.Type#member" for members.
func (s *Symbol) FQN() string {
	base := ""
	if s.Package != "" {
		base = s.Package + "."
	}
	if s.IsType() {
		return base + s.TypePath()
	}
	return base + s.Owner + "#" + s.Name
}

// IsStatic reports a static symbol.
func (s *Symbol) IsStatic() bool { return slices.Contains(s.Modifiers, "static") }

// Visibility is public, protected, private or package.
func (s *Symbol) Visibility() string {
	for _, v := range []string{"public", "protected", "private"} {
		if slices.Contains(s.Modifiers, v) {
			return v
		}
	}
	return "package"
}

func (s *Symbol) paramsText() string {
	parts := make([]string, 0, len(s.Params))
	if s.Style == "csharp" {
		this := slices.Contains(s.Modifiers, "extension") // the first parameter of an extension method is the receiver
		for i, p := range s.Params {
			var b strings.Builder
			if this && i == 0 {
				b.WriteString("this ")
			}
			if p.Varargs {
				b.WriteString("params ")
			}
			b.WriteString(p.Type + " " + p.Name)
			parts = append(parts, b.String())
		}
		return strings.Join(parts, ", ")
	}
	for _, p := range s.Params {
		v := ""
		if p.Varargs {
			v = "..."
		}
		parts = append(parts, p.Type+v+" "+p.Name)
	}
	return strings.Join(parts, ", ")
}

func keep(mods []string, allowed ...string) []string {
	out := []string{}
	for _, m := range mods {
		if slices.Contains(allowed, m) {
			out = append(out, m)
		}
	}
	return out
}

func prefixed(mods []string) string {
	if len(mods) == 0 {
		return ""
	}
	return strings.Join(mods, " ") + " "
}

// Signature is the declaration as a reader would write it.
func (s *Symbol) Signature() string {
	cs := s.Style == "csharp"
	if cs && slices.Contains(s.Modifiers, "delegate") && s.IsType() {
		mods := keep(s.Modifiers, "public", "protected", "private", "internal")
		return prefixed(mods) + "delegate " + s.ReturnType + " " + s.Name + s.TypeParams + "(" + s.paramsText() + ")"
	}
	switch s.Kind {
	case "method", "constructor":
		allowed := []string{"public", "protected", "private", "static", "abstract", "default"}
		if cs {
			allowed = append(allowed, "internal", "virtual", "override", "async")
		}
		mods := prefixed(keep(s.Modifiers, allowed...))
		ret := ""
		if s.Kind != "constructor" {
			ret = s.ReturnType + " "
		}
		thr := ""
		if len(s.Throws) > 0 {
			thr = " throws " + strings.Join(s.Throws, ", ")
		}
		dflt := ""
		for _, a := range s.Annotations {
			if strings.HasPrefix(a, "default ") {
				dflt = " " + a
				break
			}
		}
		if len(s.Annotations) == 1 && s.Annotations[0] == "required" {
			dflt = "  // required"
		}
		if cs { // C# puts type parameters after the name: T Get<T>(string key)
			return mods + ret + s.Name + s.TypeParams + "(" + s.paramsText() + ")" + dflt
		}
		tp := ""
		if s.TypeParams != "" {
			tp = s.TypeParams + " "
		}
		return mods + tp + ret + s.Name + "(" + s.paramsText() + ")" + thr + dflt
	case "field":
		allowed := []string{"public", "protected", "private", "static", "final"}
		if cs {
			allowed = append(allowed, "internal", "const", "readonly", "event")
		}
		mods := keep(s.Modifiers, allowed...)
		if slices.Contains(mods, "const") && slices.Contains(mods, "static") {
			i := slices.Index(mods, "static") // implied: a C# constant is static
			mods = slices.Delete(mods, i, i+1)
		}
		acc := ""
		if s.Accessors != "" {
			acc = " " + s.Accessors
		}
		return prefixed(mods) + s.ReturnType + " " + s.Name + acc
	}
	ext := ""
	if len(s.Extends) > 0 {
		ext = " " + strings.Join(s.Extends, " ")
	}
	allowed := []string{"public", "abstract", "final", "static"}
	if cs {
		allowed = append(allowed, "internal", "sealed", "partial")
	}
	return prefixed(keep(s.Modifiers, allowed...)) + s.Kind + " " + s.Name + s.TypeParams + ext
}

// CallSite is one call or instantiation in a body.
type CallSite struct {
	Receiver  string `json:"receiver"` // text of the receiver expression ("" for unqualified calls)
	Name      string `json:"name"`
	Argc      int    `json:"argc"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	Package   string `json:"package"`
	Enclosing string `json:"enclosing"` // fqn of the enclosing member or type
	Snippet   string `json:"snippet"`
}

// FileFacts are the facts of one source file.
type FileFacts struct {
	Path    string     `json:"path"`
	Package string     `json:"package"`
	Imports []string   `json:"imports"` // "pkg.Type", "pkg.*", "static pkg.Type.member"
	Symbols []Symbol   `json:"symbols"`
	Calls   []CallSite `json:"calls"`
}

// MarshalJSON writes empty lists as [] rather than null.
func (f FileFacts) MarshalJSON() ([]byte, error) {
	type plain FileFacts
	p := plain(f)
	if p.Imports == nil {
		p.Imports = []string{}
	}
	if p.Symbols == nil {
		p.Symbols = []Symbol{}
	}
	if p.Calls == nil {
		p.Calls = []CallSite{}
	}
	return json.Marshal(p)
}
