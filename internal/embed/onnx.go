package embed

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"unicode/utf8"

	ort "github.com/yalue/onnxruntime_go"
)

// LibrarySHA256AMD64 is the pinned hash of the ONNX Runtime 1.31.1 library of the amd64 image
// (requirements/MANIFEST.md). Other architectures have no pinned library yet.
const LibrarySHA256AMD64 = "a96f132e5eb5ca04e23a7d2fc1078fb95aa591e8d71d0f237702ece3a1e0f4ea"

// Spec describes a pinned embedding model (requirements/MANIFEST.md): its files, how its text is tokenised and
// what its vectors are.
type Spec struct {
	// Name is the model's name as stored with its vectors.
	Name string
	// ModelFile and TokenizerFile are the file names inside the model directory.
	ModelFile, TokenizerFile string
	// ModelSHA256 and TokenizerSHA256 are the pinned sha256 values (hex); TokenizerSHA256 may be empty.
	ModelSHA256, TokenizerSHA256 string
	// Dim is the vector length; MaxTokens the longest input, markers included.
	Dim, MaxTokens int
	// QueryPrefix goes in front of a request text; indexed texts get none.
	QueryPrefix string
	// BytePair selects the byte-level BPE tokenizer; otherwise the tokenizer is BERT WordPiece.
	BytePair bool
	// BatchSize is the number of texts per model run.
	BatchSize int
}

// TextModel is bge-small-en-v1.5 (BAAI, MIT; ONNX export by Qdrant): English prose. A short request against a
// description of a few lines is the matching it was trained for; requests get its search prefix.
var TextModel = Spec{ //nolint:gosec // G101: pinned file hashes, no credentials
	Name: "bge-small-en-v1.5", ModelFile: "model_optimized.onnx", TokenizerFile: "tokenizer.json",
	ModelSHA256: "51f1bd0addd6e859e42c2c8021a5e5461385bb676a649f4b269aa445449f2431",
	Dim:         384, MaxTokens: 512, BatchSize: 32,
	QueryPrefix: "Represent this sentence for searching relevant passages: ",
}

// CodeModel is gte-modernbert-base (Alibaba-NLP, Apache-2.0; the publisher's own ONNX export): source code of
// several languages and plain-language requests against it. No prefix.
var CodeModel = Spec{ //nolint:gosec // G101: pinned file hashes, no credentials
	Name: "gte-modernbert-base", ModelFile: "model.onnx", TokenizerFile: "tokenizer.json",
	ModelSHA256:     "947f31df7effaeec4edb57c50e4ed7e0f2034d9336063f92615b92e3e0d24d78",
	TokenizerSHA256: "6c8aaa9a542084f2457eab775d4eeb51f92a70c0fd9de28d5edb0ddec3c08d30",
	Dim:             768, MaxTokens: 512, BatchSize: 8, BytePair: true,
}

// Config says which model to load from where, and with which ONNX Runtime library.
type Config struct {
	// Spec is the model; ModelDir holds its files.
	Spec     Spec
	ModelDir string
	// Library is the path of the ONNX Runtime shared library.
	Library string
	// LibrarySHA256 is the pinned sha256 of Library (hex); required.
	LibrarySHA256 string
	// Threads bounds the runtime's intra-op threads; 0 keeps the runtime's default, one per physical core.
	Threads int
}

// tokenizer turns a text into the model's token ids, markers included, cut to a maximum.
type tokenizer interface {
	Encode(text string, maxTokens int) []int64
	Pad() int64
}

// ONNX is an embedder on ONNX Runtime: the first token's vector ([CLS] pooling), L2-normalised. It is safe for
// concurrent use.
type ONNX struct {
	spec    Spec
	tok     tokenizer
	session *ort.DynamicAdvancedSession
	inputs  []string // the model's inputs among input_ids, attention_mask, token_type_ids, in its order
	queries chan queryJob
	closed  chan struct{}
}

// MaxQueryBatch is how many requests waiting for the model are embedded in one run.
const MaxQueryBatch = 32

type queryJob struct {
	text string
	max  int // the longest input in tokens, markers included
	res  chan queryResult
}

type queryResult struct {
	vec []float32
	err error
}

// The runtime environment is process-wide: one library, counted users.
var (
	envMu    sync.Mutex
	envUsers int
	envLib   string
)

// OpenONNX checks the pinned hashes of the model, its tokenizer and the library, then loads them.
func OpenONNX(c Config) (*ONNX, error) {
	sp := c.Spec
	model, tokFile := filepath.Join(c.ModelDir, sp.ModelFile), filepath.Join(c.ModelDir, sp.TokenizerFile)
	if sp.ModelSHA256 == "" || c.LibrarySHA256 == "" || sp.Dim <= 0 || sp.MaxTokens <= 2 {
		return nil, errors.New("embedder: the model and the ONNX Runtime library need pinned sha256 values " +
			"(see requirements/MANIFEST.md)")
	}
	if err := checkSHA256(model, sp.ModelSHA256); err != nil {
		return nil, fmt.Errorf("embedder model %s: %w", sp.Name, err)
	}
	if sp.TokenizerSHA256 != "" {
		if err := checkSHA256(tokFile, sp.TokenizerSHA256); err != nil {
			return nil, fmt.Errorf("embedder tokenizer of %s: %w", sp.Name, err)
		}
	}
	if err := checkSHA256(c.Library, c.LibrarySHA256); err != nil {
		return nil, fmt.Errorf("embedder runtime library: %w", err)
	}
	var tok tokenizer
	var err error
	if sp.BytePair {
		tok, err = LoadBPE(tokFile)
	} else {
		tok, err = LoadWordPiece(tokFile)
	}
	if err != nil {
		return nil, fmt.Errorf("embedder: %w", err)
	}
	if err := acquireEnv(c.Library); err != nil {
		return nil, err
	}
	e, err := newSession(c, model, tok)
	if err != nil {
		releaseEnv()
		return nil, err
	}
	return e, nil
}

func newSession(c Config, model string, tok tokenizer) (*ONNX, error) {
	ins, outs, err := ort.GetInputOutputInfo(model)
	if err != nil {
		return nil, fmt.Errorf("embedder: reading %s: %w", model, err)
	}
	if len(outs) == 0 {
		return nil, fmt.Errorf("embedder: %s has no outputs", model)
	}
	known := map[string]bool{"input_ids": true, "attention_mask": true, "token_type_ids": true}
	var names []string
	for _, in := range ins {
		if !known[in.Name] {
			return nil, fmt.Errorf("embedder: %s has an unexpected input %q", model, in.Name)
		}
		names = append(names, in.Name)
	}
	opts, err := ort.NewSessionOptions()
	if err != nil {
		return nil, fmt.Errorf("embedder: %w", err)
	}
	defer func() { _ = opts.Destroy() }()
	if c.Threads > 0 {
		if err := opts.SetIntraOpNumThreads(c.Threads); err != nil {
			return nil, fmt.Errorf("embedder: %w", err)
		}
	}
	if err := opts.SetInterOpNumThreads(1); err != nil {
		return nil, fmt.Errorf("embedder: %w", err)
	}
	s, err := ort.NewDynamicAdvancedSession(model, names, []string{outs[0].Name}, opts)
	if err != nil {
		return nil, fmt.Errorf("embedder: loading %s: %w", model, err)
	}
	e := &ONNX{spec: c.Spec, tok: tok, session: s, inputs: names, queries: make(chan queryJob, 4*MaxQueryBatch),
		closed: make(chan struct{})}
	go e.serveQueries()
	return e, nil
}

// serveQueries embeds the requests' texts one run at a time: whatever arrived while the model was busy forms the
// next batch. Concurrent runs on one session share its threads and slow each other down far more than they gain,
// so searches arriving together are answered together instead.
func (e *ONNX) serveQueries() {
	for {
		var jobs []queryJob
		select {
		case <-e.closed:
			return
		case j := <-e.queries:
			jobs = append(jobs, j)
		}
	drain:
		for len(jobs) < MaxQueryBatch {
			select {
			case j := <-e.queries:
				jobs = append(jobs, j)
			default:
				break drain
			}
		}
		texts, maxes := make([]string, len(jobs)), make([]int, len(jobs))
		for i, j := range jobs {
			texts[i], maxes[i] = j.text, j.max
		}
		vs, err := e.embed(texts, maxes)
		for i, j := range jobs {
			if err != nil {
				j.res <- queryResult{err: err}
				continue
			}
			j.res <- queryResult{vec: vs[i]}
		}
	}
}

// Close releases the session, and the runtime environment with its last user.
func (e *ONNX) Close() error {
	close(e.closed)
	err := e.session.Destroy()
	releaseEnv()
	return err
}

// Model implements Embedder.
func (e *ONNX) Model() string { return e.spec.Name }

// Dim implements Embedder.
func (e *ONNX) Dim() int { return e.spec.Dim }

// Query implements Embedder.
func (e *ONNX) Query(text string) ([]float32, error) { return e.QueryCut(text, e.spec.MaxTokens) }

// QueryCut implements Cutter: Query with the text cut at maxTokens (markers included; at most the model's input
// length). A shorter cut costs less: the model's time grows with the tokens it reads.
func (e *ONNX) QueryCut(text string, maxTokens int) ([]float32, error) {
	if maxTokens <= 2 || maxTokens > e.spec.MaxTokens {
		maxTokens = e.spec.MaxTokens
	}
	job := queryJob{text: e.spec.QueryPrefix + text, max: maxTokens, res: make(chan queryResult, 1)}
	select {
	case e.queries <- job:
	case <-e.closed:
		return nil, errors.New("embedder: closed")
	}
	select {
	case r := <-job.res:
		return r.vec, r.err
	case <-e.closed:
		return nil, errors.New("embedder: closed")
	}
}

// Embed implements Embedder. Texts of similar length run together (less padding), in batches of BatchSize.
func (e *ONNX) Embed(texts []string) ([][]float32, error) { return e.embed(texts, nil) }

// embed is Embed with a cut per text (nil: the model's input length for all).
func (e *ONNX) embed(texts []string, maxes []int) ([][]float32, error) {
	out := make([][]float32, len(texts))
	order := make([]int, len(texts))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(utf8.RuneCountInString(texts[a]), utf8.RuneCountInString(texts[b]))
	})
	batch := cmp.Or(max(e.spec.BatchSize, 0), 32)
	for b := 0; b < len(order); b += batch {
		idx := order[b:min(b+batch, len(order))]
		if err := e.run(texts, maxes, idx, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (e *ONNX) run(texts []string, maxes []int, idx []int, out [][]float32) error {
	enc := make([][]int64, len(idx))
	width := 0
	for r, i := range idx {
		cut := e.spec.MaxTokens
		if maxes != nil {
			cut = maxes[i]
		}
		enc[r] = e.tok.Encode(texts[i], cut)
		width = max(width, len(enc[r]))
	}
	n := len(idx)
	ids := make([]int64, n*width)
	mask := make([]int64, n*width)
	for r, row := range enc {
		for j := range width {
			if j < len(row) {
				ids[r*width+j], mask[r*width+j] = row[j], 1
			} else {
				ids[r*width+j] = e.tok.Pad()
			}
		}
	}
	feed := map[string][]int64{"input_ids": ids, "attention_mask": mask, "token_type_ids": make([]int64, n*width)}
	shape := ort.NewShape(int64(n), int64(width))
	inputs := make([]ort.Value, len(e.inputs))
	defer func() {
		for _, v := range inputs {
			if v != nil {
				_ = v.Destroy()
			}
		}
	}()
	for k, name := range e.inputs {
		t, err := ort.NewTensor(shape, feed[name])
		if err != nil {
			return fmt.Errorf("embedder: %w", err)
		}
		inputs[k] = t
	}
	outputs := []ort.Value{nil}
	if err := e.session.Run(inputs, outputs); err != nil {
		return fmt.Errorf("embedder: running the model: %w", err)
	}
	defer func() { _ = outputs[0].Destroy() }()
	hidden, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return fmt.Errorf("embedder: the model's output is %T, not a float32 tensor", outputs[0])
	}
	data, dims := hidden.GetData(), hidden.GetShape()
	dim := e.spec.Dim
	stride := dim // [n, dim]: already pooled
	switch {
	case len(dims) == 3 && int(dims[2]) == dim:
		stride = int(dims[1]) * dim // [n, tokens, dim]: take [CLS], the first token
	case len(dims) == 2 && int(dims[1]) == dim:
	default:
		return fmt.Errorf("embedder: unexpected output shape %v", dims)
	}
	for r, i := range idx {
		out[i] = normalise(data[r*stride : r*stride+dim])
	}
	return nil
}

// normalise returns v / (‖v‖ + 1e-12) as a new slice.
func normalise(v []float32) []float32 {
	var s float64
	for _, x := range v {
		s += float64(x) * float64(x)
	}
	n := math.Sqrt(s) + 1e-12
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / n)
	}
	return out
}

func acquireEnv(lib string) error {
	envMu.Lock()
	defer envMu.Unlock()
	if envUsers > 0 {
		if lib != envLib {
			return fmt.Errorf("embedder: ONNX Runtime is already loaded from %s, not %s", envLib, lib)
		}
		envUsers++
		return nil
	}
	ort.SetSharedLibraryPath(lib)
	if err := ort.InitializeEnvironment(); err != nil {
		return fmt.Errorf("embedder: loading ONNX Runtime from %s: %w", lib, err)
	}
	if err := ort.DisableTelemetry(); err != nil { // the service sends nothing anywhere it was not told to
		_ = ort.DestroyEnvironment()
		return fmt.Errorf("embedder: turning off ONNX Runtime telemetry: %w", err)
	}
	envUsers, envLib = 1, lib
	return nil
}

func releaseEnv() {
	envMu.Lock()
	defer envMu.Unlock()
	if envUsers--; envUsers == 0 {
		_ = ort.DestroyEnvironment()
	}
}

// checkSHA256 refuses a file whose sha256 differs from the pinned one.
func checkSHA256(path, want string) error {
	f, err := os.Open(path) //nolint:gosec // operator configuration, checked against a pinned hash
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s has sha256 %s, not the pinned %s; refusing to load it", path, got, want)
	}
	return nil
}
