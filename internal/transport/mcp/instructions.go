package mcp

import (
	"fmt"
	"strings"

	"codeatlas/internal/service"
)

// What the server tells an agent about how to work with it. The connection text is sent when a client connects:
// the workflow, then a block about the project. Clients cut long instructions (some at 4,096 characters, some
// earlier), so it stays under maxInstructions; details live in the tool descriptions. A server cannot compel a
// client: this is guidance placed where the agent reads it, at connection time and in every answer (nextStep).

const maxInstructions = 2000

const workflow = "CodeAtlas: index of PRIVATE libraries you have never seen (signatures, source, real call sites). " +
	"RULES for this project:\n" +
	"1. BEFORE writing a helper or calling an API of an indexed library: `search` (describe the behaviour in " +
	"`query` and sketch the method you expect in `code`, in one call).\n" +
	"2. Read the promising results with `get_symbol` and judge by the SOURCE, not the name or label. EXISTS -> call " +
	"it, do not rewrite it. PARTLY (usual) -> wrap or compose it, write only the missing part. NO, or the search " +
	"says 'nothing similar' -> write it yourself.\n" +
	"3. Give every new method and class a doc comment: the first sentence says what it does, in the words someone " +
	"would search with; behaviour, not implementation; 1-3 sentences. Doc comments are what later searches find.\n" +
	"4. AFTER writing or changing a source file: call `reindex` with its path and content (the editor hook, " +
	"codeatlas-hook.sh or codeatlas-hook.ps1, does it once set up). Fix what the answer lists: calls that do not exist, missing or too long doc comments.\n" +
	"5. `check_code` (Java) checks a draft without indexing it. For 'how do I do X': `search` with kind='type'.\n" +
	"`match`: strong / related / weak; `channels` says what matched (`code`: similar code, `description` alone: " +
	"same purpose, written differently). `summary` and notes are hints by agents, not facts. " +
	"`requires_newer_language`: needs a newer language than this project builds with."

// ConnectionText is the instructions for a connection to a project.
func ConnectionText(c service.Connection, display func(lang, version string) string) string {
	var libs []string
	for _, l := range c.Libraries {
		switch {
		case l.Version == "":
			libs = append(libs, l.Alias+" (nothing indexed yet)")
		case l.Pinned:
			libs = append(libs, l.Alias+"@"+l.Version+" (pinned)")
		default:
			libs = append(libs, l.Alias+"@"+l.Version)
		}
	}
	lang := display(c.Language, c.LanguageVersion)
	list := "none yet"
	if len(libs) > 0 {
		list = strings.Join(libs, ", ")
	}
	own := "Your own code is not indexed yet. "
	if c.HasWorkspace {
		own = "Your own code is indexed as `workspace` and searched too. "
	}
	// the setup state and the memory block's version close the text: what is still missing, for the agent to ask
	// the user about (nothing when nothing is missing), and the version to compare with the agent's memory file
	tail := "\nMEMORY: `" + service.MemoryBlockMarker() + "`. If your memory file lacks this block, call `memory_block` " +
		"and offer the user to save it."
	if missing := c.Missing(); len(missing) > 0 {
		tail = "\nSETUP, ask the user once: " + strings.Join(missing, "; ") + "." + tail
	}
	head := workflow + fmt.Sprintf("\nPROJECT '%s' (%s). ", cutName(c.Project), lang)
	text := head + "Libraries you can search: " + list + ". " + own +
		"`libraries` can only narrow lookups; other libraries on this server are not visible here." + tail
	if len([]rune(text)) > maxInstructions { // many libraries: name as many as fit
		rest := fmt.Sprintf(" and %d more (`list_libraries`). ", len(libs)) + own + tail
		keep := maxInstructions - len([]rune(head)) - len([]rune(rest)) - len("Libraries: ")
		var short []string
		used := 0
		for _, name := range libs {
			if used+len([]rune(name))+2 > keep {
				break
			}
			short = append(short, name)
			used += len([]rune(name)) + 2
		}
		text = head + "Libraries: " + strings.Join(short, ", ") +
			fmt.Sprintf(" and %d more (`list_libraries`). ", len(libs)-len(short)) + own + tail
	}
	if r := []rune(text); len(r) > maxInstructions {
		text = string(r[:maxInstructions])
	}
	return text
}

func cutName(name string) string {
	r := []rune(name)
	return string(r[:min(60, len(r))])
}

// nextStep is one sentence naming the step expected after a tool answer ("" for none).
func nextStep(tool string, out any) string {
	o, isObj := out.(map[string]any)
	if isObj {
		if e, ok := o["error"]; ok && e != nil && e != "" {
			return ""
		}
	}
	switch tool {
	case "search":
		if isObj && o["note"] != nil {
			return "Nothing similar exists: write it yourself with a one-line doc comment, then call reindex with the file."
		}
		if xs, ok := out.([]map[string]any); ok && len(xs) == 0 {
			return "No results: rephrase once (behaviour in plain words plus a code sketch); if still empty, write it yourself."
		}
		return "Read the source of the promising results with get_symbol before deciding to reuse, wrap or write new code."
	case "get_symbol":
		return "If it does what you need, call it; if it does part of it, wrap it. Do not re-implement it."
	case "get_type":
		return "Use get_symbol on a member to read its source and real call sites."
	case "reindex":
		return strings.Join(service.ReindexSteps(o), " ")
	case "check_code":
		if p, _ := o["problems"].([]map[string]any); isObj && len(p) > 0 {
			return "Fix the listed problems before writing the file: look the API up with search or get_type."
		}
	case "list_undescribed":
		if it, _ := o["items"].([]map[string]any); isObj && len(it) > 0 {
			return "Write one or two factual sentences per entry from its source (what it does, when to use it) and " +
				"send them with submit_descriptions; then continue with the returned cursor."
		}
	}
	return ""
}

// withNext adds the expected next step to an answer; a list becomes {"results": list, "next": hint}.
func withNext(tool string, out any) any {
	hint := nextStep(tool, out)
	if hint == "" {
		return out
	}
	if o, ok := out.(map[string]any); ok {
		n := make(map[string]any, len(o)+1)
		for k, v := range o {
			n[k] = v
		}
		n["next"] = hint
		return n
	}
	if out == nil {
		out = []map[string]any{}
	}
	return map[string]any{"results": out, "next": hint}
}
