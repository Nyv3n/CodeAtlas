package index

import (
	"context"
	"database/sql"
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaxDescription is the longest description that is embedded, in characters: the limit of a submitted description
// and of the part of a doc comment that stands in for one. A vector made from a long comment about edge cases and
// history matches a short request worse than one made from two sentences on behaviour.
const MaxDescription = 600

var (
	reBlockTag  = regexp.MustCompile(`(?m)^[ \t]*@[A-Za-z]+\b`)
	reInlineTag = regexp.MustCompile(`\{@[A-Za-z]+\s*([^}]*)\}`)
	reSentence  = regexp.MustCompile(`[.!?]["')\]]?(\s|$)`)
)

// Prose is the descriptive text of a doc comment as stored: everything before the first block tag (@param,
// @return, @throws and the like), inline tags replaced by their text, character entities decoded, whitespace
// collapsed. Links and markup were removed at extraction.
func Prose(doc string) string {
	if loc := reBlockTag.FindStringIndex(doc); loc != nil {
		doc = doc[:loc[0]]
	}
	doc = reInlineTag.ReplaceAllString(doc, "$1")
	return normWS(html.UnescapeString(doc))
}

// CutAtSentence returns text when it has at most limit characters, else its beginning cut at the end of the last
// sentence that fits (at the last word when no sentence ends in time).
func CutAtSentence(text string, limit int) string {
	r := []rune(text)
	if len(r) <= limit {
		return text
	}
	head := string(r[:limit])
	// a sentence that ends exactly at the limit counts only if the text goes on with a space
	probe := head
	if limit < len(r) && !isSpace(r[limit]) {
		probe = head + "x"
	}
	if ends := reSentence.FindAllStringIndex(probe, -1); len(ends) > 0 {
		last := ends[len(ends)-1]
		return strip(probe[:min(last[1], len(head))])
	}
	if i := strings.LastIndexFunc(head, isSpace); i > 0 {
		return strip(head[:i])
	}
	return head
}

// Described is the description of an entry as the description channel embeds it.
type Described struct {
	Text      string // "" when the entry has no description
	Submitted bool   // an agent submitted it; else it is the doc comment's prose
	TooLong   bool   // the doc comment's prose is longer than MaxDescription and was cut
}

// DescriptionOf picks an entry's description: the submitted one, else the prose of its doc comment, cut at a
// sentence end when it is longer than MaxDescription.
func DescriptionOf(submitted, doc string) Described {
	if s := strings.TrimSpace(submitted); s != "" {
		return Described{Text: CutAtSentence(normWS(s), MaxDescription), Submitted: true}
	}
	p := Prose(doc)
	if p == "" {
		return Described{}
	}
	cut := CutAtSentence(p, MaxDescription)
	return Described{Text: cut, TooLong: cut != p}
}

// DescriptionText is what an entry's description vector is made from: the description first, then the queries
// the entry answered, so a growing list of aliases never pushes the description out. Prose only: names, types,
// calls and literals are the business of the keyword, signature and code channels. "" when the entry has neither.
func DescriptionText(ctx context.Context, db *sql.DB, id int64) (string, error) {
	var doc, key string
	var lib int64
	if err := db.QueryRowContext(ctx, `SELECT javadoc, key, lib_id FROM symbols WHERE id = ?`, id).Scan(&doc, &key, &lib); err != nil {
		return "", err
	}
	submitted, err := Summary(ctx, db, id)
	if err != nil {
		return "", err
	}
	aliases, err := queryAliases(ctx, db, lib, key)
	if err != nil {
		return "", err
	}
	text := DescriptionOf(submitted, doc).Text
	if len(aliases) > 0 {
		if text != "" {
			text += " "
		}
		text += "Used for: " + strings.Join(aliases, "; ") + "."
	}
	return text, nil
}

// DocIssue is an entry whose description is missing or too long to embed whole.
type DocIssue struct {
	File, Kind, FQN, Signature string
	Key, ContentHash           string
	Length                     int  // characters of the doc comment's prose
	Missing                    bool // no doc comment prose at all; else it is longer than MaxDescription
}

// reportedWhere are the entries whose documentation is reported: public and protected methods, constructors and
// types. Fields are left out, and so is private code, which nobody outside the file searches for.
const reportedWhere = `s.visibility IN ('public','protected') AND s.kind <> 'field'`

// DocIssues lists the entries of a release, in the given files, that have no description or a doc comment whose
// prose is too long to embed whole. An entry with a submitted description has neither problem.
func DocIssues(ctx context.Context, db *sql.DB, lib int64, version string, files []string) ([]DocIssue, error) {
	if len(files) == 0 {
		return nil, nil
	}
	args := []any{lib, version}
	for _, f := range files {
		args = append(args, f)
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(files)), ",")
	//nolint:gosec // G202: placeholders and a fixed condition
	query := `SELECT sv.file, s.kind, s.fqn, s.signature, s.key, s.content_hash, s.javadoc
		FROM symbol_versions sv JOIN symbols s ON s.id = sv.symbol_id JOIN versions v ON v.id = sv.version_id
		WHERE v.lib_id = ? AND v.version = ? AND sv.file IN (` + marks + `) AND ` + reportedWhere + `
		AND NOT EXISTS (SELECT 1 FROM summaries d WHERE d.lib_id = s.lib_id AND d.key = s.key AND d.content_hash = s.content_hash)
		ORDER BY sv.file, sv.line_start, s.id`
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []DocIssue
	for rows.Next() {
		var d DocIssue
		var doc string
		if err := rows.Scan(&d.File, &d.Kind, &d.FQN, &d.Signature, &d.Key, &d.ContentHash, &doc); err != nil {
			return nil, err
		}
		prose := Prose(doc)
		d.Length = utf8.RuneCountInString(prose)
		switch {
		case d.Length == 0:
			d.Missing = true
		case d.Length <= MaxDescription:
			continue
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
