package index

import (
	"slices"
	"strings"
)

// Extractor turns source files of one language into facts.
type Extractor interface {
	// Language is the normalised language name ("java", "csharp").
	Language() string
	// Extensions are the file suffixes the extractor handles.
	Extensions() []string
	// DocComment is what the language calls a documentation comment, for messages to agents.
	DocComment() string
	// DocExample is a one-line documentation comment as the language writes it.
	DocExample() string
	// Checks reports whether check_code supports the language.
	Checks() bool
	// Parse extracts the facts of one file; rel is its path inside the release.
	Parse(src []byte, rel string) (FileFacts, error)
	// Deprecation reports whether the symbol itself is marked deprecated, and the reason if one is given.
	Deprecation(s *Symbol, lines []string) (reason string, marked bool)
	// SketchMethods are the methods of a guessed code sketch: a bare method, a whole type, or a header with a
	// pseudo-code body.
	SketchMethods(code string) ([]Symbol, error)
	// SkipDirs are directory names that hold generated files rather than the library's code.
	SkipDirs() []string
}

var registry = []Extractor{javaExtractor{}, csharpExtractor{}}

// Languages are the languages with an extractor, sorted.
func Languages() []string {
	out := make([]string, 0, len(registry))
	for _, e := range registry {
		out = append(out, e.Language())
	}
	slices.Sort(out)
	return out
}

// ForLanguage returns the extractor of a normalised language name.
func ForLanguage(language string) (Extractor, bool) {
	for _, e := range registry {
		if e.Language() == language {
			return e, true
		}
	}
	return nil, false
}

// ForPath returns the extractor whose file suffix the path has.
func ForPath(path string) (Extractor, bool) {
	lower := strings.ToLower(path)
	for _, e := range registry {
		for _, ext := range e.Extensions() {
			if strings.HasSuffix(lower, ext) {
				return e, true
			}
		}
	}
	return nil, false
}

// sketch runs the three sketch shapes in order and returns the first that yields methods.
func sketch(e Extractor, code, file string, typeDecl func(string) bool) ([]Symbol, error) {
	methods := func(src string) ([]Symbol, error) {
		facts, err := e.Parse([]byte(src), file)
		if err != nil {
			return nil, err
		}
		var out []Symbol
		for _, s := range facts.Symbols {
			if s.Kind == "method" || s.Kind == "constructor" {
				out = append(out, s)
			}
		}
		return out, nil
	}
	header, _, _ := strings.Cut(code, "{")
	header = strings.TrimRight(strip(header), ";")
	if typeDecl(code) {
		if ms, err := methods(code); err != nil || len(ms) > 0 {
			return ms, err
		}
	}
	if ms, err := methods("class __Sketch {\n" + code + "\n}"); err != nil || len(ms) > 0 {
		return ms, err
	}
	return methods("class __Sketch { " + header + "; }")
}
