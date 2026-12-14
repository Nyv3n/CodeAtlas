package index

import (
	"slices"
	"strconv"
)

// The language catalog: the languages CodeAtlas has a parser for and the language versions a project or a release
// may name. A new language arrives with its parser in a new build of CodeAtlas, never through a setting or a form.

// CatalogLanguage is one supported language with its versions, oldest first.
type CatalogLanguage struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
}

func javaVersions() []string {
	var out []string
	for v := 8; v <= 25; v++ {
		out = append(out, strconv.Itoa(v))
	}
	return out
}

var catalog = []CatalogLanguage{
	{ID: "java", Name: "Java", Versions: javaVersions()},
	{ID: "csharp", Name: "C#", Versions: []string{"7", "7.1", "7.2", "7.3", "8", "9", "10", "11", "12", "13"}},
}

// Catalog returns the supported languages and their versions (a copy).
func Catalog() []CatalogLanguage {
	out := make([]CatalogLanguage, len(catalog))
	for i, l := range catalog {
		out[i] = CatalogLanguage{ID: l.ID, Name: l.Name, Versions: slices.Clone(l.Versions)}
	}
	return out
}

// CatalogVersion is the stored form of v if the catalog lists it for lang ("1.8" → "8" for Java).
func CatalogVersion(lang, v string) (string, bool) {
	canon, ok := Canonical(lang, v)
	if !ok {
		return "", false
	}
	for _, l := range catalog {
		if l.ID == lang {
			return canon, slices.Contains(l.Versions, canon)
		}
	}
	return "", false
}

// CatalogRange is the version range of a language for messages, e.g. "8 to 25".
func CatalogRange(lang string) string {
	for _, l := range catalog {
		if l.ID == lang && len(l.Versions) > 0 {
			return l.Versions[0] + " to " + l.Versions[len(l.Versions)-1]
		}
	}
	return ""
}
