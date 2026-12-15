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

// Pinned hashes (requirements/MANIFEST.md): the bge-small-en-v1.5 model and the ONNX Runtime 1.31.1 library of the
// amd64 image. Other architectures have no pinned library yet.
const (
	ModelSHA256        = "51f1bd0addd6e859e42c2c8021a5e5461385bb676a649f4b269aa445449f2431"
	LibrarySHA256AMD64 = "a96f132e5eb5ca04e23a7d2fc1078fb95aa591e8d71d0f237702ece3a1e0f4ea"
)

// Files of the model directory.
const (
	ModelFile     = "model_optimized.onnx"
	TokenizerFile = "tokenizer.json" //nolint:gosec // a file name, not a credential
)

// Config says where the model and the ONNX Runtime library are and which files are allowed.
type Config struct {
	// ModelDir holds ModelFile and TokenizerFile.
	ModelDir string
	// ModelSHA256 is the pinned sha256 of ModelFile (hex); required.
	ModelSHA256 string
	// Library is the path of the ONNX Runtime shared library.
	Library string
	// LibrarySHA256 is the pinned sha256 of Library (hex); required.
	LibrarySHA256 string
	// Threads bounds the runtime's intra-op threads; 0 keeps the runtime's default, one per physical core.
	Threads int
	// BatchSize is the number of texts per model run; 0 means 32.
	BatchSize int
}

// ONNX is the bge-small embedder on ONNX Runtime: [CLS] pooling, L2-normalised, Dim values. It is safe for
// concurrent use.
type ONNX struct {
	tok     *WordPiece
	session *ort.DynamicAdvancedSession
	inputs  []string // the model's inputs among input_ids, attention_mask, token_type_ids, in its order
	batch   int
}

// The runtime environment is process-wide: one library, counted users.
var (
	envMu    sync.Mutex
	envUsers int
	envLib   string
)

// OpenONNX checks the pinned hashes of the model and the library, then loads both.
func OpenONNX(c Config) (*ONNX, error) {
	model := filepath.Join(c.ModelDir, ModelFile)
	if c.ModelSHA256 == "" || c.LibrarySHA256 == "" {
		return nil, errors.New("embedder: the model and the ONNX Runtime library need pinned sha256 values " +
			"(see requirements/MANIFEST.md)")
	}
	if err := checkSHA256(model, c.ModelSHA256); err != nil {
		return nil, fmt.Errorf("embedder model: %w", err)
	}
	if err := checkSHA256(c.Library, c.LibrarySHA256); err != nil {
		return nil, fmt.Errorf("embedder runtime library: %w", err)
	}
	tok, err := LoadWordPiece(filepath.Join(c.ModelDir, TokenizerFile))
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

func newSession(c Config, model string, tok *WordPiece) (*ONNX, error) {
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
	return &ONNX{tok: tok, session: s, inputs: names, batch: cmp.Or(max(c.BatchSize, 0), 32)}, nil
}

// Close releases the session, and the runtime environment with its last user.
func (e *ONNX) Close() error {
	err := e.session.Destroy()
	releaseEnv()
	return err
}

// Model implements Embedder.
func (e *ONNX) Model() string { return "bge-small-en-v1.5" }

// Dim implements Embedder.
func (e *ONNX) Dim() int { return Dim }

// QueryPrefix is what bge-small-en-v1.5 expects in front of a short request that is compared with longer passages.
const QueryPrefix = "Represent this sentence for searching relevant passages: "

// Query implements Embedder.
func (e *ONNX) Query(text string) ([]float32, error) {
	v, err := e.Embed([]string{QueryPrefix + text})
	if err != nil {
		return nil, err
	}
	return v[0], nil
}

// Embed implements Embedder. Texts of similar length run together (less padding), in batches of BatchSize.
func (e *ONNX) Embed(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	order := make([]int, len(texts))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(utf8.RuneCountInString(texts[a]), utf8.RuneCountInString(texts[b]))
	})
	for b := 0; b < len(order); b += e.batch {
		idx := order[b:min(b+e.batch, len(order))]
		if err := e.run(texts, idx, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (e *ONNX) run(texts []string, idx []int, out [][]float32) error {
	enc := make([][]int64, len(idx))
	width := 0
	for r, i := range idx {
		enc[r] = e.tok.Encode(texts[i], MaxTokens)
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
				ids[r*width+j] = e.tok.PAD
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
	stride := Dim // [n, Dim]: already pooled
	switch {
	case len(dims) == 3 && dims[2] == Dim:
		stride = int(dims[1]) * Dim // [n, tokens, Dim]: take [CLS], the first token
	case len(dims) == 2 && dims[1] == Dim:
	default:
		return fmt.Errorf("embedder: unexpected output shape %v", dims)
	}
	for r, i := range idx {
		out[i] = normalise(data[r*stride : r*stride+Dim])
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
