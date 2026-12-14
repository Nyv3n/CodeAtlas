package index

import (
	"bytes"
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
	tsjava "github.com/tree-sitter/tree-sitter-java/bindings/go"
)

// Languages and language versions: names, parsing, detection and "version distance".
//
// Every indexed release of a library records the language it is written in (on the library) and the language
// version it targets (on the release), e.g. a library's 6.9.3 = Java 8. A query can name the language and version
// the caller builds against. The language is a hard filter; for a library given without a version, the release
// whose language version is closest to the target without being newer is used, and none that is newer (PickRelease);
// results are ranked with the version distance as a prior (RankFactor): entries for the target count in full, older
// ones a little less, entries that need a newer language (a pinned release) far less.

var languageAliases = map[string]string{"c#": "csharp", "cs": "csharp", "c-sharp": "csharp", "c sharp": "csharp",
	"kt": "kotlin", "kts": "kotlin", "js": "javascript", "ts": "typescript", "py": "python", "c++": "cpp",
	"golang": "go"}

var languageDisplay = map[string]string{"java": "Java", "csharp": "C#", "kotlin": "Kotlin",
	"javascript": "JavaScript", "typescript": "TypeScript", "python": "Python", "cpp": "C++", "go": "Go",
	"scala": "Scala"}

// The ranking prior. Search fuses its rankings as sum(w / (60 + rank)), so a factor f moves an entry about
// 60/f - 60 places; every factor stays at or above 60 / (60 + maxRankShift), so the prior reorders comparable
// matches and never more.
const (
	maxRankShift    = 20
	rankFloor       = 60.0 / (60 + maxRankShift) // 0.75
	olderPerVersion = 0.01                       // an older language version: 1 / (1 + 0.01 * distance) ...
	olderFloor      = 0.9                        // ... but at least 0.9: usable, so only a mild preference
	newerFactor     = 0.8                        // a newer language: 0.8 / (1 + 0.01 * distance), at least rankFloor
)

// NormLanguage normalises a language name: "C#" → "csharp", "Java" → "java"; "" for none.
func NormLanguage(lang string) string {
	s := strip(lang)
	if s == "" {
		return ""
	}
	s = strings.ToLower(strings.ReplaceAll(s, "İ", "i̇")) // Python lower-cases İ to i + combining dot
	if a, ok := languageAliases[s]; ok {
		return a
	}
	return s
}

// Display is a language's display name, with the version if one is given: "Java 8", "C# 7.3".
func Display(lang, version string) string {
	name, ok := languageDisplay[lang]
	if !ok {
		name = cmp.Or(lang, "?")
	}
	if version != "" {
		return name + " " + version
	}
	return name
}

var reVersionNumber = regexp.MustCompile(`(\p{Nd}+)(?:[._](\p{Nd}+))?`)

// ParseVersion reads a language version: "1.8", "8", "JavaVersion.VERSION_1_8" and "17.0.2" are Java 8, 8, 8
// and 17; "7.3" is C# 7.3. It reports false when there is no number in it.
func ParseVersion(lang, v string) (float64, bool) {
	m := reVersionNumber.FindStringSubmatch(strip(v))
	if m == nil {
		return 0, false
	}
	major := digitsFloat(m[1])
	minor := 0.0
	if m[2] != "" {
		minor = digitsFloat(m[2])
	}
	l := NormLanguage(lang)
	if (l == "" || l == "java" || l == "kotlin" || l == "scala") && major == 1 && minor != 0 {
		return minor, true // Java's old "1.8" naming
	}
	if l == "" || l == "java" {
		return major, true // "17.0.2" is Java 17
	}
	if minor < 10 {
		return major + minor/10, true
	}
	return major + minor/100, true
}

// digitsFloat is the value of a run of decimal digits of any script.
func digitsFloat(s string) float64 {
	ascii, _ := decimalDigits(s)
	f, _ := strconv.ParseFloat(ascii, 64)
	return f
}

// Canonical is the stored form of a language version: "1.8" → "8" for Java, "7.3" stays "7.3".
func Canonical(lang, v string) (string, bool) {
	p, ok := ParseVersion(lang, v)
	if !ok {
		return "", false
	}
	if p == math.Trunc(p) {
		return strconv.FormatFloat(p, 'f', 0, 64), true
	}
	return strconv.FormatFloat(p, 'f', -1, 64), true
}

// Distance is target - lib, rounded to three places: >= 0 when the library is built for the target or an older
// version, < 0 when it needs a newer language. It reports false when either is unknown (nil).
func Distance(target, lib *float64) (float64, bool) {
	if target == nil || lib == nil {
		return 0, false
	}
	d, _ := strconv.ParseFloat(strconv.FormatFloat(*target-*lib, 'f', 3, 64), 64)
	return d, true
}

// RankFactor is the ranking prior of an entry built for language version lib, for a caller on target.
func RankFactor(target, lib *float64) float64 {
	d, ok := Distance(target, lib)
	switch {
	case !ok:
		return 1.0
	case d >= 0:
		return max(olderFloor, 1.0/(1.0+olderPerVersion*d))
	}
	return max(rankFloor, newerFactor/(1.0+olderPerVersion*-d))
}

// PickRelease chooses the release of one library to use for a target language version: the closest version the
// target can use (among equals the newest release), else one whose version is unknown. A release built for a newer
// language than the target never fits (a release for version N fits targets N and newer), so a library with only
// such releases has none to use. Without a target it is the newest release. order sorts releases oldest first; languageVersion reads a release's
// language version.
func PickRelease[T any](rows []T, lang string, target *float64, order func(a, b T) int,
	languageVersion func(T) string) (T, bool) {
	var zero T
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, order)
	if len(rows) == 0 {
		return zero, false
	}
	if target == nil {
		return rows[len(rows)-1], true
	}
	type known struct {
		v  float64
		ok bool
	}
	lv := make([]known, len(rows))
	for i, r := range rows {
		lv[i].v, lv[i].ok = ParseVersion(lang, languageVersion(r))
	}
	last := func(keep func(known) bool) (T, bool) {
		for i := len(rows) - 1; i >= 0; i-- {
			if keep(lv[i]) {
				return rows[i], true
			}
		}
		return zero, false
	}
	best, fits := math.Inf(-1), false
	for _, k := range lv {
		if k.ok && k.v <= *target {
			best, fits = max(best, k.v), true
		}
	}
	if fits {
		return last(func(k known) bool { return k.ok && k.v == best })
	}
	return last(func(k known) bool { return !k.ok })
}

// Java build-file patterns, in the order they are tried.
var (
	gradleVersion = pyPatterns(
		`languageVersion\s*(?:=|\.set\()\s*JavaLanguageVersion\.of\(\s*['"]?(\d+)`,
		`(?:options\.)?release\s*(?:=|\.set\()\s*['"]?(\d+)`,
		`sourceCompatibility\s*=\s*(?:JavaVersion\.VERSION_)?['"]?([\d._]+)`,
		`targetCompatibility\s*=\s*(?:JavaVersion\.VERSION_)?['"]?([\d._]+)`,
		`jvmToolchain\(\s*(\d+)`)
	mavenVersion = pyPatterns(
		`<maven\.compiler\.release>\s*([\d.]+)`,
		`<release>\s*([\d.]+)\s*</release>`,
		`<maven\.compiler\.source>\s*([\d.]+)`,
		`<source>\s*([\d.]+)\s*</source>`,
		`<java\.version>\s*([\d.]+)`)
	reLineComment     = regexp.MustCompile(`(?m)//.*$`)
	reLangVersion     = pyPattern(`<LangVersion>\s*(\d+(?:\.\d+)?)\s*</LangVersion>`)
	reTargetFramework = regexp.MustCompile(`<TargetFrameworks?>[` + pySpace + `]*([^<]+)</TargetFrameworks?>`)
	// What a .NET target framework gets as its default C# version.
	frameworkDefault = []struct {
		pattern *regexp.Regexp
		version string
	}{
		{pyPattern(`^net10\.`), "14"}, {pyPattern(`^net9\.`), "13"}, {pyPattern(`^net8\.`), "12"},
		{pyPattern(`^net7\.`), "11"}, {pyPattern(`^net6\.`), "10"}, {pyPattern(`^net5\.`), "9"},
		{pyPattern(`^netcoreapp3\.`), "8"}, {pyPattern(`^netstandard2\.1`), "8"},
		{pyPattern(`^netcoreapp2\.`), "7.3"}, {pyPattern(`^netstandard2\.0`), "7.3"},
		{pyPattern(`^netstandard1\.`), "7.3"}, {pyPattern(`^net4\d`), "7.3"},
	}
)

// pyPattern compiles a pattern written with Python's Unicode \d and \s.
func pyPattern(p string) *regexp.Regexp {
	p = strings.NewReplacer(`[\d._]`, `[\p{Nd}._]`, `[\d.]`, `[\p{Nd}.]`, `\d`, `\p{Nd}`, `\s`, `[`+pySpace+`]`).
		Replace(p)
	return regexp.MustCompile(p)
}

func pyPatterns(ps ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(ps))
	for i, p := range ps {
		out[i] = pyPattern(p)
	}
	return out
}

// DetectLanguageVersion finds the language version of a release and where it came from: the build file nearest the
// top of the tree (Gradle or Maven for Java, a .csproj or Directory.Build.props for C#), else for Java the newest
// syntax the sources use. buildFiles are the release's build files by path; of several with the same name the
// shallowest counts. It returns "" when nothing says.
func DetectLanguageVersion(language string, sources, buildFiles map[string]string) (version, source string) {
	byName := map[string]string{}
	paths := make([]string, 0, len(buildFiles))
	for p := range buildFiles {
		paths = append(paths, p)
	}
	slices.SortFunc(paths, func(a, b string) int { // deepest first, so the shallowest is kept
		return cmp.Or(cmp.Compare(strings.Count(b, "/"), strings.Count(a, "/")), strings.Compare(a, b))
	})
	for _, p := range paths {
		// as a file read back with universal newlines
		text := strings.ReplaceAll(strings.ReplaceAll(buildFiles[p], "\r\n", "\n"), "\r", "\n")
		byName[p[strings.LastIndex(p, "/")+1:]] = text
	}
	switch NormLanguage(language) {
	case "csharp":
		return csharpFromBuild(byName)
	case "java":
		if v, src := javaFromBuild(byName); v != "" {
			return v, src
		}
		return javaFromSyntax(sources)
	}
	return "", ""
}

func javaFromBuild(files map[string]string) (string, string) {
	for _, f := range []struct {
		name     string
		patterns []*regexp.Regexp
	}{{"build.gradle", gradleVersion}, {"build.gradle.kts", gradleVersion}, {"pom.xml", mavenVersion}} {
		text, ok := files[f.name]
		if !ok {
			continue
		}
		text = reLineComment.ReplaceAllString(text, "")
		for _, re := range f.patterns {
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				if v, ok := ParseVersion("java", m[1]); ok && v >= 5 && v <= 40 { // not some other "release = 1.0.3"
					c, _ := Canonical("java", m[1])
					return c, f.name
				}
			}
		}
	}
	return "", ""
}

func csharpFromBuild(files map[string]string) (string, string) {
	var names []string
	for name := range files {
		if strings.HasSuffix(name, ".csproj") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	names = append(names, "Directory.Build.props")
	for _, name := range names {
		text, ok := files[name]
		if !ok {
			continue
		}
		if m := reLangVersion.FindStringSubmatch(text); m != nil {
			return m[1], name
		}
		m := reTargetFramework.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		var found []string
		for _, fw := range strings.Split(m[1], ";") {
			fw = strings.ToLower(strip(fw))
			for _, d := range frameworkDefault {
				if d.pattern.MatchString(fw) {
					found = append(found, d.version)
					break
				}
			}
		}
		if len(found) > 0 {
			lowest := found[0]
			for _, v := range found[1:] {
				if a, _ := strconv.ParseFloat(v, 64); a < mustFloat(lowest) {
					lowest = v
				}
			}
			return lowest, name
		}
	}
	return "", ""
}

func mustFloat(s string) float64 { f, _ := strconv.ParseFloat(s, 64); return f }

// javaFromSyntax is the lowest Java version the code compiles with, judged by the newest syntax it uses (lambdas 8,
// modules 9, var 10, switch rules 14, text blocks 15, records 16, sealed 17, record and switch patterns 21). A lower
// bound: code without any of it reports nothing.
func javaFromSyntax(sources map[string]string) (string, string) {
	level := 0
	for _, text := range sources {
		if level >= 21 {
			break
		}
		t, err := parse(tsjava.Language(), []byte(text))
		if err != nil {
			continue
		}
		c := t.tree.Walk() // its own cursor: javaFeatureLevel uses the tree's
		for done := false; !done && level < 21; {
			level = max(level, t.javaFeatureLevel(c.Node()))
			if c.GotoFirstChild() || c.GotoNextSibling() {
				continue
			}
			for {
				if !c.GotoParent() {
					done = true
					break
				}
				if c.GotoNextSibling() {
					break
				}
			}
		}
		c.Close()
		t.Close()
	}
	if level == 0 {
		return "", ""
	}
	return strconv.Itoa(level), "syntax"
}

func (t *tree) javaFeatureLevel(n *ts.Node) int {
	switch k := t.kind(n); k {
	case "record_pattern", "guard":
		return 21
	case "type_pattern", "pattern":
		if p := n.Parent(); p != nil && t.kind(p) == "switch_label" {
			return 21
		}
	case "sealed", "non-sealed", "permits":
		return 17
	case "record_declaration":
		return 16
	case "instanceof_expression":
		if field(n, "name") != nil {
			return 16
		}
		for _, c := range t.children(n) {
			if k := t.kind(c); k == "type_pattern" || k == "record_pattern" {
				return 16
			}
		}
	case "multiline_string_fragment":
		return 15
	case "string_literal":
		if bytes.HasPrefix(t.src[n.StartByte():], []byte(`"""`)) {
			return 15
		}
	case "switch_rule", "yield_statement":
		return 14
	case "local_variable_declaration":
		if ty := field(n, "type"); ty != nil && string(t.src[ty.StartByte():ty.EndByte()]) == "var" {
			return 10
		}
	case "module_declaration":
		return 9
	case "lambda_expression", "method_reference":
		return 8
	}
	return 0
}
