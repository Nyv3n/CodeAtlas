package mcp

// The tools in contract order: name, description and the hand-written input and output schemas (the agent sees
// exactly these; arguments are read and checked by the handlers).
var toolDefs = []toolDef{
	{
		name:        "list_libraries",
		description: "List the libraries this project can search, with their indexed versions and entry counts.",
		input:       `{"type":"object","properties":{},"title":"list_librariesArguments"}`,
		output:      `{"properties":{"result":{"items":{"additionalProperties":true,"type":"object"},"title":"Result","type":"array"}},"required":["result"],"title":"list_librariesOutput","type":"object"}`,
	},
	{
		name:        "search",
		description: "Hybrid search (description, code, keywords and type signature, each compared with material of its own kind) over the project's libraries. Call it BEFORE writing a\nhelper or guessing an API.\n\nquery: behaviour in plain words, e.g. \"send a colored message to a player\".\ncode: RECOMMENDED for finding a method. Sketch the method you expect to exist, as you would write it, e.g.\n  \"static ITextComponent parseColors(String text) { return new StringTextComponent(text.replace('&', '§')); }\".\n  Guessed names and pseudo-code bodies are fine; its parameter and return types are used as the signature.\nsignature: optional type shape, e.g. \"(String, int) -> Text\", \"-> boolean\". The receiver of an instance\n  method counts as an optional first parameter.\nkind: comma list of method, constructor, field, type. package: package prefix filter.\nlibraries: narrow to some of the project's libraries, e.g. [\"demolib@1.1.0\"]; default: all of them.\nlanguage / language_version: default to the project's. A library given without a version resolves to its\n  release closest to (and not newer than) that language version.\nAnswer: {\"results\": [...], \"next\": ...}. Each result has fqn, signature, import line, versions, usage count\nand `match`: strong (very likely it), related (read the source first) or weak (probably not), the best label any channel gave.\n`channels` names the channels that matched and how: code (your sketch resembles its body), query_code (its body\ndoes what the query says), description (its description says what the query says). With a `note`\n(\"nothing similar\") treat the answer as NO. `summary` is an agent-written hint, not a fact. Results are\ncandidates: read the source with get_symbol, then reuse, wrap, or write new code only if nothing fits.\n",
		input:       `{"type":"object","properties":{"query":{"default":"","title":"Query","type":"string"},"signature":{"default":"","title":"Signature","type":"string"},"kind":{"default":"","title":"Kind","type":"string"},"static_only":{"default":false,"title":"Static Only","type":"boolean"},"package":{"default":"","title":"Package","type":"string"},"limit":{"default":10,"title":"Limit","type":"integer"},"libraries":{"anyOf":[{"items":{"type":"string"},"type":"array"},{"type":"null"}],"default":null,"title":"Libraries"},"code":{"default":"","title":"Code","type":"string"},"language":{"default":"","title":"Language","type":"string"},"language_version":{"default":"","title":"Language Version","type":"string"}},"title":"searchArguments"}`,
	},
	{
		name:        "get_symbol",
		description: "Full detail for a method or field (all overloads): signature, source, real usage examples, notes, versions.\nfqn like 'de.pkg.Class#method', 'Class.method' or a class name (returns the class outline).",
		input:       `{"type":"object","properties":{"fqn":{"title":"Fqn","type":"string"},"include_source":{"default":true,"title":"Include Source","type":"boolean"},"libraries":{"anyOf":[{"items":{"type":"string"},"type":"array"},{"type":"null"}],"default":null,"title":"Libraries"},"language":{"default":"","title":"Language","type":"string"},"language_version":{"default":"","title":"Language Version","type":"string"}},"required":["fqn"],"title":"get_symbolArguments"}`,
	},
	{
		name:        "get_type",
		description: "Class/interface/enum/annotation outline: constructors, static and instance methods, fields, nested types,\nknown subtypes, declarations using the annotation, and an example declaration.",
		input:       `{"type":"object","properties":{"fqn":{"title":"Fqn","type":"string"},"libraries":{"anyOf":[{"items":{"type":"string"},"type":"array"},{"type":"null"}],"default":null,"title":"Libraries"},"language":{"default":"","title":"Language","type":"string"},"language_version":{"default":"","title":"Language Version","type":"string"}},"required":["fqn"],"title":"get_typeArguments"}`,
	},
	{
		name:        "find_usages",
		description: "Real call sites of a method (or of any member of a class) inside the indexed code of the project's libraries.",
		input:       `{"type":"object","properties":{"fqn":{"title":"Fqn","type":"string"},"limit":{"default":8,"title":"Limit","type":"integer"},"libraries":{"anyOf":[{"items":{"type":"string"},"type":"array"},{"type":"null"}],"default":null,"title":"Libraries"},"language":{"default":"","title":"Language","type":"string"},"language_version":{"default":"","title":"Language Version","type":"string"}},"required":["fqn"],"title":"find_usagesArguments"}`,
		output:      `{"properties":{"result":{"anyOf":[{"items":{"additionalProperties":true,"type":"object"},"type":"array"},{"additionalProperties":true,"type":"object"}],"title":"Result"}},"required":["result"],"title":"find_usagesOutput","type":"object"}`,
	},
	{
		name:        "check_code",
		description: "Check Java source against the project's libraries without indexing it: imports of classes that do not\nexist, calls to methods that do not exist (and in which versions they do), wrong argument counts, instance\nmethods called statically; warns about deprecated APIs and libraries built for a newer language version.\nOnly references into indexed libraries are judged. Other languages answer `checked: false`.",
		input:       `{"type":"object","properties":{"code":{"title":"Code","type":"string"},"libraries":{"anyOf":[{"items":{"type":"string"},"type":"array"},{"type":"null"}],"default":null,"title":"Libraries"},"language":{"default":"","title":"Language","type":"string"},"language_version":{"default":"","title":"Language Version","type":"string"}},"required":["code"],"title":"check_codeArguments"}`,
	},
	{
		name:        "symbol_history",
		description: "Every indexed variant of a symbol with the versions it exists in (signature changes, deprecation).",
		input:       `{"type":"object","properties":{"fqn":{"title":"Fqn","type":"string"},"libraries":{"anyOf":[{"items":{"type":"string"},"type":"array"},{"type":"null"}],"default":null,"title":"Libraries"}},"required":["fqn"],"title":"symbol_historyArguments"}`,
		output:      `{"properties":{"result":{"anyOf":[{"items":{"additionalProperties":true,"type":"object"},"type":"array"},{"additionalProperties":true,"type":"object"}],"title":"Result"}},"required":["result"],"title":"symbol_historyOutput","type":"object"}`,
	},
	{
		name:        "diff_versions",
		description: "Public API changes between two indexed versions of one of the project's libraries: added, removed,\nchanged, newly deprecated. Use it when upgrading a dependency.",
		input:       `{"type":"object","properties":{"library":{"title":"Library","type":"string"},"from_version":{"title":"From Version","type":"string"},"to_version":{"title":"To Version","type":"string"}},"required":["library","from_version","to_version"],"title":"diff_versionsArguments"}`,
	},
	{
		name:        "add_note",
		description: "Attach a note to a symbol (e.g. a gotcha you discovered). Stored apart from extracted facts under your\nuser's name; shown in get_symbol/get_type to everyone who can read that library.\nversions: which versions it applies to, e.g. '>=6.9.3'. library: needed only if the name exists in several.",
		input:       `{"type":"object","properties":{"fqn":{"title":"Fqn","type":"string"},"text":{"title":"Text","type":"string"},"versions":{"default":"*","title":"Versions","type":"string"},"library":{"default":"","title":"Library","type":"string"}},"required":["fqn","text"],"title":"add_noteArguments"}`,
	},
	{
		name:        "reindex",
		description: "Index source files you just wrote or changed, so search finds them and check_code knows them. Call it\nafter every write of a source file (.java, .cs).\n\nfiles: [{\"path\": \"src/main/java/app/Chat.java\", \"content\": \"<the whole file>\"}]; path relative to the\n  project root, forward slashes. Send the build file (build.gradle, pom.xml, *.csproj) once so the language\n  version is known. deleted: paths that no longer exist.\nWithout `library`, files go to your private working copy of this project (`workspace`), visible only to you.\nWith `library` and `version`, they are added to that release (you need the maintain right).\nAnswer: indexed / removed / skipped, `added_entries`, `problems` (calls that do not exist in the indexed\ncode: fix them), `missing_docs` (public and protected methods, constructors and types of the sent files\nwithout a doc comment: write one) and `long_docs` (doc comments whose descriptive text is longer than 600\ncharacters, with `key` and `content_hash`: send a shorter description with submit_descriptions, library\n\"workspace\" for your working copy; the comment in the source stays as it is).\nA doc comment: the first sentence says what the method or class does, in the words someone searching would\nuse, and stands on its own; behaviour, not implementation; no repeating of name or types; 1-3 sentences.",
		input:       `{"type":"object","properties":{"files":{"anyOf":[{"items":{"additionalProperties":true,"type":"object"},"type":"array"},{"type":"null"}],"default":null,"title":"Files"},"deleted":{"anyOf":[{"items":{"type":"string"},"type":"array"},{"type":"null"}],"default":null,"title":"Deleted"},"library":{"default":"","title":"Library","type":"string"},"version":{"default":"","title":"Version","type":"string"}},"title":"reindexArguments"}`,
	},
	{
		name:        "list_undescribed",
		description: "Entries of a library that have no description yet (needs the maintain right). For each, read `source` and\nwrite one or two factual sentences, then send them with submit_descriptions. Descriptions are hints that\nmake entries findable by behaviour; they never replace the source.",
		input:       `{"type":"object","properties":{"library":{"title":"Library","type":"string"},"limit":{"default":20,"title":"Limit","type":"integer"}},"required":["library"],"title":"list_undescribedArguments"}`,
	},
	{
		name:        "submit_descriptions",
		description: "Store descriptions you wrote: for entries from list_undescribed, or a shorter version of a doc comment that\nreindex listed in `long_docs` (library \"workspace\" for your working copy). A description takes the doc\ncomment's place in the search; the source is not changed.\nitems: [{\"key\", \"content_hash\", \"text\"}], at most 100 per call, 600 characters each. The first\nsentence says what the entry does, in the words someone searching would use; behaviour, not implementation;\nfrom its source only, no guesses; 1-3 sentences.",
		input:       `{"type":"object","properties":{"library":{"title":"Library","type":"string"},"items":{"items":{"additionalProperties":true,"type":"object"},"title":"Items","type":"array"}},"required":["library","items"],"title":"submit_descriptionsArguments"}`,
	},
	{
		name:        "memory_block",
		description: "The CodeAtlas rules as a short block for your memory file (CLAUDE.md, AGENTS.md, or whatever your client\nloads at the start of every session). The connect text names the current version (\"CodeAtlas rules vN\").\nWhen your memory file has no such block or an older one: ask the user, and once they agree, write `text`\ninto the file, replacing an older block between its start and end lines. Never write it without asking: the\nmemory file belongs to the user. The block holds rules only, no libraries and no state.",
		input:       `{"type":"object","properties":{},"title":"memory_blockArguments"}`,
	},
	{
		name:        "indexing_guide",
		description: "How to write a small local script that indexes a whole library or release from this machine through the\nindexing interface (for more than a handful of files). Contains no secrets.",
		input:       `{"type":"object","properties":{},"title":"indexing_guideArguments"}`,
		output:      `{"properties":{"result":{"title":"Result","type":"string"}},"required":["result"],"title":"indexing_guideOutput","type":"object"}`,
	},
}

type toolDef struct{ name, description, input, output string }
