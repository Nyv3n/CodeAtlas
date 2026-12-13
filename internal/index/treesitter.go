package index

import (
	"errors"
	"unsafe"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// tree is one parsed source with the helpers the extractors use. Close must be called: the binding has no
// finalizers, so every parser and tree is released explicitly.
type tree struct {
	src    []byte
	parser *ts.Parser
	tree   *ts.Tree
}

func parse(language unsafe.Pointer, src []byte) (*tree, error) {
	p := ts.NewParser()
	if err := p.SetLanguage(ts.NewLanguage(language)); err != nil {
		p.Close()
		return nil, err
	}
	t := p.Parse(src, nil)
	if t == nil {
		p.Close()
		return nil, errors.New("the parser gave no tree")
	}
	return &tree{src: src, parser: p, tree: t}, nil
}

func (t *tree) Close() {
	t.tree.Close()
	t.parser.Close()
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
func children(n *ts.Node) []*ts.Node {
	c := n.Walk()
	defer c.Close()
	nodes := n.Children(c)
	out := make([]*ts.Node, len(nodes))
	for i := range nodes {
		out[i] = &nodes[i]
	}
	return out
}

// namedChildren are the named children, in order.
func namedChildren(n *ts.Node) []*ts.Node {
	c := n.Walk()
	defer c.Close()
	nodes := n.NamedChildren(c)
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
