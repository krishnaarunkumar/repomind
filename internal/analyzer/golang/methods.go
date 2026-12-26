package golang

import (
	"go/types"
	"sort"
	"strconv"
	"strings"

	"repomind/internal/domain"
)

// unknownType stands for a type that could not be determined.
const unknownType = "?"

// methodSets describes which methods the types of a file have, so that the
// resolver can find the types that satisfy an interface. The files of the two
// may not know each other, so the signatures are written out in full.
//
// The name is "type <name>" or "interface <name>", with a "?" at the end when
// something embedded is unknown. Each line of Type is one method.
func (c *checkedPackage) methodSets(own string, declared []*types.TypeName) []domain.Value {
	var out []domain.Value
	for _, name := range declared {
		named, ok := types.Unalias(name.Type()).(*types.Named)
		if !ok || name.IsAlias() || named.TypeParams().Len() > 0 {
			continue
		}
		kind := "type "
		var lines []string
		partial := false
		if i, ok := named.Underlying().(*types.Interface); ok {
			if !i.IsMethodSet() {
				continue // A constraint, which no value can have as its type.
			}
			kind = "interface "
			for n := range i.NumMethods() {
				lines = append(lines, c.method(i.Method(n)))
			}
			for n := range i.NumEmbeddeds() {
				partial = partial || !valid(i.EmbeddedType(n))
			}
		} else {
			set := types.NewMethodSet(types.NewPointer(named))
			for n := range set.Len() {
				if fn, ok := set.At(n).Obj().(*types.Func); ok {
					lines = append(lines, c.method(fn))
				}
			}
			partial = embedsUnknown(named, len(lines)+10)
		}
		if len(lines) == 0 {
			continue
		}
		sort.Strings(lines)
		mark := ""
		if partial {
			mark = unknownType
		}
		out = append(out, domain.Value{Name: kind + own + "." + name.Name() + mark, Type: strings.Join(lines, "\n")})
	}
	return out
}

func valid(t types.Type) bool { return types.Unalias(t) != types.Typ[types.Invalid] }

// embedsUnknown reports whether a struct embeds a type that could not be
// determined within depth levels. Such a type may have any method.
func embedsUnknown(t types.Type, depth int) bool {
	if depth <= 0 {
		return false
	}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	if !valid(t) {
		return true
	}
	s, ok := t.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	for f := range s.Fields() {
		if f.Embedded() && embedsUnknown(f.Type(), depth-1) {
			return true
		}
	}
	return false
}

func (c *checkedPackage) method(fn *types.Func) string {
	name := fn.Name()
	if !fn.Exported() && fn.Pkg() != nil {
		name = fn.Pkg().Path() + "." + name // Only the same package can satisfy it.
	}
	return name + " " + typeKey(fn.Type())
}

// typeKey writes a type so that equal text means an identical type.
func typeKey(t types.Type) string {
	switch t := types.Unalias(t).(type) {
	case *types.Basic:
		if t.Kind() == types.Invalid {
			return unknownType
		}
		return types.Typ[t.Kind()].Name() // byte is uint8, rune is int32.
	case *types.Named:
		name := t.Obj().Name()
		if t.Obj().Pkg() != nil {
			name = t.Obj().Pkg().Path() + "." + name
			if t.Obj().Parent() != t.Obj().Pkg().Scope() {
				name += "@" + strconv.Itoa(int(t.Obj().Pos())) // Declared in a function.
			}
		}
		if t.TypeArgs().Len() == 0 {
			return name
		}
		args := make([]string, 0, t.TypeArgs().Len())
		for a := range t.TypeArgs().Types() {
			args = append(args, typeKey(a))
		}
		return name + "[" + strings.Join(args, ",") + "]"
	case *types.Pointer:
		return "*" + typeKey(t.Elem())
	case *types.Slice:
		return "[]" + typeKey(t.Elem())
	case *types.Array:
		return "[" + strconv.FormatInt(t.Len(), 10) + "]" + typeKey(t.Elem())
	case *types.Map:
		return "map[" + typeKey(t.Key()) + "]" + typeKey(t.Elem())
	case *types.Chan:
		return "chan" + strconv.Itoa(int(t.Dir())) + " " + typeKey(t.Elem())
	case *types.Signature:
		variadic := ""
		if t.Variadic() {
			variadic = "..."
		}
		return "func(" + tupleKey(t.Params()) + variadic + ")(" + tupleKey(t.Results()) + ")"
	case *types.Struct:
		var fields []string
		for i := range t.NumFields() {
			f := t.Field(i)
			fields = append(fields, f.Name()+" "+strconv.FormatBool(f.Embedded())+" "+typeKey(f.Type())+" "+strconv.Quote(t.Tag(i)))
		}
		return "struct{" + strings.Join(fields, ";") + "}"
	case *types.Interface:
		var parts []string
		for m := range t.Methods() {
			parts = append(parts, m.Name()+typeKey(m.Type()))
		}
		sort.Strings(parts)
		if t.IsMethodSet() {
			return "interface{" + strings.Join(parts, ";") + "}"
		}
	}
	return unknownType
}

func tupleKey(t *types.Tuple) string {
	parts := make([]string, 0, t.Len())
	for v := range t.Variables() {
		parts = append(parts, typeKey(v.Type()))
	}
	return strings.Join(parts, ",")
}
