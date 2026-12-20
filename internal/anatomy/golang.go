package anatomy

import (
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/packages"
)

// goRoles names the library calls that give a Go function a role, by package
// path, and optionally by the function's name.
var goRoles = []struct {
	pkg, name string
	role      Role
}{
	{"net/http", "", Network},
	{"net", "", Network},
	{"net/rpc", "", Network},
	{"google.golang.org/grpc", "", Network},
	{"github.com/gorilla/websocket", "", Network},
	{"encoding/json", "", Decode},
	{"encoding/xml", "", Decode},
	{"encoding/gob", "", Decode},
	{"encoding/csv", "", Decode},
	{"gopkg.in/yaml.v3", "", Decode},
	{"github.com/BurntSushi/toml", "", Decode},
	{"google.golang.org/protobuf/proto", "", Decode},
	{"database/sql", "", Storage},
	{"os", "ReadFile", Storage},
	{"os", "WriteFile", Storage},
	{"os", "Open", Storage},
	{"os", "OpenFile", Storage},
	{"os", "Create", Storage},
	{"os", "Rename", Storage},
	{"os", "Remove", Storage},
	{"os", "RemoveAll", Storage},
	{"os", "MkdirAll", Storage},
	{"os", "ReadDir", Storage},
	{"path/filepath", "WalkDir", Storage},
	{"path/filepath", "Walk", Storage},
	{"os/exec", "", Process},
	{"syscall", "Kill", Process},
	{"syscall", "Exec", Process},
	{"os", "StartProcess", Process},
	{"os", "FindProcess", Process},
	{"fmt", "Print", UI},
	{"fmt", "Println", UI},
	{"fmt", "Printf", UI},
	{"golang.org/x/term", "", UI},
	{"github.com/charmbracelet/bubbletea", "", UI},
	{"github.com/charmbracelet/lipgloss", "", UI},
	{"github.com/gdamore/tcell/v2", "", UI},
}

func goRole(pkg, name string) Role {
	for _, r := range goRoles {
		if r.pkg == pkg && (r.name == "" || r.name == name) {
			return r.role
		}
	}
	return NoRole
}

// goModules finds the Go modules in the repository: each folder with a go.mod.
func goModules(files []string) []string {
	var dirs []string
	for _, f := range files {
		if filepath.Base(f) == "go.mod" {
			dirs = append(dirs, filepath.Dir(f))
		}
	}
	return dirs
}

// analyzeGo reads the Go modules in the repository with the type checker. It
// knows the packages, files, types and functions, and resolves each call and
// type reference.
// goDirs are where the go command is usually installed.
var goDirs = []string{"/opt/homebrew/bin", "/usr/local/go/bin", "/usr/local/bin"}

// goOnPath puts the go command on PATH when it is missing: a pane that Rex
// starts without a shell has a short PATH. The loader looks go up on this
// program's PATH, so the change goes here and not in the loader's Env.
func goOnPath() {
	if _, err := exec.LookPath("go"); err == nil {
		return
	}
	for _, dir := range goDirs {
		if _, err := os.Stat(filepath.Join(dir, "go")); err == nil {
			os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			return
		}
	}
}

func analyzeGo(g *Graph, files []string) {
	dirs := goModules(files)
	if len(dirs) == 0 {
		return
	}
	g.Levels["Go"] = Semantic
	goOnPath()
	for _, dir := range dirs {
		cfg := &packages.Config{
			Dir:  filepath.Join(g.Root, dir),
			Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports | packages.NeedModule,
			// Read only: the go command must not change go.mod or go.sum.
			Env: append(os.Environ(), "GOFLAGS=-mod=readonly"),
		}
		pkgs, err := packages.Load(cfg, "./...")
		if err != nil {
			g.Partial = append(g.Partial, dir+": "+err.Error())
			continue
		}
		r := &goReader{g: g, objs: map[types.Object]string{}}
		for _, p := range pkgs {
			if len(p.Errors) > 0 {
				// The package's folder, and the first line of its first error.
				where := p.PkgPath
				if len(p.GoFiles) > 0 {
					where = r.rel(filepath.Dir(p.GoFiles[0]))
				}
				msg, _, _ := strings.Cut(p.Errors[0].Msg, "\n")
				if p.Module != nil {
					msg = strings.ReplaceAll(msg, p.Module.Path+"/", "")
				}
				g.Partial = append(g.Partial, where+": "+msg)
			}
			r.declare(p)
		}
		for _, p := range pkgs {
			r.link(p)
		}
		r.implementations()
	}
}

type goReader struct {
	g    *Graph
	objs map[types.Object]string // the node of each declared function and type
	fset *token.FileSet
}

func (r *goReader) rel(path string) string {
	if rel, err := filepath.Rel(r.g.Root, path); err == nil {
		return rel
	}
	return path
}

func (r *goReader) ref(pos token.Pos) Ref {
	p := r.fset.Position(pos)
	return Ref{Path: r.rel(p.Filename), Line: p.Line}
}

// declare adds the package, its files, and the types and functions it
// declares.
func (r *goReader) declare(p *packages.Package) {
	if len(p.Syntax) == 0 {
		return
	}
	r.fset = p.Fset
	dir := r.rel(filepath.Dir(p.GoFiles[0]))
	mod := r.g.Add(&Node{ID: "m:" + dir, Kind: Module, Name: p.Name, Path: dir, Lang: "Go"})
	if p.Name == "main" {
		mod.Name = filepath.Base(dir)
	}
	for _, f := range p.Syntax {
		path := r.rel(p.Fset.File(f.Pos()).Name())
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file := r.g.Add(&Node{ID: "f:" + path, Kind: File, Name: filepath.Base(path), Parent: mod.ID, Path: path, Lang: "Go"})
		file.Lines = codeLines(filepath.Join(r.g.Root, path))
		if f.Doc != nil && mod.Doc == "" {
			mod.Doc = firstSentence(f.Doc.Text())
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				for _, s := range d.Specs {
					ts, ok := s.(*ast.TypeSpec)
					if !ok {
						continue
					}
					obj := p.TypesInfo.Defs[ts.Name]
					if obj == nil {
						continue
					}
					doc := ts.Doc
					if doc == nil {
						doc = d.Doc
					}
					id := "t:" + p.PkgPath + "." + ts.Name.Name
					n := r.g.Add(&Node{ID: id, Kind: Type, Name: ts.Name.Name, Parent: file.ID, Path: path, Line: r.ref(ts.Pos()).Line, Lang: "Go", Exported: ts.Name.IsExported()})
					n.Lines = r.lines(ts.Pos(), ts.End())
					if doc != nil {
						n.Doc = firstSentence(doc.Text())
					}
					r.objs[obj] = id
				}
			case *ast.FuncDecl:
				obj := p.TypesInfo.Defs[d.Name]
				if obj == nil {
					continue
				}
				parent, name := file.ID, d.Name.Name
				if d.Recv != nil && len(d.Recv.List) > 0 {
					if t := recvName(d.Recv.List[0].Type); t != "" {
						name = t + "." + d.Name.Name
						if tid := "t:" + p.PkgPath + "." + t; r.g.Nodes[tid] != nil {
							parent = tid
						}
					}
				}
				id := "fn:" + p.PkgPath + "." + name
				n := r.g.Add(&Node{ID: id, Kind: Func, Name: name, Parent: parent, Path: path, Line: r.ref(d.Pos()).Line, Lang: "Go", Exported: d.Name.IsExported()})
				n.Lines = r.lines(d.Pos(), d.End())
				n.Complexity = complexity(d.Body)
				if d.Doc != nil {
					n.Doc = firstSentence(d.Doc.Text())
				}
				if p.Name == "main" && d.Recv == nil && d.Name.Name == "main" {
					n.Role(Entry, r.ref(d.Pos()))
				}
				r.objs[obj] = id
			}
		}
	}
}

func (r *goReader) lines(from, to token.Pos) int {
	return r.fset.Position(to).Line - r.fset.Position(from).Line + 1
}

// recvName is the type of a method's receiver, without a pointer or type
// parameters.
func recvName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return recvName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvName(t.X)
	case *ast.IndexListExpr:
		return recvName(t.X)
	}
	return ""
}

// complexity counts the branches in a function body, plus one.
func complexity(body *ast.BlockStmt) int {
	if body == nil {
		return 1
	}
	n := 1
	ast.Inspect(body, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.CaseClause, *ast.CommClause:
			n++
		case *ast.BinaryExpr:
			if x.Op == token.LAND || x.Op == token.LOR {
				n++
			}
		}
		return true
	})
	return n
}

// link adds the package's imports, and the calls and type references in its
// functions.
func (r *goReader) link(p *packages.Package) {
	if len(p.Syntax) == 0 {
		return
	}
	r.fset = p.Fset
	mod := "m:" + r.rel(filepath.Dir(p.GoFiles[0]))
	for _, f := range p.Syntax {
		path := r.rel(p.Fset.File(f.Pos()).Name())
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		for _, imp := range f.Imports {
			ip := strings.Trim(imp.Path.Value, `"`)
			to := r.moduleOf(p.Imports[ip])
			r.g.Link(mod, to, Imports, Resolved, r.ref(imp.Pos()))
		}
		for _, d := range f.Decls {
			from := "f:" + path
			var body ast.Node = d
			if fd, ok := d.(*ast.FuncDecl); ok {
				if id := r.objs[p.TypesInfo.Defs[fd.Name]]; id != "" {
					from = id
				}
				if fd.Body == nil {
					continue
				}
				body = fd.Body
			}
			r.walk(p, from, body)
		}
	}
}

// moduleOf is the node of an imported package: a module of the repository,
// or a library outside it.
func (r *goReader) moduleOf(p *packages.Package) string {
	if p == nil {
		return ""
	}
	if len(p.GoFiles) > 0 {
		if dir := r.rel(filepath.Dir(p.GoFiles[0])); !strings.HasPrefix(dir, "..") && !filepath.IsAbs(dir) {
			return "m:" + dir
		}
	}
	id := "x:" + p.PkgPath
	r.g.Add(&Node{ID: id, Kind: Module, Name: p.PkgPath, Path: p.PkgPath, Lang: "Go", External: true})
	return id
}

// walk finds the calls and type references inside one declaration.
func (r *goReader) walk(p *packages.Package, from string, body ast.Node) {
	caller := r.g.Nodes[from]
	callees := map[*ast.Ident]bool{} // names in call position, counted as calls
	ast.Inspect(body, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.CallExpr:
			switch f := ast.Unparen(x.Fun).(type) {
			case *ast.Ident:
				callees[f] = true
			case *ast.SelectorExpr:
				callees[f.Sel] = true
			}
			fn := calledFunc(p.TypesInfo, x.Fun)
			if fn == nil {
				return true
			}
			at := r.ref(x.Lparen)
			if id := r.objs[fn.Origin()]; id != "" {
				e := r.g.Link(from, id, Calls, Resolved, at)
				if e != nil && len(e.Carries) == 0 {
					e.Carries = carried(fn)
				}
				return true
			}
			if fn.Pkg() == nil {
				return true
			}
			// A call into a library: the library is a dependency, and the call
			// may give the caller a role.
			if role := goRole(fn.Pkg().Path(), fn.Name()); role != NoRole && caller != nil {
				caller.Role(role, at)
			}
			if recv := fn.Signature().Recv(); recv != nil {
				if id := r.objs[typeName(recv.Type())]; id != "" {
					// A method of an interface the repository declares: the call
					// goes to whichever type implements it.
					r.g.Link(from, id, Uses, Resolved, at)
				}
			}
		case *ast.Ident:
			switch obj := p.TypesInfo.Uses[x].(type) {
			case *types.TypeName:
				if id := r.objs[obj]; id != "" {
					r.g.Link(from, id, Uses, Resolved, r.ref(x.Pos()))
				}
			case *types.Func:
				// A function used as a value, such as a callback.
				if id := r.objs[obj.Origin()]; id != "" && !callees[x] {
					r.g.Link(from, id, Uses, Resolved, r.ref(x.Pos()))
				}
			}
		}
		return true
	})
}

// calledFunc is the function a call expression calls, when the type checker
// knows it.
func calledFunc(info *types.Info, fun ast.Expr) *types.Func {
	switch f := ast.Unparen(fun).(type) {
	case *ast.Ident:
		fn, _ := info.Uses[f].(*types.Func)
		return fn
	case *ast.SelectorExpr:
		fn, _ := info.Uses[f.Sel].(*types.Func)
		return fn
	case *ast.IndexExpr:
		return calledFunc(info, f.X)
	case *ast.IndexListExpr:
		return calledFunc(info, f.X)
	}
	return nil
}

// typeName is the named type under pointers, or nil.
func typeName(t types.Type) *types.TypeName {
	for {
		switch u := t.(type) {
		case *types.Pointer:
			t = u.Elem()
		case *types.Named:
			return u.Origin().Obj()
		case *types.Alias:
			t = types.Unalias(u)
		default:
			return nil
		}
	}
}

// carried names the named types a function takes and returns, which is the
// data that moves along a call to it.
func carried(fn *types.Func) []string {
	sig := fn.Signature()
	var out []string
	seen := map[string]bool{}
	add := func(tup *types.Tuple, dir string) {
		for i := range tup.Len() {
			tn := typeName(tup.At(i).Type())
			if tn == nil || tn.Pkg() == nil {
				continue
			}
			name := dir + tn.Name()
			if tn.Name() == "error" || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, name)
		}
	}
	add(sig.Params(), "→ ")
	add(sig.Results(), "← ")
	return out
}

// implementations links each type of the repository to the interfaces of the
// repository it satisfies.
func (r *goReader) implementations() {
	var ifaces, concrete []*types.TypeName
	for obj := range r.objs {
		tn, ok := obj.(*types.TypeName)
		if !ok {
			continue
		}
		if types.IsInterface(tn.Type()) {
			if tn.Type().Underlying().(*types.Interface).NumMethods() > 0 {
				ifaces = append(ifaces, tn)
			}
		} else {
			concrete = append(concrete, tn)
		}
	}
	for _, c := range concrete {
		if _, named := c.Type().(*types.Named); !named {
			continue
		}
		for _, i := range ifaces {
			iface := i.Type().Underlying().(*types.Interface)
			if types.Implements(c.Type(), iface) || types.Implements(types.NewPointer(c.Type()), iface) {
				r.g.Link(r.objs[c], r.objs[i], Implements, Resolved, Ref{Path: r.g.Nodes[r.objs[c]].Path, Line: r.g.Nodes[r.objs[c]].Line})
			}
		}
	}
}
