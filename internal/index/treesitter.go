package index

import (
	"errors"
	"slices"
	"sync"
	"unsafe"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// tree is one parsed source with the helpers the extractors use. Close must be called: the binding has no
// finalizers, so every tree and cursor is released explicitly and the parser goes back to the pool.
type tree struct {
	src      []byte
	language unsafe.Pointer
	parser   *ts.Parser
	tree     *ts.Tree
	cursor   *ts.TreeCursor // one per tree: the binding allocates every cursor through a cgo callback
	kinds    map[uint16]string
}

// maxIdleParsers bounds the parsers kept per language between parses.
const maxIdleParsers = 8

// parsers keeps idle parsers per language: creating one costs several allocations through the binding's
// Go-side allocator. Parsers that do not fit are closed, so nothing is left to the garbage collector.
var parsers = struct {
	sync.Mutex
	idle map[unsafe.Pointer][]*ts.Parser
}{idle: map[unsafe.Pointer][]*ts.Parser{}}

func getParser(language unsafe.Pointer) (*ts.Parser, error) {
	parsers.Lock()
	if idle := parsers.idle[language]; len(idle) > 0 {
		p := idle[len(idle)-1]
		parsers.idle[language] = idle[:len(idle)-1]
		parsers.Unlock()
		return p, nil
	}
	parsers.Unlock()
	p := ts.NewParser()
	if err := p.SetLanguage(ts.NewLanguage(language)); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func putParser(language unsafe.Pointer, p *ts.Parser) {
	p.Reset()
	parsers.Lock()
	defer parsers.Unlock()
	if len(parsers.idle[language]) < maxIdleParsers {
		parsers.idle[language] = append(parsers.idle[language], p)
		return
	}
	p.Close()
}

func parse(language unsafe.Pointer, src []byte) (*tree, error) {
	p, err := getParser(language)
	if err != nil {
		return nil, err
	}
	t := p.Parse(src, nil)
	if t == nil {
		putParser(language, p)
		return nil, errors.New("the parser gave no tree")
	}
	return &tree{src: src, language: language, parser: p, tree: t, cursor: t.Walk(), kinds: map[uint16]string{}}, nil
}

func (t *tree) Close() {
	t.cursor.Close()
	t.tree.Close()
	putParser(t.language, t.parser)
}

func (t *tree) root() *ts.Node { return t.tree.RootNode() }

// text is a node's source text.
func (t *tree) text(n *ts.Node) string {
	if n == nil {
		return ""
	}
	return decode(t.src[n.StartByte():n.EndByte()])
}

// children are all children, named or not, in order.
func (t *tree) children(n *ts.Node) []*ts.Node { return pointers(n.Children(t.cursor)) }

// namedChildren are the named children, in order.
func (t *tree) namedChildren(n *ts.Node) []*ts.Node { return pointers(n.NamedChildren(t.cursor)) }

// kind is n.Kind() without converting the C string again for every node.
func (t *tree) kind(n *ts.Node) string {
	id := n.KindId()
	k, ok := t.kinds[id]
	if !ok {
		k = n.Kind()
		t.kinds[id] = k
	}
	return k
}

// collect returns the nodes of the given kinds under and including root, in the order of a stack walk that pops
// the last node and pushes its children in order (the Python-era extractors' walk). That order is right-to-left
// preorder, the reverse of left-to-right postorder, which one cursor pass gives without allocating children.
func (t *tree) collect(root *ts.Node, kinds ...string) []*ts.Node {
	c := t.cursor
	c.Reset(*root)
	var found []*ts.Node
	depth := 0
	for {
		if c.GotoFirstChild() {
			depth++
			continue
		}
		for {
			n := c.Node()
			if slices.Contains(kinds, t.kind(n)) {
				found = append(found, n)
			}
			if depth == 0 {
				slices.Reverse(found)
				return found
			}
			if c.GotoNextSibling() {
				break
			}
			c.GotoParent()
			depth--
		}
	}
}

func pointers(nodes []ts.Node) []*ts.Node {
	out := make([]*ts.Node, len(nodes))
	for i := range nodes {
		out[i] = &nodes[i]
	}
	return out
}

func field(n *ts.Node, name string) *ts.Node {
	if n == nil {
		return nil
	}
	return n.ChildByFieldName(name)
}

// startLine and endLine are 1-based.
func startLine(n *ts.Node) int { return int(n.StartPosition().Row) + 1 }
func endLine(n *ts.Node) int   { return int(n.EndPosition().Row) + 1 }
