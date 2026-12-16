package service

import (
	"context"
	"fmt"
	"strings"

	"codeatlas/internal/domain"
	"codeatlas/internal/search"
)

// What CodeAtlas tells an agent in more than one place: after a file is indexed (the reindex tool and the editor
// hook answer with the same steps) and in the memory block (the connect text points to it, the website shows it).

// DocWording is how to word a doc comment or description so that its beginning carries the meaning.
const DocWording = "the first sentence says what it does, in the words someone searching would use, and stands on " +
	"its own; behaviour, not implementation; do not repeat the name or the types; one to three sentences"

// ReindexSteps are the steps expected after an indexing answer, one sentence each: fix calls that do not exist,
// document what has no doc comment, and send a shorter description for a doc comment too long to embed whole.
func ReindexSteps(o map[string]any) []string {
	var steps []string
	again := false
	if len(objList(o["problems"])) > 0 {
		steps = append(steps, "Fix the listed problems (these calls do not exist in the indexed code; look the API up "+
			"with search or get_type).")
		again = true
	}
	if len(objList(o["missing_docs"])) > 0 {
		dc, _ := o["doc_comment"].(string)
		if dc == "" {
			dc = "doc comment"
		}
		steps = append(steps, "Give each entry in missing_docs a "+dc+" so later searches find it: "+DocWording+".")
		again = true
	}
	if again {
		steps = append(steps, "Then send the file again (call reindex, or write the file when the editor hook is set up).")
	}
	if len(objList(o["long_docs"])) > 0 {
		lib, _ := o["library"].(string)
		steps = append(steps, fmt.Sprintf("The doc comments in long_docs are longer than %d characters, so only their "+
			"beginning is searchable: for each, send a shorter description with the same meaning through "+
			"submit_descriptions (library %q, its key and content_hash) and leave the comment in the source as it is.",
			MaxDescription, lib))
	}
	return steps
}

func objList(v any) []map[string]any {
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		out := make([]map[string]any, 0, len(x))
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

// MemoryBlockVersion is the version of the memory block. It rises when the rules in the block change, so an agent
// that compares it with the version in its memory file replaces an outdated block.
const MemoryBlockVersion = 1

// MemoryBlockMarker is the line an agent looks for in its memory file.
func MemoryBlockMarker() string { return fmt.Sprintf("CodeAtlas rules v%d", MemoryBlockVersion) }

// MemoryBlock is a short text for the agent's memory file (CLAUDE.md, AGENTS.md or what the client loads at the
// start of every session). The connect text can be cut short or pushed out of a long session; the memory file is
// loaded every time. The block holds what does not change: that the project uses CodeAtlas, the rules and a
// version. It names no libraries and no state: those change and arrive fresh on every connect.
func MemoryBlock() string {
	m := MemoryBlockMarker()
	return strings.Join([]string{
		"<!-- " + m + ": start -->",
		"## CodeAtlas (" + strings.TrimPrefix(m, "CodeAtlas ") + ")",
		"",
		"This project uses CodeAtlas, an index of its private libraries and its own code, through the MCP server of that name.",
		"",
		"- Before writing a helper or calling a library API, call `search` with the behaviour in plain words (`query`) and a sketch of the method you expect (`code`), in one call.",
		"- Read the promising results with `get_symbol` and judge by the source, never by the name or the label alone. If it does the job, call it. If it does part of the job, wrap or combine it and write only the missing part. Write new code only when nothing fits or the search says that nothing similar exists.",
		"- Give every new method and class a doc comment that says what it does:",
		"  - The first sentence says what it does, in plain words, and stands on its own.",
		"  - Describe behaviour, not implementation: what happens, not how the code does it.",
		"  - Use the words someone searching would use and name the things it acts on.",
		"  - Add a condition or result only when it sets the method apart.",
		"  - Do not repeat the method name, the parameter types or the return type.",
		fmt.Sprintf("  - One to three sentences, at most %d characters.", MaxDescription),
		"- After writing or changing a source file, call `reindex` with it, unless the editor hook sends it. Fix what the answer reports (calls that do not exist, missing or too long doc comments) until nothing is reported.",
		"- Never index existing code on your own initiative. Ask first whether to index it, then which methods: the whole project, certain packages or classes, or a list. Then treat every chosen method the same way: read it, write a doc comment if it has none, write the file, fix what is reported.",
		"- When the connect text of CodeAtlas names a newer rules version than this block, call `memory_block` and replace this block once the user agrees.",
		"<!-- " + m + ": end -->",
	}, "\n")
}

// MemoryBlock answers the memory block to a connected agent, with how to use it.
func (r *Retrieval) MemoryBlock(ctx context.Context, c Caller) (any, error) {
	return r.run(ctx, c, logged{tool: "memory_block"}, func(search.Scope, domain.Member) (any, error) {
		b := TheMemoryBlock()
		return search.Obj{"version": b.Version, "marker": b.Marker, "text": b.Text,
			"how": "Ask the user first. Once they agree, write `text` into the project's memory file (CLAUDE.md, AGENTS.md or " +
				"what your client loads at the start of a session), replacing an older CodeAtlas block between its start and end lines."}, nil
	})
}
