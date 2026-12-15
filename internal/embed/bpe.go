package embed

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// BPE is byte-level BPE tokenisation as the Hugging Face tokenizers library does it for a tokenizer.json with an
// NFC normalizer, added tokens, a ByteLevel pre-tokenizer (GPT-2 pattern, no prefix space) and a BPE model, wrapped
// as [CLS] text [SEP]: the tokenizer of ModernBERT models. It is safe for concurrent use.
type BPE struct {
	vocab map[string]int64
	ranks map[[2]string]int // merge → its rank; lower merges first
	// raw are the added tokens matched in the text as sent (the special tokens); normalized those matched after
	// normalisation (runs of spaces, placeholders).
	raw, normalized addedSet
	cls, sep, pad   int64

	mu    sync.RWMutex
	cache map[string][]int64
}

// bpeCacheWords bounds the memo of tokenised words.
const bpeCacheWords = 200_000

type addedToken struct {
	id     int64
	text   string
	lstrip bool
	rstrip bool
	single bool
}

// addedSet finds added tokens in a text: leftmost first, the longest of those that start at a position.
type addedSet struct {
	byFirst [256][]addedToken // by first byte, longest first
}

func (s *addedSet) add(t addedToken) {
	if t.text == "" {
		return
	}
	b := t.text[0]
	s.byFirst[b] = append(s.byFirst[b], t)
	sort.SliceStable(s.byFirst[b], func(i, j int) bool { return len(s.byFirst[b][i].text) > len(s.byFirst[b][j].text) })
}

type piece struct {
	id   int64 // an added token's id; -1 for text
	text string
}

// split cuts text at the set's tokens, as the library's AddedVocabulary does.
func (s *addedSet) split(text string) []piece {
	var out []piece
	done := 0 // end of the last match
	for i := 0; i < len(text); {
		var hit *addedToken
		for k := range s.byFirst[text[i]] {
			t := &s.byFirst[text[i]][k]
			if strings.HasPrefix(text[i:], t.text) {
				hit = t
				break
			}
		}
		if hit == nil {
			i++
			continue
		}
		start, stop := i, i+len(hit.text)
		if hit.single && (!wordBoundaryBefore(text[:start]) || !wordBoundaryAfter(text[stop:])) {
			i++
			continue
		}
		if hit.lstrip {
			start = max(len(strings.TrimRightFunc(text[:start], unicode.IsSpace)), done)
		}
		if hit.rstrip {
			stop = len(text) - len(strings.TrimLeftFunc(text[stop:], unicode.IsSpace))
		}
		if done < start {
			out = append(out, piece{-1, text[done:start]})
		}
		out = append(out, piece{hit.id, ""})
		done, i = stop, stop
	}
	if done < len(text) {
		out = append(out, piece{-1, text[done:]})
	}
	return out
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func wordBoundaryBefore(s string) bool {
	r, _ := utf8.DecodeLastRuneInString(s)
	return s == "" || !isWordRune(r)
}

func wordBoundaryAfter(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return s == "" || !isWordRune(r)
}

// bpeFile is the part of tokenizer.json the tokenizer reads.
type bpeFile struct {
	AddedTokens []struct {
		ID         int64  `json:"id"`
		Content    string `json:"content"`
		SingleWord bool   `json:"single_word"`
		Lstrip     bool   `json:"lstrip"`
		Rstrip     bool   `json:"rstrip"`
		Normalized bool   `json:"normalized"`
	} `json:"added_tokens"`
	Normalizer *struct {
		Type string `json:"type"`
	} `json:"normalizer"`
	PreTokenizer *struct {
		Type           string `json:"type"`
		AddPrefixSpace bool   `json:"add_prefix_space"`
		UseRegex       *bool  `json:"use_regex"`
	} `json:"pre_tokenizer"`
	Model struct {
		Type                    string           `json:"type"`
		Vocab                   map[string]int64 `json:"vocab"`
		Merges                  []json.RawMessage
		UnkToken                *string  `json:"unk_token"`
		ContinuingSubwordPrefix *string  `json:"continuing_subword_prefix"`
		EndOfWordSuffix         *string  `json:"end_of_word_suffix"`
		Dropout                 *float64 `json:"dropout"`
		ByteFallback            bool     `json:"byte_fallback"`
		IgnoreMerges            bool     `json:"ignore_merges"`
	} `json:"model"`
}

// LoadBPE reads a tokenizer.json of the shape described at BPE and refuses any other, naming what differs.
func LoadBPE(path string) (*BPE, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the model directory is operator configuration
	if err != nil {
		return nil, fmt.Errorf("tokenizer: %w", err)
	}
	var f bpeFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("tokenizer %s: %w", path, err)
	}
	m := f.Model
	var bad []string
	if m.Type != "BPE" || len(m.Vocab) == 0 {
		bad = append(bad, "the model is not BPE with a vocabulary")
	}
	if f.Normalizer == nil || f.Normalizer.Type != "NFC" {
		bad = append(bad, "the normalizer is not NFC")
	}
	if p := f.PreTokenizer; p == nil || p.Type != "ByteLevel" || p.AddPrefixSpace || p.UseRegex != nil && !*p.UseRegex {
		bad = append(bad, "the pre-tokenizer is not ByteLevel without a prefix space")
	}
	if m.UnkToken != nil || m.ContinuingSubwordPrefix != nil || m.EndOfWordSuffix != nil || m.Dropout != nil || m.ByteFallback || m.IgnoreMerges {
		bad = append(bad, "the BPE model uses an option this tokenizer does not implement")
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("tokenizer %s: %s", path, strings.Join(bad, "; "))
	}
	t := &BPE{vocab: m.Vocab, ranks: make(map[[2]string]int, len(m.Merges)), cache: map[string][]int64{}}
	for i, raw := range m.Merges {
		var pair []string
		if err := json.Unmarshal(raw, &pair); err != nil { // the older form: "a b"
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return nil, fmt.Errorf("tokenizer %s: merge %d is neither a pair nor a string", path, i)
			}
			pair = strings.SplitN(s, " ", 2)
		}
		if len(pair) != 2 {
			return nil, fmt.Errorf("tokenizer %s: merge %d is not a pair", path, i)
		}
		t.ranks[[2]string{pair[0], pair[1]}] = i
	}
	ids := map[string]int64{}
	for _, a := range f.AddedTokens {
		ids[a.Content] = a.ID
		tok := addedToken{id: a.ID, text: a.Content, lstrip: a.Lstrip, rstrip: a.Rstrip, single: a.SingleWord}
		if a.Normalized {
			tok.text = norm.NFC.String(tok.text)
			t.normalized.add(tok)
		} else {
			t.raw.add(tok)
		}
	}
	var ok [3]bool
	t.cls, ok[0] = ids["[CLS]"]
	t.sep, ok[1] = ids["[SEP]"]
	t.pad, ok[2] = ids["[PAD]"]
	if !ok[0] || !ok[1] || !ok[2] {
		return nil, errors.New("tokenizer " + path + ": [CLS], [SEP] or [PAD] is missing from the added tokens")
	}
	return t, nil
}

// Pad is the id of the padding token.
func (t *BPE) Pad() int64 { return t.pad }

// Encode returns the token ids of text as [CLS] … [SEP], cut to at most maxTokens.
func (t *BPE) Encode(text string, maxTokens int) []int64 {
	ids := []int64{t.cls}
	room := max(maxTokens-2, 0)
pieces:
	for _, p := range t.raw.split(text) {
		if p.id >= 0 {
			ids = append(ids, p.id)
			continue
		}
		for _, q := range t.normalized.split(norm.NFC.String(p.text)) {
			if q.id >= 0 {
				ids = append(ids, q.id)
			} else {
				ids = t.words(ids, q.text, room+1)
			}
			if len(ids)-1 >= room {
				break pieces // the rest would be cut anyway
			}
		}
	}
	if len(ids)-1 > room {
		ids = ids[:room+1]
	}
	return append(ids, t.sep)
}

// words appends the ids of a text without added tokens, word by word, until ids holds limit ids.
func (t *BPE) words(ids []int64, text string, limit int) []int64 {
	for len(text) > 0 && len(ids) < limit {
		n := nextWord(text)
		ids = append(ids, t.word(text[:n])...)
		text = text[n:]
	}
	return ids
}

// nextWord is the length in bytes of the first match of the GPT-2 pattern in s (s is not empty):
//
//	's|'t|'re|'ve|'m|'ll|'d| ?\p{L}+| ?\p{N}+| ?[^\s\p{L}\p{N}]+|\s+(?!\S)|\s+
func nextWord(s string) int {
	if s[0] == '\'' {
		for _, c := range [...]string{"'s", "'t", "'re", "'ve", "'m", "'ll", "'d"} {
			if strings.HasPrefix(s, c) {
				return len(c)
			}
		}
	}
	lead := 0
	if s[0] == ' ' {
		lead = 1
	}
	if lead < len(s) {
		r, _ := utf8.DecodeRuneInString(s[lead:])
		class := classOf(r)
		if class != classSpace {
			n := lead
			for n < len(s) {
				r, size := utf8.DecodeRuneInString(s[n:])
				if classOf(r) != class {
					break
				}
				n += size
			}
			return n
		}
	}
	// a run of whitespace: all of it at the end of the text, else all but its last character, which may lead the
	// next word; a single whitespace character stands alone
	n, last := 0, 0
	for n < len(s) {
		r, size := utf8.DecodeRuneInString(s[n:])
		if !unicode.IsSpace(r) {
			break
		}
		last = n
		n += size
	}
	if n == len(s) || last == 0 {
		return n
	}
	return last
}

const (
	classOther = iota
	classLetter
	classNumber
	classSpace
)

func classOf(r rune) int {
	switch {
	case unicode.IsSpace(r):
		return classSpace
	case unicode.IsLetter(r):
		return classLetter
	case unicode.IsNumber(r):
		return classNumber
	}
	return classOther
}

// byteChars maps each byte to its character in the byte-level alphabet: printable Latin-1 bytes stand for
// themselves, the others are moved to U+0100 and up.
var byteChars = func() (m [256]string) {
	n := 0
	for b := range 256 {
		if b >= 33 && b <= 126 || b >= 161 && b <= 172 || b >= 174 {
			m[b] = string(rune(b))
		} else {
			m[b] = string(rune(256 + n))
			n++
		}
	}
	return m
}()

// word returns the ids of one pre-tokenised word.
func (t *BPE) word(w string) []int64 {
	t.mu.RLock()
	ids, ok := t.cache[w]
	t.mu.RUnlock()
	if ok {
		return ids
	}
	syms := make([]string, len(w))
	for i := range len(w) {
		syms[i] = byteChars[w[i]]
	}
	for len(syms) > 1 {
		best, at := -1, -1
		for i := 0; i+1 < len(syms); i++ {
			if r, ok := t.ranks[[2]string{syms[i], syms[i+1]}]; ok && (best < 0 || r < best) {
				best, at = r, i
			}
		}
		if at < 0 {
			break
		}
		a, b := syms[at], syms[at+1]
		out := syms[:0]
		for i := 0; i < len(syms); i++ {
			if i+1 < len(syms) && syms[i] == a && syms[i+1] == b {
				out = append(out, a+b)
				i++
			} else {
				out = append(out, syms[i])
			}
		}
		syms = out
	}
	ids = make([]int64, 0, len(syms))
	for _, s := range syms {
		if id, ok := t.vocab[s]; ok {
			ids = append(ids, id)
		}
	}
	if len(w) <= 64 {
		t.mu.Lock()
		if len(t.cache) >= bpeCacheWords {
			t.cache = map[string][]int64{}
		}
		t.cache[w] = ids
		t.mu.Unlock()
	}
	return ids
}
