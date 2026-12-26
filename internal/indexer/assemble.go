package indexer

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"

	"repomind/internal/domain"
)

type analysedFile struct {
	meta   domain.FileMeta
	result *domain.ParseResult
}

// assemble numbers the records of every file and links them to each other. The
// numbering depends only on the content, so equal input gives equal snapshots.
func assemble(files []analysedFile) domain.Snapshot {
	snap := domain.Snapshot{Exports: make(map[int64][]domain.Export), Values: make(map[int64][]domain.Value)}
	declared := make(map[string][]declaration) // By file and qualified name.
	types := make(map[string]int64)            // By language and qualified name; the first wins.
	for i, f := range files {
		fileID := int64(i + 1)
		f.meta.ID = fileID
		snap.Files = append(snap.Files, f.meta)
		if f.result == nil {
			continue
		}
		symbols := append([]domain.Symbol(nil), f.result.Symbols...)
		sort.SliceStable(symbols, func(i, j int) bool {
			if symbols[i].StartLine != symbols[j].StartLine {
				return symbols[i].StartLine < symbols[j].StartLine
			}
			return symbols[i].QualifiedName < symbols[j].QualifiedName
		})
		ordinals := make(map[string]int, len(symbols))
		for _, sym := range symbols {
			identity := string(sym.Kind) + "\x00" + sym.QualifiedName
			sym.ID = int64(len(snap.Symbols) + 1)
			sym.FileID, sym.File, sym.Language = fileID, f.meta.RelPath, f.meta.Language
			sym.Ordinal = ordinals[identity]
			ordinals[identity]++
			sym.Key = symbolKey(sym)
			snap.Symbols = append(snap.Symbols, sym)
			local := fileScoped(fileID, sym.QualifiedName)
			declared[local] = append(declared[local], declaration{id: sym.ID, start: sym.StartLine, end: sym.EndLine})
			if sym.Kind.IsType() {
				global := sym.Language + "\x00" + sym.QualifiedName
				if _, taken := types[global]; !taken {
					types[global] = sym.ID
				}
			}
		}
		if len(f.result.Exports) > 0 {
			snap.Exports[fileID] = f.result.Exports
		}
		if len(f.result.Values) > 0 {
			snap.Values[fileID] = f.result.Values
		}
		for _, imp := range f.result.Imports {
			imp.ID, imp.FileID = int64(len(snap.Imports)+1), fileID
			snap.Imports = append(snap.Imports, imp)
		}
		for _, call := range f.result.Calls {
			call.ID, call.FileID = int64(len(snap.Calls)+1), fileID
			call.File, call.Language = f.meta.RelPath, f.meta.Language
			if call.EnclosingQN != "" {
				if id, ok := enclosingDeclaration(declared[fileScoped(fileID, call.EnclosingQN)], call.Line); ok {
					call.EnclosingSymbolID = &id
				}
			}
			snap.Calls = append(snap.Calls, call)
		}
	}
	// Parents may be declared in a later file, as with Go methods.
	for i := range snap.Symbols {
		sym := &snap.Symbols[i]
		if sym.ParentQualifiedName == "" {
			continue
		}
		id, ok := enclosingDeclaration(declared[fileScoped(sym.FileID, sym.ParentQualifiedName)], sym.StartLine)
		if !ok {
			id, ok = types[sym.Language+"\x00"+sym.ParentQualifiedName]
		}
		if ok {
			sym.ParentSymbolID = &id
		} else {
			sym.ParentQualifiedName = ""
		}
	}
	return snap
}

func fileScoped(fileID int64, qn string) string { return strconv.FormatInt(fileID, 10) + "\x00" + qn }

// symbolKey identifies a declaration across revisions. It changes when the
// declaration is renamed or moved to another file.
func symbolKey(s domain.Symbol) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		s.Language, s.File, string(s.Kind), s.QualifiedName, strconv.Itoa(s.Ordinal),
	}, "\x00")))
	return "sym_" + hex.EncodeToString(sum[:12])
}

// clean makes text storable: PostgreSQL accepts neither invalid UTF-8 nor NUL.
func clean(fields ...*string) {
	for _, f := range fields {
		*f = strings.ReplaceAll(strings.ToValidUTF8(*f, "\uFFFD"), "\x00", "\uFFFD")
	}
}

func cleanResult(res *domain.ParseResult) {
	for i := range res.Symbols {
		s := &res.Symbols[i]
		clean(&s.Name, &s.QualifiedName, &s.ParentQualifiedName, &s.Signature, &s.Doc, &s.Returns, &s.Ref)
		for _, list := range [][]string{s.Bases, s.Implements, s.AssignedAttributes, s.Params} {
			for j := range list {
				clean(&list[j])
			}
		}
	}
	for i := range res.Imports {
		clean(&res.Imports[i].RawPath, &res.Imports[i].ImportedName, &res.Imports[i].Alias)
	}
	for i := range res.Calls {
		clean(&res.Calls[i].Callee, &res.Calls[i].Hint, &res.Calls[i].EnclosingQN)
		for j := range res.Calls[i].Args {
			clean(&res.Calls[i].Args[j])
		}
	}
	for i := range res.Exports {
		clean(&res.Exports[i].Name, &res.Exports[i].Ref)
	}
	for i := range res.Values {
		clean(&res.Values[i].Name, &res.Values[i].Type)
	}
}

type declaration struct {
	id         int64
	start, end int
}

// enclosingDeclaration picks the declaration whose lines contain line. The
// innermost match wins; the first declaration is used when none contains it,
// as happens for Go methods, which sit outside their receiver type.
func enclosingDeclaration(candidates []declaration, line int) (int64, bool) {
	if len(candidates) == 0 {
		return 0, false
	}
	best := candidates[0]
	found := false
	for _, c := range candidates {
		if line < c.start || line > c.end {
			continue
		}
		if !found || c.end-c.start < best.end-best.start {
			best, found = c, true
		}
	}
	return best.id, true
}
