package resolver

import (
	"context"
	"path"
	"strings"

	"repomind/internal/domain"
)

type Input struct {
	RepoID     int64
	RepoPath   string
	ModulePath string
	Files      []domain.FileMeta
	Symbols    []domain.Symbol
	Imports    []domain.ImportRecord
	Calls      []domain.CallSite
}

type Resolver interface {
	Resolve(ctx context.Context, input Input) (domain.Resolution, error)
}

type StaticResolver struct{}

func New() *StaticResolver { return &StaticResolver{} }

type symbolIndex struct {
	byQN   map[string][]domain.Symbol
	byName map[string][]domain.Symbol
}

type fileImports struct {
	goAliases  map[string][]string
	goDots     []string
	pyPrefixes map[string]string
	pyFrom     map[string][]string
	pyStars    []string
}

func (r *StaticResolver) Resolve(ctx context.Context, input Input) (domain.Resolution, error) {
	res := domain.Resolution{Edges: make([]domain.Edge, 0), ImportFiles: make(map[int64]int64), TotalCalls: len(input.Calls)}
	files := make(map[int64]domain.FileMeta, len(input.Files))
	for _, f := range input.Files {
		files[f.ID] = f
	}

	idx := symbolIndex{byQN: make(map[string][]domain.Symbol), byName: make(map[string][]domain.Symbol)}
	symbolsByID := make(map[int64]domain.Symbol, len(input.Symbols))
	classQNs := make(map[string]bool)
	typeQNs := make(map[string]bool)
	for _, sym := range input.Symbols {
		idx.byQN[sym.QualifiedName] = append(idx.byQN[sym.QualifiedName], sym)
		idx.byName[sym.Language+"\x00"+sym.Name] = append(idx.byName[sym.Language+"\x00"+sym.Name], sym)
		symbolsByID[sym.ID] = sym
		if sym.Kind == domain.KindClass {
			classQNs[sym.QualifiedName] = true
		}
		if sym.Kind == domain.KindType {
			typeQNs[sym.QualifiedName] = true
		}
	}

	moduleFiles := make(map[string]int64)
	for _, f := range input.Files {
		if f.Language == "python" {
			mod := pyModuleName(f.RelPath)
			if _, exists := moduleFiles[mod]; !exists {
				moduleFiles[mod] = f.ID
			}
		} else if f.Language == "go" {
			pkg := goPackagePath(input.ModulePath, f.RelPath)
			if _, exists := moduleFiles["go:"+pkg]; !exists {
				moduleFiles["go:"+pkg] = f.ID
			}
		}
	}

	resolvePyModule := func(base string) string {
		if base == "" {
			return ""
		}
		if _, ok := moduleFiles[base]; ok {
			return base
		}
		match, count := "", 0
		for mod := range moduleFiles {
			if strings.HasSuffix(mod, "."+base) {
				match = mod
				count++
			}
		}
		if count == 1 {
			return match
		}
		return base
	}

	importsByFile := make(map[int64][]domain.ImportRecord)
	fileImp := make(map[int64]*fileImports)
	getFileImp := func(fileID int64) *fileImports {
		if fi, ok := fileImp[fileID]; ok {
			return fi
		}
		fi := &fileImports{
			goAliases: make(map[string][]string), pyPrefixes: make(map[string]string), pyFrom: make(map[string][]string),
		}
		fileImp[fileID] = fi
		return fi
	}
	seenEdges := make(map[string]bool)
	addEdge := func(e domain.Edge) {
		key := edgeKey(e)
		if seenEdges[key] {
			return
		}
		seenEdges[key] = true
		res.Edges = append(res.Edges, e)
	}

	for _, imp := range input.Imports {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		f, ok := files[imp.FileID]
		if !ok {
			continue
		}
		importsByFile[f.ID] = append(importsByFile[f.ID], imp)
		fi := getFileImp(f.ID)
		external := imp.RawPath
		switch f.Language {
		case "go":
			alias := imp.Alias
			if alias == "" {
				alias = path.Base(imp.RawPath)
			}
			if alias != "." && alias != "_" && alias != "" {
				fi.goAliases[alias] = append(fi.goAliases[alias], imp.RawPath)
			} else if alias == "." {
				fi.goDots = append(fi.goDots, imp.RawPath)
			}
		case "python":
			if imp.ImportedName == "" {
				if imp.Alias != "" {
					fi.pyPrefixes[imp.Alias] = imp.RawPath
				} else {
					first := strings.SplitN(imp.RawPath, ".", 2)[0]
					if first != "" && !strings.HasPrefix(first, ".") {
						fi.pyPrefixes[first] = first
					}
				}
			} else {
				base := resolvePyModule(normalizePyImport(imp.RawPath, f.RelPath))
				if base != "" && imp.ImportedName == "*" {
					fi.pyStars = append(fi.pyStars, base)
				} else if base != "" {
					alias := imp.Alias
					if alias == "" {
						alias = imp.ImportedName
					}
					fi.pyPrefixes[alias] = base + "." + imp.ImportedName
					fi.pyFrom[alias] = append(fi.pyFrom[alias], base+"."+imp.ImportedName)
					fi.pyFrom[imp.ImportedName] = append(fi.pyFrom[imp.ImportedName], base+"."+imp.ImportedName)
				}
			}
		}

		resolvedFileID := int64(0)
		if f.Language == "go" {
			if id, ok := moduleFiles["go:"+imp.RawPath]; ok {
				resolvedFileID = id
			}
		} else if f.Language == "python" {
			base := resolvePyModule(normalizePyImport(imp.RawPath, f.RelPath))
			if base != "" {
				external = base
				if id, ok := moduleFiles[base]; ok {
					resolvedFileID = id
				} else if imp.ImportedName != "" {
					if id, ok := moduleFiles[base+"."+imp.ImportedName]; ok {
						resolvedFileID = id
						external = base + "." + imp.ImportedName
					}
				}
			}
		}
		if resolvedFileID != 0 {
			res.ImportFiles[imp.ID] = resolvedFileID
		}
		ext := external
		addEdge(domain.Edge{
			SrcFileID: f.ID, DstExternal: &ext, Kind: domain.RelationImports,
			Confidence: domain.ConfidenceConfirmed, Reason: "explicit_import",
			FileID: f.ID, Line: imp.Line, Col: 1,
		})
	}

	for _, call := range input.Calls {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if call.EnclosingSymbolID == nil {
			continue
		}
		enclosing, ok := symbolsByID[*call.EnclosingSymbolID]
		if !ok {
			continue
		}
		f, ok := files[call.FileID]
		if !ok {
			continue
		}
		callee := strings.TrimSpace(call.Callee)
		if callee == "" {
			continue
		}
		receiver := ""
		name := callee
		if dot := strings.LastIndex(callee, "."); dot >= 0 {
			receiver = callee[:dot]
			name = callee[dot+1:]
		}
		if name == "" {
			continue
		}
		fi := getFileImp(f.ID)
		baseEdge := domain.Edge{
			SrcSymbolID: &enclosing.ID, SrcFileID: enclosing.FileID,
			Kind: domain.RelationCalls, FileID: f.ID, Line: call.Line, Col: call.Col,
		}
		addCall := func(target domain.Symbol, confidence domain.Confidence, reason string) {
			e := baseEdge
			targetID := target.ID
			e.DstSymbolID = &targetID
			e.Confidence = confidence
			e.Reason = reason
			addEdge(e)
		}

		switch f.Language {
		case "go":
			pkgPath := goPackagePath(input.ModulePath, f.RelPath)
			if receiver == "" {
				if target, ok := idx.one(pkgPath+"."+name, domain.KindFunction, domain.KindType); ok {
					addCall(target, domain.ConfidenceConfirmed, "same_package_call")
					continue
				}
				resolved := false
				for _, dotPkg := range fi.goDots {
					if target, ok := idx.one(dotPkg+"."+name, domain.KindFunction, domain.KindType); ok {
						addCall(target, domain.ConfidenceConfirmed, "dot_import_call")
						resolved = true
						break
					}
				}
				if resolved {
					continue
				}
				if call.Hint != "" {
					if target, ok := idx.oneAny(call.Hint); ok && target.Language == "go" {
						addCall(target, domain.ConfidenceConfirmed, "type_checked_call")
						continue
					}
				}
				if target, ok := idx.uniqueByName("go", name, domain.KindFunction, domain.KindType); ok {
					addCall(target, domain.ConfidenceUncertain, "unique_name_match")
					continue
				}
				res.UnresolvedCalls++
				continue
			}

			first := strings.SplitN(receiver, ".", 2)[0]
			if rawPaths, ok := fi.goAliases[first]; ok {
				rest := strings.TrimPrefix(receiver, first)
				resolved, importedExternal := false, false
				for _, raw := range rawPaths {
					if _, local := moduleFiles["go:"+raw]; !local {
						importedExternal = true
						continue
					}
					targetQN := raw + rest + "." + name
					if target, ok := idx.one(targetQN, domain.KindFunction, domain.KindType, domain.KindMethod); ok {
						addCall(target, domain.ConfidenceConfirmed, "imported_call")
						resolved = true
						break
					}
				}
				if resolved {
					continue
				}
				if importedExternal {
					res.UnresolvedCalls++
					continue
				}
			}
			if call.Hint != "" {
				if target, ok := idx.oneAny(call.Hint); ok && target.Language == "go" {
					addCall(target, domain.ConfidenceConfirmed, "type_checked_call")
					continue
				}
			}
			if enclosing.ParentQualifiedName != "" && typeQNs[enclosing.ParentQualifiedName] {
				if target, ok := idx.one(enclosing.ParentQualifiedName+"."+name, domain.KindMethod); ok {
					addCall(target, domain.ConfidenceConfirmed, "same_type_call")
					continue
				}
			}
			if first != receiver {
				// pkg.Type.Method with a local package alias.
				if rawPaths, ok := fi.goAliases[first]; ok && len(rawPaths) > 0 {
					targetQN := rawPaths[0] + strings.TrimPrefix(receiver, first) + "." + name
					if target, ok := idx.one(targetQN, domain.KindMethod, domain.KindFunction); ok {
						addCall(target, domain.ConfidenceConfirmed, "imported_call")
						continue
					}
				}
			}
			if target, ok := idx.uniqueByName("go", name, domain.KindMethod, domain.KindFunction); ok {
				addCall(target, domain.ConfidenceUncertain, "unique_method_name")
				continue
			}
			res.UnresolvedCalls++

		case "python":
			mod := pyModuleName(f.RelPath)
			if receiver == "" {
				if target, ok := idx.one(mod+"."+name, domain.KindFunction, domain.KindClass); ok {
					addCall(target, domain.ConfidenceConfirmed, "same_module_call")
					continue
				}
				resolved := false
				for _, fromQN := range fi.pyFrom[name] {
					if target, ok := idx.one(fromQN, domain.KindFunction, domain.KindClass); ok {
						addCall(target, domain.ConfidenceConfirmed, "imported_call")
						resolved = true
						break
					}
				}
				if resolved {
					continue
				}
				for _, starMod := range fi.pyStars {
					if target, ok := idx.one(starMod+"."+name, domain.KindFunction, domain.KindClass); ok {
						addCall(target, domain.ConfidenceConfirmed, "star_import_call")
						resolved = true
						break
					}
				}
				if resolved {
					continue
				}
				if isPythonBuiltin(name) {
					continue
				}
				if target, ok := idx.uniqueByName("python", name, domain.KindFunction, domain.KindClass); ok {
					addCall(target, domain.ConfidenceUncertain, "unique_name_match")
					continue
				}
				res.UnresolvedCalls++
				continue
			}

			first := strings.SplitN(receiver, ".", 2)[0]
			if prefix, ok := fi.pyPrefixes[first]; ok {
				targetQN := prefix + strings.TrimPrefix(receiver, first) + "." + name
				if target, ok := idx.one(targetQN, domain.KindFunction, domain.KindMethod, domain.KindClass); ok {
					addCall(target, domain.ConfidenceConfirmed, "imported_call")
					continue
				}
				if _, local := moduleFiles[prefix]; local {
					res.UnresolvedCalls++
					continue
				}
				res.UnresolvedCalls++
				continue
			}
			if enclosing.ParentQualifiedName != "" && classQNs[enclosing.ParentQualifiedName] {
				if target, ok := idx.one(enclosing.ParentQualifiedName+"."+name, domain.KindMethod); ok {
					addCall(target, domain.ConfidenceConfirmed, "same_class_call")
					continue
				}
			}
			if !strings.Contains(receiver, ".") {
				if target, ok := idx.one(mod+"."+receiver+"."+name, domain.KindMethod); ok {
					addCall(target, domain.ConfidenceConfirmed, "class_method_call")
					continue
				}
			}
			if target, ok := idx.uniqueByName("python", name, domain.KindMethod, domain.KindFunction); ok {
				addCall(target, domain.ConfidenceUncertain, "unique_method_name")
				continue
			}
			res.UnresolvedCalls++
		}
	}

	return res, nil
}

func (idx symbolIndex) one(qn string, kinds ...domain.SymbolKind) (domain.Symbol, bool) {
	var found domain.Symbol
	count := 0
	for _, s := range idx.byQN[qn] {
		if matchesKind(s.Kind, kinds) {
			found = s
			count++
		}
	}
	return found, count == 1
}

func (idx symbolIndex) oneAny(qn string) (domain.Symbol, bool) {
	list := idx.byQN[qn]
	if len(list) == 1 {
		return list[0], true
	}
	return domain.Symbol{}, false
}

func (idx symbolIndex) uniqueByName(language, name string, kinds ...domain.SymbolKind) (domain.Symbol, bool) {
	var found domain.Symbol
	count := 0
	for _, s := range idx.byName[language+"\x00"+name] {
		if matchesKind(s.Kind, kinds) {
			found = s
			count++
		}
	}
	return found, count == 1
}

func matchesKind(kind domain.SymbolKind, kinds []domain.SymbolKind) bool {
	if len(kinds) == 0 {
		return true
	}
	for _, k := range kinds {
		if kind == k {
			return true
		}
	}
	return false
}

func edgeKey(e domain.Edge) string {
	src, dst := int64(0), int64(0)
	if e.SrcSymbolID != nil {
		src = *e.SrcSymbolID
	}
	if e.DstSymbolID != nil {
		dst = *e.DstSymbolID
	}
	ext := ""
	if e.DstExternal != nil {
		ext = *e.DstExternal
	}
	return strings.Join([]string{
		itoa(src), itoa(dst), ext, string(e.Kind), string(e.Confidence), e.Reason,
		itoa(e.FileID), itoa(int64(e.Line)), itoa(int64(e.Col)),
	}, "|")
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func goPackagePath(modulePath, relPath string) string {
	dir := path.Dir(relPath)
	if dir == "." {
		dir = ""
	}
	if modulePath != "" {
		if dir == "" {
			return modulePath
		}
		return modulePath + "/" + dir
	}
	if dir != "" {
		return dir
	}
	return strings.TrimSuffix(path.Base(relPath), ".go")
}

func pyModuleName(relPath string) string {
	p := strings.TrimSuffix(strings.ReplaceAll(relPath, "\\", "/"), ".py")
	parts := strings.Split(p, "/")
	if len(parts) > 0 && parts[len(parts)-1] == "__init__" {
		parts = parts[:len(parts)-1]
	}
	clean := parts[:0]
	for _, part := range parts {
		if part != "" {
			clean = append(clean, part)
		}
	}
	if len(clean) == 0 {
		return "__init__"
	}
	return strings.Join(clean, ".")
}

func normalizePyImport(raw, importerRel string) string {
	if !strings.HasPrefix(raw, ".") {
		return raw
	}
	level := 0
	for level < len(raw) && raw[level] == '.' {
		level++
	}
	rest := raw[level:]
	mod := pyModuleName(importerRel)
	parts := strings.Split(mod, ".")
	if path.Base(importerRel) != "__init__.py" {
		if len(parts) > 0 {
			parts = parts[:len(parts)-1]
		}
	}
	up := level - 1
	if up > len(parts) {
		return ""
	}
	if up > 0 {
		parts = parts[:len(parts)-up]
	}
	if rest != "" {
		parts = append(parts, strings.Split(rest, ".")...)
	}
	// Drop an accidental "__init__" root marker.
	if len(parts) == 1 && parts[0] == "__init__" {
		return ""
	}
	return strings.Join(parts, ".")
}

var pythonBuiltins = map[string]bool{
	"abs": true, "all": true, "any": true, "ascii": true, "bin": true, "bool": true, "breakpoint": true,
	"bytearray": true, "bytes": true, "callable": true, "chr": true, "classmethod": true, "compile": true,
	"complex": true, "delattr": true, "dict": true, "dir": true, "divmod": true, "enumerate": true,
	"eval": true, "exec": true, "filter": true, "float": true, "format": true, "frozenset": true,
	"getattr": true, "globals": true, "hasattr": true, "hash": true, "help": true, "hex": true, "id": true,
	"input": true, "int": true, "isinstance": true, "issubclass": true, "iter": true, "len": true,
	"list": true, "locals": true, "map": true, "max": true, "memoryview": true, "min": true, "next": true,
	"object": true, "oct": true, "open": true, "ord": true, "pow": true, "print": true, "property": true,
	"range": true, "repr": true, "reversed": true, "round": true, "set": true, "setattr": true,
	"slice": true, "sorted": true, "staticmethod": true, "str": true, "sum": true, "super": true,
	"tuple": true, "type": true, "vars": true, "zip": true, "__import__": true, "__name__": true,
	"Exception": true, "ValueError": true, "TypeError": true, "KeyError": true, "RuntimeError": true,
	"OSError": true, "IndexError": true, "StopIteration": true, "NotImplementedError": true,
}

func isPythonBuiltin(name string) bool { return pythonBuiltins[name] }
