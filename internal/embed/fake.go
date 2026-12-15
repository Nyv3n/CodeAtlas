package embed

import (
	"crypto/sha1" //nolint:gosec // a hash for spreading words over dimensions, not for security
	"encoding/binary"
	"math"
	"strings"
)

// Dim is the vector length of the text model (bge-small-en-v1.5) and of the Fake.
const Dim = 384

// Embedder turns texts into L2-normalised vectors of Dim() values. Vectors of different models are never compared:
// every stored vector records Model().
type Embedder interface {
	// Model names the model; it is stored with every vector made by it.
	Model() string
	// Dim is the length of its vectors.
	Dim() int
	// Embed returns one vector per indexed text, in order.
	Embed(texts []string) ([][]float32, error)
	// Query embeds a single request text, with the model's search prefix where it has one.
	Query(text string) ([]float32, error)
}

// Cutter is an embedder that can read less of a request text than its input length.
type Cutter interface {
	// QueryCut is Query with the text cut at maxTokens, markers included.
	QueryCut(text string, maxTokens int) ([]float32, error)
}

// Fake is the deterministic stand-in for tests and demo data: a normalised bag of hashed words, so texts that
// share words are close. It equals the Python-era FakeEmbedder value for value. Name tells two fakes apart, as two
// models are ("" is "fake").
type Fake struct{ Name string }

// Model implements Embedder.
func (f Fake) Model() string {
	if f.Name != "" {
		return f.Name
	}
	return "fake"
}

// Dim implements Embedder.
func (Fake) Dim() int { return Dim }

// Embed implements Embedder.
func (Fake) Embed(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = fakeVector(t)
	}
	return out, nil
}

// Query implements Embedder.
func (Fake) Query(text string) ([]float32, error) { return fakeVector(text), nil }

func fakeVector(text string) []float32 {
	v := make([]float32, Dim)
	for _, w := range fakeWords(text) {
		h := sha1.Sum([]byte(w)) //nolint:gosec // see the import
		for j := 0; j < 12; j += 2 {
			d := int(binary.BigEndian.Uint16(h[j:])) % Dim
			if h[12+j/2]&1 != 0 {
				v[d]++
			} else {
				v[d]--
			}
		}
	}
	var sum float32
	for _, x := range v {
		sum += x * x
	}
	if n := float32(math.Sqrt(float64(sum))); n != 0 {
		for i := range v {
			v[i] /= n
		}
	}
	return v
}

// fakeWords splits camelCase (a lower-case letter or digit followed by an ASCII capital), lower-cases, and keeps
// runs of [a-z0-9] of at least two characters.
func fakeWords(text string) []string {
	var b strings.Builder
	var prev rune
	for i, r := range text {
		if i > 0 && r >= 'A' && r <= 'Z' && (prev >= 'a' && prev <= 'z' || prev >= '0' && prev <= '9') {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		prev = r
	}
	var words []string
	start := -1
	low := lower(b.String()) // Python str.lower, as the tokenizer uses it
	for i := 0; i <= len(low); i++ {
		alnum := i < len(low) && (low[i] >= 'a' && low[i] <= 'z' || low[i] >= '0' && low[i] <= '9')
		switch {
		case alnum && start < 0:
			start = i
		case !alnum && start >= 0:
			if i-start >= 2 {
				words = append(words, low[start:i])
			}
			start = -1
		}
	}
	return words
}
