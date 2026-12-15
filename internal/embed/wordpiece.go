// Package embed turns text into vectors: the BERT WordPiece tokenizer of the embedding model and the embedders
// that use it.
package embed

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// MaxTokens is the model's input length, including the [CLS] and [SEP] markers.
const MaxTokens = 512

// WordPiece is BERT tokenisation as the Hugging Face tokenizers library does it for an uncased model: clean the
// text, space out CJK characters, strip accents, lower-case, split on whitespace and punctuation, then take the
// longest matching word pieces from the vocabulary.
type WordPiece struct {
	vocab        map[string]int64
	lowercase    bool
	stripAccents bool
	unk          int64
	prefix       string
	maxChars     int
	// CLS, SEP and PAD are the ids of the special tokens.
	CLS, SEP, PAD int64
}

// tokenizerFile is the part of tokenizer.json the tokenizer reads.
type tokenizerFile struct {
	Model struct {
		Vocab                   map[string]int64 `json:"vocab"`
		UnkToken                *string          `json:"unk_token"`
		ContinuingSubwordPrefix *string          `json:"continuing_subword_prefix"`
		MaxInputCharsPerWord    *int             `json:"max_input_chars_per_word"`
	} `json:"model"`
	Normalizer *struct {
		Lowercase    *bool `json:"lowercase"`
		StripAccents *bool `json:"strip_accents"`
	} `json:"normalizer"`
}

// Pad is the id of the padding token.
func (wp *WordPiece) Pad() int64 { return wp.PAD }

// LoadWordPiece reads a tokenizer.json of a BERT WordPiece model.
func LoadWordPiece(path string) (*WordPiece, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the model directory is operator configuration
	if err != nil {
		return nil, fmt.Errorf("tokenizer: %w", err)
	}
	var f tokenizerFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("tokenizer %s: %w", path, err)
	}
	if len(f.Model.Vocab) == 0 {
		return nil, fmt.Errorf("tokenizer %s: no vocabulary", path)
	}
	wp := &WordPiece{vocab: f.Model.Vocab, lowercase: true, unk: 0, prefix: "##", maxChars: 100}
	if n := f.Normalizer; n != nil && n.Lowercase != nil {
		wp.lowercase = *n.Lowercase
	}
	wp.stripAccents = wp.lowercase // the library's default: strip accents exactly when lower-casing
	if n := f.Normalizer; n != nil && n.StripAccents != nil {
		wp.stripAccents = *n.StripAccents
	}
	unk := "[UNK]"
	if f.Model.UnkToken != nil {
		unk = *f.Model.UnkToken
	}
	if f.Model.ContinuingSubwordPrefix != nil {
		wp.prefix = *f.Model.ContinuingSubwordPrefix
	}
	if f.Model.MaxInputCharsPerWord != nil {
		wp.maxChars = *f.Model.MaxInputCharsPerWord
	}
	var ok [3]bool
	wp.unk, ok[0] = wp.vocab[unk]
	wp.CLS, ok[1] = wp.vocab["[CLS]"]
	wp.SEP, ok[2] = wp.vocab["[SEP]"]
	if !ok[0] || !ok[1] || !ok[2] {
		return nil, errors.New("tokenizer " + path + ": the vocabulary lacks " + unk + ", [CLS] or [SEP]")
	}
	wp.PAD = wp.vocab["[PAD]"]
	return wp, nil
}

// Encode returns the token ids of text framed by [CLS] and [SEP], cut to maxTokens ids in all.
func (wp *WordPiece) Encode(text string, maxTokens int) []int64 {
	ids := []int64{wp.CLS}
	budget := maxTokens - 2
	for _, w := range words(wp.normalize(text)) {
		ps := wp.pieces(w)
		if len(ids)-1+len(ps) > budget {
			ids = append(ids, ps[:budget-(len(ids)-1)]...)
			break
		}
		ids = append(ids, ps...)
	}
	return append(ids, wp.SEP)
}

// normalize drops NUL, U+FFFD and control characters, turns tabs, line breaks and space separators into spaces,
// spaces out CJK ideographs, then strips accents (NFD without nonspacing marks) and lower-cases.
func (wp *WordPiece) normalize(text string) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case r == 0 || r == unicode.ReplacementChar:
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteByte(' ')
		case unicode.In(r, unicode.C):
		case unicode.Is(unicode.Zs, r):
			b.WriteByte(' ')
		case isCJK(r):
			b.WriteByte(' ')
			b.WriteRune(r)
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	if wp.stripAccents {
		var s strings.Builder
		for _, r := range norm.NFD.String(out) {
			if !unicode.Is(unicode.Mn, r) {
				s.WriteRune(r)
			}
		}
		out = s.String()
	}
	if wp.lowercase {
		out = lower(out)
	}
	return out
}

// lower lower-cases like Python's str.lower: per character, with the one multi-character mapping (U+0130) and
// the final-sigma rule.
func lower(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		switch {
		case r == 'İ':
			b.WriteString("i̇")
		case r == 'Σ' && finalSigma(rs, i):
			b.WriteRune('ς')
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// finalSigma reports whether the capital sigma at i ends a word: a cased letter before it (skipping
// case-ignorable characters) and none after it.
func finalSigma(rs []rune, i int) bool {
	cased := func(r rune) bool { return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) }
	ignorable := func(r rune) bool {
		return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk) || r == '\'' || r == '.' || r == ':'
	}
	before := false
	for j := i - 1; j >= 0; j-- {
		if ignorable(rs[j]) {
			continue
		}
		before = cased(rs[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(rs); j++ {
		if ignorable(rs[j]) {
			continue
		}
		return !cased(rs[j])
	}
	return true
}

// words splits on whitespace and makes every punctuation character a word of its own.
func words(text string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range text {
		switch {
		case isSpace(r):
			flush()
		case isPunct(r):
			flush()
			out = append(out, string(r))
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return out
}

// pieces is the greedy longest-match WordPiece split of one word; a word with an unknown part is [UNK].
func (wp *WordPiece) pieces(word string) []int64 {
	rs := []rune(word)
	if len(rs) > wp.maxChars {
		return []int64{wp.unk}
	}
	var ids []int64
	for start := 0; start < len(rs); {
		end, found := len(rs), int64(-1)
		for start < end {
			piece := string(rs[start:end])
			if start > 0 {
				piece = wp.prefix + piece
			}
			if id, ok := wp.vocab[piece]; ok {
				found = id
				break
			}
			end--
		}
		if found < 0 {
			return []int64{wp.unk}
		}
		ids = append(ids, found)
		start = end
	}
	return ids
}

// isSpace is Python's str.isspace for one character.
func isSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// isPunct is ASCII punctuation and symbols, or any Unicode punctuation category.
func isPunct(r rune) bool {
	if (r >= 33 && r <= 47) || (r >= 58 && r <= 64) || (r >= 91 && r <= 96) || (r >= 123 && r <= 126) {
		return true
	}
	return unicode.IsPunct(r)
}

// isCJK reports the CJK ideograph blocks BERT spaces out.
func isCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x20000 && r <= 0x2A6DF) ||
		(r >= 0x2A700 && r <= 0x2B73F) || (r >= 0x2B740 && r <= 0x2B81F) || (r >= 0x2B820 && r <= 0x2CEAF) ||
		(r >= 0xF900 && r <= 0xFAFF) || (r >= 0x2F800 && r <= 0x2FA1F)
}
