package anatomy

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// lang is what the syntax reader knows of one language: how to find its
// declarations and imports, and which library names give code a role.
type lang struct {
	name  string
	exts  []string
	types *regexp.Regexp // group 1 the kind, group 2 the name
	funcs *regexp.Regexp // group 1 the name
	// imports finds a file the source names; resolve turns it into a file of
	// the repository.
	imports *regexp.Regexp
	resolve func(from, spec string, has func(string) bool, pkgs map[string]string) string
	roles   []rolePattern
	indent  bool // blocks are indented, as in Python, rather than braced
	comment string
}

type rolePattern struct {
	re   *regexp.Regexp
	role Role
}

func roles(pairs ...any) []rolePattern {
	var out []rolePattern
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, rolePattern{regexp.MustCompile(pairs[i].(string)), pairs[i+1].(Role)})
	}
	return out
}

var langs = []*lang{
	{
		name:    "Swift",
		exts:    []string{".swift"},
		types:   regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|private|fileprivate|internal|open|final|indirect|nonisolated)\s+)*(class|struct|enum|protocol|actor|extension)\s+([A-Za-z_]\w*)`),
		funcs:   regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|private|fileprivate|internal|open|final|static|class|override|mutating|nonisolated|async)\s+)*func\s+([A-Za-z_]\w*)`),
		imports: regexp.MustCompile(`^\s*(?:@\w+\s+)*import\s+(?:class\s+|struct\s+|enum\s+|protocol\s+|func\s+|typealias\s+)?([A-Za-z_]\w*)`),
		resolve: resolveSwift,
		comment: "//",
		roles: roles(
			`^\s*@main\b`, Entry,
			`\bURLSession\b|\bURLRequest\b|\bAlamofire\b|\bNWConnection\b`, Network,
			`\bJSONDecoder\b|\bJSONEncoder\b|\bPropertyListDecoder\b|\bJSONSerialization\b`, Decode,
			`\bUserDefaults\b|\bFileManager\b|\bNSPersistentContainer\b|\bModelContext\b|\bModelContainer\b|\bSecItem\w+\(|\bKeychain\b|\bwrite\(to:`, Storage,
			`:\s*(?:some\s+)?View\b|\bvar body: some View\b|\bUIViewController\b|\bNSViewController\b|\bUIView\b`, UI,
			`@Observable\b|\bObservableObject\b|@Published\b|@State\b|@AppStorage\b`, State,
			`\bProcess\(\)|\bNSTask\b`, Process,
		),
	},
	{
		name:    "TypeScript",
		exts:    []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts"},
		types:   regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?(class|interface|enum|type)\s+([A-Za-z_$][\w$]*)`),
		funcs:   regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)|^\s*(?:export\s+)?(?:const|let)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(?:async\s*)?(?:\([^)]*\)|[A-Za-z_$][\w$]*)\s*(?::[^=]+)?=>|^\s+(?:public\s+|private\s+|protected\s+|static\s+|async\s+)*([A-Za-z_$][\w$]*)\s*\([^)]*\)\s*(?::[^{]+)?\{\s*$`),
		imports: regexp.MustCompile(`(?:from\s+|import\s*\(\s*|require\s*\(\s*|^\s*import\s+)['"]([^'"]+)['"]`),
		resolve: resolveScript,
		comment: "//",
		roles: roles(
			`\bfetch\(|\baxios\b|\bXMLHttpRequest\b|\bnew WebSocket\(|\bhttp\.request\(|\bgot\(`, Network,
			`\bJSON\.parse\(|\bJSON\.stringify\(`, Decode,
			`\blocalStorage\.|\bindexedDB\b|\bfs\.\w+|\bprisma\.|\bknex\(|\bmongoose\.|\bwriteFile(?:Sync)?\(|\breadFile(?:Sync)?\(`, Storage,
			`\bchild_process\b|\bspawn\(|\bexecFile\(|\bexecSync\(`, Process,
			`\bdocument\.\w+|\bReactDOM\b|\bcreateRoot\(|return\s*\(\s*<[A-Za-z]|\bprocess\.stdout\.write\(`, UI,
			`\buseState\(|\buseReducer\(|\bcreateStore\(|\bcreateSlice\(|\bwritable\(|\batom\(`, State,
		),
	},
	{
		name:    "Python",
		exts:    []string{".py"},
		types:   regexp.MustCompile(`^\s*(class)\s+([A-Za-z_]\w*)`),
		funcs:   regexp.MustCompile(`^\s*(?:async\s+)?def\s+([A-Za-z_]\w*)`),
		imports: regexp.MustCompile(`^\s*(?:from\s+(\.*[\w.]*)\s+import|import\s+([\w.]+))`),
		resolve: resolvePython,
		indent:  true,
		comment: "#",
		roles: roles(
			`^if __name__ == .__main__.:|@app\.(?:route|get|post|put|delete)\(|@router\.\w+\(`, Entry,
			`\brequests\.\w+\(|\bhttpx\.|\burllib\.request\b|\baiohttp\b|\bsocket\.socket\(`, Network,
			`\bjson\.loads?\(|\bjson\.dumps?\(|\bpickle\.|\byaml\.(?:safe_)?load\(`, Decode,
			`\bopen\([^)]*\)|\bsqlite3\.|\bsession\.(?:add|commit|query)\(|\bPath\([^)]*\)\.(?:read|write)_`, Storage,
			`\bsubprocess\.\w+\(|\bos\.system\(`, Process,
			`\bprint\(|\bclick\.echo\(|\brender_template\(|\bst\.\w+\(`, UI,
		),
	},
	{
		name:    "Rust",
		exts:    []string{".rs"},
		types:   regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(struct|enum|trait|union|type)\s+([A-Za-z_]\w*)`),
		funcs:   regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:const\s+)?(?:async\s+)?(?:unsafe\s+)?(?:extern\s+"[^"]*"\s+)?fn\s+([A-Za-z_]\w*)`),
		imports: regexp.MustCompile(`^\s*(?:pub\s+)?(?:mod\s+([a-z_]\w*)\s*;|use\s+((?:crate|[a-z_]\w*)::[\w:]*))`),
		resolve: resolveRust,
		comment: "//",
		roles: roles(
			`^\s*(?:pub\s+)?(?:async\s+)?fn\s+main\s*\(`, Entry,
			`\breqwest::|\bhyper::|\bTcpStream\b|\bTcpListener\b|\baxum::|\bureq::`, Network,
			`\bserde_json::|\btoml::|\bbincode::|\bserde_yaml::`, Decode,
			`\bstd::fs\b|\bfs::\w+\(|\bFile::(?:open|create)\(|\brusqlite\b|\bsqlx::`, Storage,
			`\bCommand::new\(|\bstd::process\b`, Process,
			`\bprintln!\(|\bratatui::|\bcrossterm::|\begui::`, UI,
		),
	},
	{
		name:    "Kotlin",
		exts:    []string{".kt", ".kts", ".java"},
		types:   regexp.MustCompile(`^\s*(?:(?:public|private|protected|internal|abstract|open|sealed|data|final|static|inner|enum|annotation)\s+)*(class|interface|object|record)\s+([A-Za-z_]\w*)`),
		funcs:   regexp.MustCompile(`^\s*(?:(?:public|private|protected|internal|override|open|suspend|inline|static|final|abstract|synchronized)\s+)*(?:fun\s+(?:<[^>]*>\s*)?(?:[\w.]+\.)?([A-Za-z_]\w*)|[\w<>\[\],\s]+\s+([a-z]\w*)\s*\([^)]*\)\s*(?:throws [\w,\s]+)?\{)`),
		comment: "//",
		roles: roles(
			`\bfun main\(|public static void main\(`, Entry,
			`\bRetrofit\b|\bOkHttpClient\b|\bHttpClient\b|\bHttpURLConnection\b`, Network,
			`\bGson\b|\bMoshi\b|\bJson\.(?:decode|encode)|\bObjectMapper\b`, Decode,
			`@Dao\b|\bRoomDatabase\b|\bSharedPreferences\b|\bDataStore\b|\bFile\(`, Storage,
			`@Composable\b|\bActivity\b|\bFragment\b|\bsetContent\s*\{`, UI,
			`\bViewModel\b|\bStateFlow\b|\bmutableStateOf\(|\bLiveData\b`, State,
			`\bProcessBuilder\b|\bRuntime\.getRuntime\(\)\.exec`, Process,
		),
	},
}

func langOf(path string) *lang {
	ext := strings.ToLower(filepath.Ext(path))
	for _, l := range langs {
		for _, e := range l.exts {
			if e == ext {
				return l
			}
		}
	}
	return nil
}

// skipped is a path the analysis leaves out: dependencies, builds,
// generated code, documentation and examples.
func skipped(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		switch part {
		case "node_modules", "vendor", "Pods", ".build", "DerivedData", "dist", "build", "target", "out", ".next", "__pycache__", ".venv", "venv", "Carthage", "testdata", ".git",
			// Documentation, examples and mocks are not the program.
			"docs", "doc", "examples", "example", "samples", "fixtures", "mocks", "__mocks__":
			return true
		}
	}
	base := filepath.Base(path)
	// Package manifests describe the build, and are not code of the program.
	return base == "Package.swift" || strings.HasSuffix(base, ".min.js") || strings.HasSuffix(base, ".d.ts") || strings.HasSuffix(base, ".pb.go") || strings.Contains(base, ".generated.")
}

// testFile is a file of tests, which the graph leaves out: tests depend on
// everything, and say little about how the program works.
func testFile(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	dir := strings.ToLower(filepath.ToSlash(filepath.Dir(path)))
	return strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
		strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "tests.swift") || strings.HasSuffix(base, "test.swift") ||
		strings.HasSuffix(base, "test.kt") || strings.HasSuffix(base, "test.java") ||
		strings.Contains("/"+dir+"/", "/tests/") || strings.Contains("/"+dir+"/", "/__tests__/") || strings.HasSuffix(dir, "tests")
}

// decl is a type or function the syntax reader found, with the lines its
// block covers.
type decl struct {
	node       *Node
	from, to   int // 1-based lines
	depth      int // the brace or indent depth of its line
	isType     bool
	extendName string // for a Swift extension, the type it extends
}

// analyzeSource reads the files of each language the type checker does not
// cover: their declarations, the files they import, and the types and
// functions they name.
func analyzeSource(g *Graph, files []string) {
	type parsed struct {
		file  *Node
		lang  *lang
		lines []string // with comments and strings blanked out
		raw   []string
		decls []decl
	}
	var all []*parsed
	has := map[string]bool{}
	for _, f := range files {
		has[f] = true
	}
	pkgs := workspace(g.Root, files, has)
	for _, f := range files {
		l := langOf(f)
		if l == nil || testFile(f) {
			continue
		}
		raw, err := readLines(filepath.Join(g.Root, f))
		if err != nil || len(raw) > 20000 {
			continue
		}
		g.Levels[l.name] = Syntactic
		dir := filepath.Dir(f)
		mod := g.Add(&Node{ID: "m:" + dir, Kind: Module, Name: moduleName(g, dir), Path: dir, Lang: l.name})
		file := g.Add(&Node{ID: "f:" + f, Kind: File, Name: filepath.Base(f), Parent: mod.ID, Path: f, Lang: l.name})
		p := &parsed{file: file, lang: l, raw: raw, lines: blank(raw, l)}
		for _, s := range p.lines {
			if strings.TrimSpace(s) != "" {
				file.Lines++
			}
		}
		if mod.Doc == "" {
			mod.Doc = headerDoc(raw, l)
		}
		p.decls = declarations(g, file, p.lines, raw, l)
		all = append(all, p)
	}
	// Names declared once in the repository, which a mention can be matched
	// to. A name declared twice could be either, so it is left out.
	typeNames, funcNames, methodNames := map[string]string{}, map[string]string{}, map[string]string{}
	count := map[string]int{}
	for _, p := range all {
		for _, d := range p.decls {
			if d.extendName != "" {
				continue
			}
			// A method is matched by its own name, without its type's.
			name := d.node.Name[strings.LastIndex(d.node.Name, ".")+1:]
			key := p.lang.name + " " + name
			if d.isType {
				key = "type " + key
			}
			count[key]++
			switch {
			case d.isType:
				typeNames[p.lang.name+" "+name] = d.node.ID
			case strings.Contains(d.node.Name, "."):
				methodNames[p.lang.name+" "+name] = d.node.ID
				count["method "+key]++
			default:
				funcNames[p.lang.name+" "+name] = d.node.ID
				count["func "+key]++
			}
		}
	}
	ident := regexp.MustCompile(`[A-Za-z_$][\w$]*`)
	for _, p := range all {
		// The innermost declaration that holds a line: references and roles
		// there belong to it.
		holder := make([]string, len(p.lines)+2)
		for _, d := range p.decls {
			for ln := d.from; ln <= d.to && ln < len(holder); ln++ {
				if holder[ln] == "" || !d.isType || d.extendName != "" {
					holder[ln] = d.node.ID
				}
			}
		}
		for _, d := range p.decls {
			if d.extendName != "" {
				if t := typeNames[p.lang.name+" "+d.extendName]; t != "" && count["type "+p.lang.name+" "+d.extendName] == 1 {
					g.Link(p.file.ID, t, Uses, Matched, Ref{p.file.Path, d.from})
				}
			}
		}
		for i, s := range p.lines {
			ln := i + 1
			from := holder[ln]
			if from == "" {
				from = p.file.ID
			}
			at := Ref{p.file.Path, ln}
			if p.lang.imports != nil && p.lang.resolve != nil {
				for _, m := range p.lang.imports.FindAllStringSubmatch(p.raw[i], -1) {
					spec := firstGroup(m)
					if target := p.lang.resolve(p.file.Path, spec, func(f string) bool { return has[f] }, pkgs); target != "" && target != p.file.Path {
						g.Link(p.file.ID, "f:"+target, Imports, Resolved, at)
					}
				}
			}
			for _, r := range p.lang.roles {
				if r.re.MatchString(p.raw[i]) {
					g.Nodes[from].Role(r.role, at)
				}
			}
			for _, loc := range ident.FindAllStringIndex(s, -1) {
				name := s[loc[0]:loc[1]]
				if id := typeNames[p.lang.name+" "+name]; id != "" && count["type "+p.lang.name+" "+name] == 1 && !declares(p.decls, id) {
					g.Link(from, id, Uses, Matched, at)
				}
				if loc[1] < len(s) && s[loc[1]] == '(' && !commonName[name] {
					// x.name( calls a method; name( alone calls a function, or
					// in Swift and Kotlin a method of the same type.
					key := p.lang.name + " " + name
					id, n := methodNames[key], count["method "+key]
					if loc[0] == 0 || s[loc[0]-1] != '.' {
						if fid := funcNames[key]; fid != "" {
							id, n = fid, count["func "+key]+n
						}
					}
					if id != "" && n == 1 && id != from {
						g.Link(from, id, Calls, Matched, at)
					}
				}
			}
		}
	}
	// A file that imports another links their functions' calls too, but the
	// import is the evidence the module graph uses.
}

// keyword lists words a declaration pattern can take for a name, such as the
// func of a Swift class func.
var keyword = map[string]bool{"func": true, "var": true, "let": true, "case": true, "subscript": true, "init": true, "fun": true, "val": true}

// commonName lists function names too common to match by name alone.
var commonName = map[string]bool{
	// Standard library names in Rust, Swift, TypeScript and Python, which a
	// function of the same name in the repository must not take.
	"push": true, "pop": true, "iter": true, "collect": true, "now": true, "new": true, "args": true,
	"spawn": true, "unwrap": true, "clone": true, "into": true, "from": true, "to_string": true,
	"insert": true, "contains": true, "join": true, "split": true, "trim": true, "send": true,
	"next": true, "find": true, "first": true, "last": true, "sort": true, "keys": true, "values": true,
	"then": true, "catch": true, "resolve": true, "reject": true, "emit": true, "on": true, "off": true,
	"lock": true, "wait": true, "sleep": true, "error": true, "warn": true, "info": true, "debug": true,
	"log": true, "flush": true, "count": true, "min": true, "max": true, "abs": true, "default": true,
	"with": true, "is_empty": true, "isEmpty": true, "append_contents": true, "description": true,
	"init": true, "main": true, "get": true, "set": true, "run": true, "update": true, "render": true,
	"load": true, "save": true, "start": true, "stop": true, "close": true, "open": true, "read": true,
	"write": true, "parse": true, "handle": true, "test": true, "setUp": true, "tearDown": true,
	"body": true, "build": true, "apply": true, "map": true, "filter": true, "reduce": true, "toString": true,
	"constructor": true, "describe": true, "it": true, "expect": true, "print": true, "len": true,
	"format": true, "append": true, "add": true, "remove": true, "reset": true, "clear": true, "value": true,
}

// declares says whether one of decls is the node id, so a file's own type is
// not a reference.
func declares(decls []decl, id string) bool {
	for _, d := range decls {
		if d.node.ID == id {
			return true
		}
	}
	return false
}

func firstGroup(m []string) string {
	for _, s := range m[1:] {
		if s != "" {
			return s
		}
	}
	return ""
}

// moduleName is a folder's name as a module, or the repository's name for
// its root.
func moduleName(g *Graph, dir string) string {
	if dir == "." {
		return filepath.Base(g.Root)
	}
	return filepath.Base(dir)
}

func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out, sc.Err()
}

// codeLines counts the lines of a file that are not blank.
func codeLines(path string) int {
	lines, _ := readLines(path)
	n := 0
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}

// blank replaces comments and the insides of strings with spaces, so braces
// and names in them are not read as code. Columns stay where they were.
func blank(raw []string, l *lang) []string {
	out := make([]string, len(raw))
	inBlock := false // in a /* */ comment
	inTriple := ""   // in a """ or ''' string
	for i, line := range raw {
		b := []byte(line)
		for j := 0; j < len(b); j++ {
			switch {
			case inBlock:
				if strings.HasPrefix(line[j:], "*/") {
					inBlock = false
					b[j], b[j+1] = ' ', ' '
					j++
				} else {
					b[j] = ' '
				}
			case inTriple != "":
				if strings.HasPrefix(line[j:], inTriple) {
					inTriple = ""
					j += 2
				} else {
					b[j] = ' '
				}
			case strings.HasPrefix(line[j:], l.comment):
				for k := j; k < len(b); k++ {
					b[k] = ' '
				}
				j = len(b)
			case l.comment == "//" && strings.HasPrefix(line[j:], "/*"):
				inBlock = true
				b[j], b[j+1] = ' ', ' '
				j++
			case strings.HasPrefix(line[j:], `"""`) || (l.indent && strings.HasPrefix(line[j:], `'''`)):
				inTriple = line[j : j+3]
				j += 2
			case b[j] == '"' || b[j] == '\'' || b[j] == '`':
				q := b[j]
				// A quote in Rust or Swift can be a lifetime or a character;
				// only a closed one on the same line counts as a string.
				end := -1
				for k := j + 1; k < len(b); k++ {
					if b[k] == '\\' {
						k++
						continue
					}
					if b[k] == q {
						end = k
						break
					}
				}
				if end < 0 {
					continue
				}
				for k := j + 1; k < end; k++ {
					b[k] = ' '
				}
				j = end
			}
		}
		out[i] = string(b)
	}
	return out
}

// declarations finds the types and functions in a file, and the lines each
// covers: to its closing brace, or for an indented language to the next line
// that is not indented more.
func declarations(g *Graph, file *Node, lines, raw []string, l *lang) []decl {
	var out []decl
	depth := 0
	var stack []int   // indexes into out, waiting for their block to close
	var pending []int // found, but their opening brace is not seen yet
	for i, s := range lines {
		ln := i + 1
		indent := len(s) - len(strings.TrimLeft(s, " \t"))
		if l.indent && strings.TrimSpace(s) != "" {
			for len(stack) > 0 && out[stack[len(stack)-1]].depth >= indent {
				out[stack[len(stack)-1]].to = prevCode(lines, i)
				stack = stack[:len(stack)-1]
			}
		}
		var d *decl
		if m := l.types.FindStringSubmatch(s); m != nil && !keyword[m[2]] {
			d = &decl{isType: true}
			kind, name := m[1], m[2]
			if kind == "extension" {
				d.extendName = name
			}
			d.node = &Node{Kind: Type, Name: name, Lang: l.name}
		} else if m := l.funcs.FindStringSubmatch(s); m != nil {
			name := firstGroup(m)
			if name == "" || name == "if" || name == "for" || name == "while" || name == "switch" || name == "catch" || name == "return" {
				goto braces
			}
			d = &decl{node: &Node{Kind: Func, Name: name, Lang: l.name}}
		}
		if d != nil {
			d.from, d.to = ln, ln
			d.depth = depth
			if l.indent {
				d.depth = indent
			}
			parent := file.ID
			for j := len(stack) - 1; j >= 0; j-- {
				if out[stack[j]].isType {
					parent = out[stack[j]].node.ID
					if !d.isType {
						d.node.Name = out[stack[j]].node.Name + "." + d.node.Name
					}
					break
				}
			}
			if d.extendName != "" {
				d.node.Name = d.extendName
				d.node.ID = "e:" + file.Path + ":" + d.extendName
				d.node.Kind = Type
			} else if d.isType {
				d.node.ID = "t:" + file.Path + ":" + d.node.Name
			} else {
				d.node.ID = "fn:" + file.Path + ":" + d.node.Name
			}
			d.node.Parent, d.node.Path, d.node.Line = parent, file.Path, ln
			d.node.Exported = !strings.HasPrefix(d.node.Name, "_")
			d.node.Doc = docAbove(raw, i, l)
			d.node = g.Add(d.node)
			out = append(out, *d)
			if l.indent {
				stack = append(stack, len(out)-1)
			} else {
				pending = append(pending, len(out)-1)
			}
		}
	braces:
		if l.indent {
			continue
		}
		for _, c := range s {
			switch c {
			case '{':
				depth++
				if len(pending) > 0 {
					k := pending[len(pending)-1]
					pending = pending[:len(pending)-1]
					out[k].depth = depth
					stack = append(stack, k)
				}
			case '}':
				for len(stack) > 0 && out[stack[len(stack)-1]].depth == depth {
					out[stack[len(stack)-1]].to = ln
					stack = stack[:len(stack)-1]
				}
				depth--
			case ';':
				// A declaration with no body, such as a protocol requirement.
				pending = nil
			}
		}
		// A declaration whose brace never came on its line or the next stays
		// one line long.
		if len(pending) > 0 && ln > out[pending[len(pending)-1]].from+1 {
			pending = nil
		}
	}
	for _, k := range stack {
		out[k].to = len(lines)
	}
	for i := range out {
		n := out[i].node
		n.Lines = out[i].to - out[i].from + 1
		if n.Kind == Func {
			n.Complexity = branches(lines[out[i].from-1 : out[i].to])
		}
	}
	return out
}

// prevCode is the last line before i that is not blank, 1-based.
func prevCode(lines []string, i int) int {
	for j := i - 1; j >= 0; j-- {
		if strings.TrimSpace(lines[j]) != "" {
			return j + 1
		}
	}
	return i
}

var branch = regexp.MustCompile(`\b(?:if|for|while|case|catch|guard|elif|except|match|when)\b|&&|\|\|`)

func branches(lines []string) int {
	n := 1
	for _, s := range lines {
		n += len(branch.FindAllStringIndex(s, -1))
	}
	return n
}

// docAbove is the first sentence of the comment just above line i.
func docAbove(raw []string, i int, l *lang) string {
	var parts []string
	for j := i - 1; j >= 0; j-- {
		s := strings.TrimSpace(raw[j])
		if strings.HasPrefix(s, "@") {
			continue
		}
		s = strings.TrimLeft(s, "/*#! ")
		if !strings.HasPrefix(strings.TrimSpace(raw[j]), l.comment) && !strings.HasPrefix(strings.TrimSpace(raw[j]), "*") && !strings.HasPrefix(strings.TrimSpace(raw[j]), "/**") {
			break
		}
		if s != "" {
			parts = append([]string{s}, parts...)
		}
	}
	return firstSentence(strings.Join(parts, " "))
}

// headerDoc is the first sentence of the comment at the top of a file.
func headerDoc(raw []string, l *lang) string {
	var parts []string
	for _, line := range raw {
		s := strings.TrimSpace(line)
		if s == "" && len(parts) == 0 {
			continue
		}
		if !strings.HasPrefix(s, l.comment) || strings.HasPrefix(s, "#!") || strings.HasPrefix(s, "// swift-tools") {
			break
		}
		parts = append(parts, strings.TrimLeft(s, "/#!* "))
	}
	return firstSentence(strings.Join(parts, " "))
}

// resolveScript finds the file a relative JavaScript or TypeScript import
// names.
func resolveScript(from, spec string, has func(string) bool, pkgs map[string]string) string {
	if !strings.HasPrefix(spec, ".") {
		// A package of the workspace, by its name or a path inside it.
		best := ""
		for name := range pkgs {
			if (spec == name || strings.HasPrefix(spec, name+"/")) && len(name) > len(best) {
				best = name
			}
		}
		if best == "" {
			return ""
		}
		if rest := strings.TrimPrefix(spec, best+"/"); rest != spec {
			if f := resolveScript(filepath.Join(filepath.Dir(pkgs[best]), "x"), "./"+rest, has, nil); f != "" {
				return f
			}
		}
		return pkgs[best]
	}
	base := filepath.Clean(filepath.Join(filepath.Dir(from), spec))
	if has(base) {
		return base
	}
	trimmed := strings.TrimSuffix(base, filepath.Ext(base))
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".mts"} {
		for _, f := range []string{base + ext, trimmed + ext, filepath.Join(base, "index"+ext)} {
			if has(f) {
				return f
			}
		}
	}
	return ""
}

// workspace finds the packages of a workspace: Cargo crates by the name code
// uses for them, and npm packages by theirs, each with the file that
// begins it.
func workspace(root string, files []string, has map[string]bool) map[string]string {
	out := map[string]string{}
	name := regexp.MustCompile(`(?m)^\s*name\s*=\s*"([^"]+)"`)
	jsName := regexp.MustCompile(`"name"\s*:\s*"([^"]+)"`)
	// Swift modules: the folders that hold Swift files, by their names; a
	// package's Sources/Name first, as SwiftPM lays targets out.
	swiftFolders := map[string]string{}
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	for _, f := range sorted {
		if filepath.Ext(f) != ".swift" || testFile(f) {
			continue
		}
		for dir := filepath.Dir(f); dir != "." && dir != "/"; dir = filepath.Dir(dir) {
			name := filepath.Base(dir)
			// A module is a package's target, Sources/Name, or a folder at
			// the top of the repository; a folder deeper down is not one.
			inSources := filepath.Base(filepath.Dir(dir)) == "Sources"
			if appleModules[name] || !inSources && filepath.Dir(dir) != "." {
				continue
			}
			key := "swift " + name
			if old, ok := swiftFolders[key]; !ok || (inSources && filepath.Base(filepath.Dir(old)) != "Sources") {
				swiftFolders[key] = dir
				out[key] = f
			}
		}
	}
	for _, f := range files {
		dir := filepath.Dir(f)
		switch filepath.Base(f) {
		case "Cargo.toml":
			data, err := os.ReadFile(filepath.Join(root, f))
			if err != nil {
				continue
			}
			text := string(data)
			i := strings.Index(text, "[package]")
			if i < 0 {
				continue
			}
			m := name.FindStringSubmatch(text[i:])
			if m == nil {
				continue
			}
			for _, entry := range []string{"src/lib.rs", "src/main.rs"} {
				if p := filepath.Join(dir, entry); has[p] {
					out["rust "+strings.ReplaceAll(m[1], "-", "_")] = p
					break
				}
			}
		case "package.json":
			if skipped(f) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(root, f))
			if err != nil {
				continue
			}
			m := jsName.FindStringSubmatch(string(data))
			if m == nil {
				continue
			}
			for _, entry := range []string{"src/index.ts", "src/index.tsx", "index.ts", "src/index.js", "index.js", "src/main.ts", "lib/index.js"} {
				if p := filepath.Join(dir, entry); has[p] {
					out[m[1]] = p
					break
				}
			}
		}
	}
	return out
}

// resolveSwift finds the module an import names: a Swift package's target,
// or a folder of the repository with its name.
func resolveSwift(_, spec string, _ func(string) bool, pkgs map[string]string) string {
	return pkgs["swift "+spec]
}

// appleModules are modules of the system, which a folder of the same name in
// the repository is not.
var appleModules = map[string]bool{}

func init() {
	for _, m := range strings.Fields(`Foundation SwiftUI UIKit AppKit Combine Observation SwiftData CoreData os Darwin
		XCTest Testing CoreGraphics QuartzCore AVFoundation AVKit Photos PhotosUI MapKit Metal MetalKit
		MetalPerformanceShaders simd Accelerate CoreImage CoreML Vision ARKit RealityKit SceneKit SpriteKit
		GameKit StoreKit WidgetKit ActivityKit AppIntents Network Security CryptoKit OSLog
		UniformTypeIdentifiers CoreLocation CoreMotion HealthKit UserNotifications WebKit PDFKit Charts
		TipKit Contacts EventKit CloudKit CoreText ImageIO CoreVideo CoreMedia AudioToolbox Speech
		NaturalLanguage CoreBluetooth MultipeerConnectivity LocalAuthentication AuthenticationServices
		BackgroundTasks Dispatch ObjectiveC Synchronization RegexBuilder Cocoa Carbon IOKit
		ServiceManagement ScreenCaptureKit CoreServices SystemConfiguration QuickLook
		QuickLookThumbnailing FoundationModels Translation SafariServices MessageUI CoreTransferable`) {
		appleModules[m] = true
	}
}

// resolvePython finds the file an import names, from the importing file's
// folder for a relative import, or else from any folder above it.
func resolvePython(from, spec string, has func(string) bool, _ map[string]string) string {
	dots := len(spec) - len(strings.TrimLeft(spec, "."))
	path := strings.ReplaceAll(strings.TrimLeft(spec, "."), ".", "/")
	try := func(dir string) string {
		p := filepath.Join(dir, path)
		for _, f := range []string{p + ".py", filepath.Join(p, "__init__.py")} {
			if has(f) {
				return f
			}
		}
		return ""
	}
	dir := filepath.Dir(from)
	if dots > 0 {
		for range dots - 1 {
			dir = filepath.Dir(dir)
		}
		return try(dir)
	}
	for {
		if f := try(dir); f != "" {
			return f
		}
		if dir == "." || dir == "/" {
			return ""
		}
		dir = filepath.Dir(dir)
	}
}

// resolveRust finds the file of a module that a mod or a use crate:: names.
func resolveRust(from, spec string, has func(string) bool, pkgs map[string]string) string {
	if first, _, ok := strings.Cut(spec, "::"); ok && first != "crate" {
		// Another crate of the workspace.
		return pkgs["rust "+first]
	}
	spec = strings.TrimPrefix(spec, "crate::")
	if !strings.Contains(spec, "::") && !strings.Contains(from, "::") {
		// mod name; beside the file, or in the file's own folder.
		dir := filepath.Dir(from)
		if b := strings.TrimSuffix(filepath.Base(from), ".rs"); b != "mod" && b != "lib" && b != "main" {
			dir = filepath.Join(dir, b)
		}
		for _, f := range []string{filepath.Join(dir, spec+".rs"), filepath.Join(dir, spec, "mod.rs")} {
			if has(f) {
				return f
			}
		}
	}
	// use crate::a::b::C: from the crate's src folder, the longest path that
	// is a file.
	src := from
	for src != "." && filepath.Base(src) != "src" {
		src = filepath.Dir(src)
	}
	parts := strings.Split(spec, "::")
	for n := len(parts); n > 0; n-- {
		p := filepath.Join(append([]string{src}, parts[:n]...)...)
		for _, f := range []string{p + ".rs", filepath.Join(p, "mod.rs")} {
			if has(f) {
				return f
			}
		}
	}
	return ""
}
