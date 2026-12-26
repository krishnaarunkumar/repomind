"""Reads C and C++ files with Clang for RepoMind. Nothing is compiled or run.

Each request line is {"path", "language", "content", "headers", "include_dirs"}
and gets one line of JSON back. Headers of the repository come with the request.
Standard headers are replaced by std.h, and types that are still unknown get a
stand-in, so that one missing type does not hide the code around it.

Clang names every declaration with an identifier that is the same in each file,
the USR. A call names its target as usr|path|line, where path and line are only
set when the definition was in view.
"""
import ctypes
import json
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, "lib"))
from clang import cindex  # noqa: E402
from clang.cindex import CursorKind as K, TypeKind as T  # noqa: E402

cindex.Config.set_library_file(os.path.join(HERE, "lib", "libclang.so"))
lib = cindex.conf.lib
_cursors = ctypes.POINTER(cindex.Cursor)
lib.clang_getOverriddenCursors.argtypes = [cindex.Cursor, ctypes.POINTER(_cursors), ctypes.POINTER(ctypes.c_uint)]
lib.clang_getOverriddenCursors.restype = None
lib.clang_disposeOverriddenCursors.argtypes = [_cursors]


class _Ranges(ctypes.Structure):
    _fields_ = [("count", ctypes.c_uint), ("ranges", ctypes.POINTER(cindex.SourceRange))]


lib.clang_getSkippedRanges.argtypes = None
lib.clang_getSkippedRanges.restype = ctypes.POINTER(_Ranges)
lib.clang_disposeSourceRangeList.argtypes = [ctypes.POINTER(_Ranges)]

ROOT = "/r/"
with open(os.path.join(HERE, "std.h"), encoding="utf-8") as f:
    STD = f.read()

FUNCTIONS = {K.FUNCTION_DECL, K.CXX_METHOD, K.CONSTRUCTOR, K.DESTRUCTOR, K.CONVERSION_FUNCTION, K.FUNCTION_TEMPLATE}
MEMBERS = {K.CXX_METHOD, K.CONSTRUCTOR, K.DESTRUCTOR, K.CONVERSION_FUNCTION}
CLASSES = {
    K.CLASS_DECL: "class", K.STRUCT_DECL: "struct", K.UNION_DECL: "struct", K.CLASS_TEMPLATE: "class",
    K.CLASS_TEMPLATE_PARTIAL_SPECIALIZATION: "class", K.ENUM_DECL: "enum",
}
VALUES = {K.VAR_DECL, K.PARM_DECL, K.FIELD_DECL, K.TEMPLATE_NON_TYPE_PARAMETER}
KEYWORDS = set("""if for while switch return sizeof alignof alignas decltype typeid catch new delete throw defined noexcept static_assert
_Static_assert _Alignof _Alignas _Generic __attribute__ __declspec __typeof__ typeof asm __asm__ __asm explicit operator co_await co_return co_yield requires
void int char long short unsigned signed float double bool auto const_cast static_cast dynamic_cast reinterpret_cast and or not constexpr const else do case
template typename class struct enum union using namespace public private protected""".split())
UNKNOWN = [
    re.compile(r"unknown type name '([A-Za-z_]\w*)'"),
    re.compile(r"no (?:type|template) named '([A-Za-z_]\w*)' in namespace '([\w:]+)'"),
    re.compile(r"no template named '([A-Za-z_]\w*)'$"),
    re.compile(r"use of undeclared identifier '([A-Za-z_]\w*)'"),
]


NUMBER = re.compile(r"_*(u|s|i|uint|sint|int|le|be|byte|word|dword|qword|bool|boolean|ulong|uchar|ushort|size|ssize)_?\d*(_t|_fast\d*_t)?$", re.I)


def stand_in(name, namespace, template, cpp):
    if NUMBER.match(name) and not template and not namespace:
        return f"typedef unsigned long {name};"
    if not cpp:
        return f"typedef struct {{ int rm_unknown; }} {name};"
    if template:
        body = f"template <class...> struct {name} {{ {name}(); template <class A, class... B> {name}(A &&, B &&...); }};"
    else:
        body = f"struct {name} {{ {name}(); template <class A, class... B> {name}(A &&, B &&...); }};"
    return f"namespace {namespace} {{ {body} }}" if namespace else body


def plain_includes(path, text, known):
    """Writes out #include "../x.h". Clang does not simplify the path, so it would not find a file that we only
    hold in memory. Only include lines change, and no line is added."""
    def full(m):
        target = os.path.normpath(os.path.join(os.path.dirname(path), m.group(2)))
        return f'{m.group(1)}"{ROOT}{target}"' if target in known else m.group(0)
    return re.sub(r'^([ \t]*#[ \t]*include[ \t]*)"([^"\n]*\.\./[^"\n]*)"', full, text, flags=re.M)


class Reader:
    def __init__(self, request):
        self.path = request["path"]
        self.main = ROOT + self.path
        self.cpp = request["language"] == "cpp"
        self.original = request["content"]
        self.headers = request.get("headers") or {}
        known = set(self.headers)
        self.text = plain_includes(self.path, self.original, known)
        self.headers = {p: plain_includes(p, c, known) for p, c in self.headers.items()}
        self.data = self.text.encode("utf-8", "replace")
        self.dirs = request.get("include_dirs") or []
        self.symbols, self.imports, self.calls = [], [], []
        self.names = {}  # Qualified names of declared symbols by USR.
        self.known = set()  # Positions of names that are not left to report.
        self.functions = []  # Lines and names of functions.
        self.standins = {}
        self.declared = {}  # Functions by name, for C.
        self.variables = set()
        # A name that some #if also turns into a macro may not be the function.
        self.macros = set(re.findall(r"^[ \t]*#[ \t]*define[ \t]+(\w+)", "\n".join([self.text, *self.headers.values()]), re.M))

    def parse(self):
        args = ["-x", "c++" if self.cpp else "c", "-std=gnu++20" if self.cpp else "-std=gnu17", "-nostdinc", "-nobuiltininc",
                "-ferror-limit=1000", "-ftemplate-depth=256", "-w", "-Wno-error", "-Wno-implicit-function-declaration", "-Wno-int-conversion",
                "-Wno-incompatible-pointer-types", "-Wno-implicit-int", "-Wno-c++11-narrowing", "-fno-spell-checking", "-fparse-all-comments", "-include", "/rm/std.h", "-include", "/rm/unknown.h"]
        args += ["-I" + ROOT + d for d in self.dirs]
        files = [(self.main, self.text), ("/rm/std.h", STD)] + [(ROOT + p, c) for p, c in self.headers.items()]
        options = 0x01 | 0x200 | 0x08  # Macros, going on after a missing header, unfinished code.
        index = cindex.Index.create()
        best = None
        for _ in range(4):
            unknown = "\n".join(self.standins.values())
            unit = index.parse(self.main, args, files + [("/rm/unknown.h", unknown)], options)
            # What a stand-in lacks is not an error that a further one can solve.
            errors = [d for d in unit.diagnostics if d.severity >= 3 and any(u.search(d.spelling) for u in UNKNOWN)]
            if best is not None and len(errors) > best[1]:
                break
            best = (unit, len(errors))
            if not self.learn(errors):
                break
        return best[0]

    def learn(self, errors):
        """Adds stand-ins for types that the errors complain about."""
        before = len(self.standins)
        for d in errors:
            text = d.spelling
            m = UNKNOWN[0].search(text)
            name, namespace, template = (m.group(1), "", False) if m else ("", "", False)
            if not m and (m := UNKNOWN[1].search(text)):
                name, namespace, template = m.group(1), m.group(2), "no template" in text
            elif not m and (m := UNKNOWN[2].search(text)):
                name, template = m.group(1), True
            elif not m and self.cpp and (m := UNKNOWN[3].search(text)):
                # Only what is used like a type: Name<, Name::, Name x, Name& and Name*.
                name = m.group(1)
                after = self.after(d.location, name)
                if after.startswith("::"):
                    inner = re.match(r"::\s*(\w+)\s*(<?)", after)
                    if inner and re.match(r"[a-z]", name):
                        namespace, name, template = name, inner.group(1), bool(inner.group(2))
                elif re.match(r"<[\w:*&, <>]*>\s*[\w&*(>{]", after):
                    template = True
                elif not re.match(r"[*&]*\s*[A-Za-z_]\w*\s*[;=({,)]", after):
                    continue
            if not name or name in KEYWORDS or namespace.startswith("std"):
                continue
            key = (namespace, name)
            if key not in self.standins and len(self.standins) < 400:
                self.standins[key] = stand_in(name, namespace, template, self.cpp)
        return len(self.standins) > before

    def after(self, location, name):
        if location.file is None:
            return ""
        path = location.file.name
        data = self.data if path == self.main else self.headers.get(path[len(ROOT):], "").encode("utf-8", "replace")
        return data[location.offset + len(name):location.offset + len(name) + 80].decode("utf-8", "replace").lstrip()

    # --- Positions and names -------------------------------------------------

    def local(self, cursor):
        f = cursor.location.file
        return f is not None and f.name == self.main

    def slice(self, extent):
        if extent.start.file is None or extent.start.file.name != self.main:
            return ""
        return self.data[extent.start.offset:extent.end.offset].decode("utf-8", "replace")

    def qualified(self, cursor):
        parts = []
        while cursor is not None and cursor.kind != K.TRANSLATION_UNIT:
            if cursor.kind in FUNCTIONS or cursor.kind in CLASSES or cursor.kind == K.NAMESPACE:
                name = self.name(cursor)
                if name:
                    parts.append(name)
            cursor = cursor.semantic_parent
        return "::".join(reversed(parts))

    @staticmethod
    def name(cursor):
        name = cursor.spelling
        if cursor.kind in CLASSES and (cursor.is_anonymous() or "(" in name):
            return ""
        if cursor.kind in FUNCTIONS and not name.startswith("operator"):
            name = name.split("<")[0]  # Constructors of templates carry the parameters.
        return name

    @staticmethod
    def pattern(cursor):
        """The template that an instantiated function or class comes from."""
        for _ in range(4):
            general = lib.clang_getSpecializedCursorTemplate(cursor)
            if general is None or general.kind.is_invalid():
                break
            cursor = general
        return cursor

    def reference(self, cursor):
        cursor = self.pattern(cursor)
        definition = cursor.get_definition()
        where = "|"
        if definition is not None and definition.location.file is not None and definition.location.file.name.startswith(ROOT):
            where = f"{definition.location.file.name[len(ROOT):]}|{definition.extent.start.line}"
        return f"{cursor.get_usr()}|{where}"

    # --- Declarations ----------------------------------------------------------

    def declare(self, cursor, kind):
        name = self.name(cursor)
        if not name:
            return None
        parent = cursor.semantic_parent
        owner = self.qualified(parent) if parent is not None and (parent.kind in CLASSES or parent.kind in FUNCTIONS) else ""
        text = self.slice(cursor.extent)
        body = text.find("{")
        signature = text if body < 0 else text[:body]
        if kind in ("function", "method"):
            signature = re.split(r"\)\s*(?:noexcept\s*)?:(?!:)", signature)[0] + (")" if re.search(r"\)\s*(?:noexcept\s*)?:(?!:)", signature) else "")
        symbol = {
            "kind": kind, "name": name, "qualified_name": self.qualified(cursor), "parent_qualified_name": owner,
            "start_line": cursor.extent.start.line, "end_line": cursor.extent.end.line,
            "signature": re.sub(r"\s+", " ", signature).strip().rstrip(";")[:300], "doc": self.doc(cursor), "ref": cursor.get_usr(),
        }
        if cursor.kind in CLASSES:
            symbol["bases"] = [self.pattern(b.type.get_declaration()).get_usr() for b in cursor.get_children() if b.kind == K.CXX_BASE_SPECIFIER]
        elif cursor.kind in MEMBERS:
            symbol["bases"] = self.overridden(cursor)
            symbol["static"] = cursor.is_static_method()
            symbol["abstract"] = cursor.is_pure_virtual_method()
        self.symbols.append(symbol)
        self.names[symbol["qualified_name"]] = True
        return symbol["qualified_name"]

    @staticmethod
    def overridden(cursor):
        out, count = _cursors(), ctypes.c_uint()
        lib.clang_getOverriddenCursors(cursor, ctypes.byref(out), ctypes.byref(count))
        found = []
        for i in range(count.value):
            out[i]._tu = cursor._tu
            found.append(Reader.pattern(out[i]).get_usr())
        if out:
            lib.clang_disposeOverriddenCursors(out)
        return found

    @staticmethod
    def doc(cursor):
        raw = cursor.raw_comment or ""
        lines = [re.sub(r"^\s*(/\*+!?|//+[!<]?|\*+(?!/))?\s?", "", line) for line in raw.splitlines()]
        return re.sub(r"\s*\*+/\s*$", "", "\n".join(lines)).strip()[:2000]

    # --- Calls -------------------------------------------------------------------

    def add(self, location, callee, binding, hint, enclosing):
        self.known.add((location.line, location.column))
        callee = re.sub(r"\s+", "", callee)
        self.calls.append({
            "callee": callee[-200:] or "?", "local": not re.search(r"\.|->|::", callee), "line": location.line, "col": location.column,
            "binding": binding, "hint": hint, "enclosing_qn": enclosing,
        })

    def call(self, cursor, enclosing):
        target = cursor.referenced
        first = next(cursor.get_children(), None)
        if target is not None and target.kind == K.CONSTRUCTOR or target is not None and target.kind == K.FUNCTION_TEMPLATE and target.semantic_parent is not None and target.semantic_parent.kind in CLASSES and self.name(target) == self.name(target.semantic_parent):
            self.construct(cursor, target, enclosing)
            return
        callee = self.callee(first)
        location = callee.location if callee is not None and self.local(callee) else cursor.location
        text = self.slice(first.extent) if first is not None and callee is not None else ""
        name = target.spelling if target is not None else cursor.spelling
        if target is not None and target.kind in FUNCTIONS and target.spelling.startswith("operator"):
            text, location = target.spelling, cursor.location
            owner = target.semantic_parent
            if target.spelling == "operator()" and owner is not None and (not owner.spelling or "(" in owner.spelling):
                self.add(location, "lambda", "function_value", "", enclosing)
                return
        if target is None and callee is not None and (last := re.search(r"(\w+)\s*$", text)):
            # The name comes last. Clang gives the start of the expression.
            end = first.extent.start.offset + len(text[:last.start(1)].encode("utf-8", "replace"))
            location = cindex.SourceLocation.from_offset(cursor.translation_unit, first.extent.start.file, end)
        if not text or len(text) > 400 or "\n" in text and name:
            text = name or text
        if target is None or target.kind not in FUNCTIONS:
            if target is not None and target.kind in VALUES:
                self.add(location, text, "function_value", "", enclosing)
            else:
                self.add(location, text or "?", "value", "", enclosing)
            return
        where = target.location.file
        if where is None or where.name.startswith("/rm/"):
            if where is not None and where.name == "/rm/unknown.h":
                self.add(location, text, "value", "", enclosing)
            elif where is None and not self.cpp:
                self.add(location, text, "unbound", target.get_usr(), enclosing)
            else:
                self.add(location, text, "builtin", "", enclosing)
            return
        if not self.cpp and target.extent.end.offset == 0:
            # C declares an unknown function by calling it.
            self.add(location, text, "unbound", target.get_usr(), enclosing)
            return
        hint = self.reference(target)
        if target.kind == K.CXX_METHOD and target.is_virtual_method() and self.dynamic(callee):
            self.add(location, text, "typed", hint, enclosing)
        elif self.doubtful(cursor, target):
            self.add(location, text, "ambiguous", hint, enclosing)
        else:
            self.add(location, text, "direct", hint, enclosing)

    @staticmethod
    def callee(cursor):
        """The part of a call that names the function."""
        while cursor is not None and cursor.kind in (K.UNEXPOSED_EXPR, K.PAREN_EXPR):
            inner = next(cursor.get_children(), None)
            if inner is None:
                break
            cursor = inner
        return cursor if cursor is not None and cursor.kind in (K.DECL_REF_EXPR, K.MEMBER_REF_EXPR, K.OVERLOADED_DECL_REF, K.UNEXPOSED_EXPR) else None

    def dynamic(self, callee):
        """Whether the object decides which method runs."""
        if callee is None or callee.kind != K.MEMBER_REF_EXPR:
            return True
        parts = list(callee.get_children())
        if any(p.kind in (K.TYPE_REF, K.TEMPLATE_REF, K.NAMESPACE_REF) for p in parts):
            return False  # Base::run() names the class.
        if not parts:
            return True  # An implicit this.
        receiver = parts[0]
        while receiver.kind == K.UNEXPOSED_EXPR and (inner := next(receiver.get_children(), None)) is not None:
            receiver = inner
        kind = receiver.type.get_canonical().kind
        if receiver.kind in (K.DECL_REF_EXPR, K.MEMBER_REF_EXPR) and receiver.referenced is not None:
            kind = receiver.referenced.type.get_canonical().kind
            return kind != T.RECORD
        return True

    def doubtful(self, cursor, target):
        """An overload that was chosen with a stand-in may be the wrong one."""
        if target.spelling in self.macros:
            return True
        if not self.cpp or target.semantic_parent is None:
            return False
        if target.spelling in self.broken:
            return True
        names = {name for _, name in self.standins}
        types = [a.type.get_canonical().spelling for a in cursor.get_arguments() if a is not None]
        types += [a.type.get_canonical().spelling for a in target.get_arguments() if a is not None]
        if not any(set(re.findall(r"\w+", t)) & names for t in types):
            return False
        return self.overloads.get(target.spelling, 0) > 1

    def survey(self, unit):
        """Finds overloaded names, and those with an error in one of them. Clang
        leaves out a function that it cannot understand and takes the next, so
        its choice proves nothing then."""
        errors = {}
        for d in unit.diagnostics:
            if d.severity >= 3 and d.location.file is not None and "file not found" not in d.spelling:
                errors.setdefault(d.location.file.name, set()).add(d.location.line)
        usrs, faulty, inner = {}, set(), {K.NAMESPACE, K.LINKAGE_SPEC, K.UNEXPOSED_DECL} | set(CLASSES)
        todo = [unit.cursor]
        while todo:
            for c in todo.pop().get_children():
                if c.kind in inner:
                    todo.append(c)
                elif c.kind in FUNCTIONS:
                    usrs.setdefault(c.spelling, set()).add(c.get_usr())
                    lines = errors.get(c.location.file.name) if c.location.file is not None else None
                    if lines and any(c.extent.start.line <= n <= c.extent.end.line for n in lines):
                        faulty.add(c.spelling)
        self.overloads = {name: len(found) for name, found in usrs.items()}
        self.broken = {name for name in faulty if self.overloads[name] > 1}

    def construct(self, cursor, target, enclosing):
        owner = target.semantic_parent
        where = target.location.file
        copies = target.kind == K.CONSTRUCTOR and (target.is_copy_constructor() or target.is_move_constructor())
        location = cursor.location
        if owner is None or where is None or not where.name.startswith(ROOT):
            if where is not None and not copies and where.name == "/rm/unknown.h":
                self.add(location, self.name(owner), "value", "", enclosing)
            return
        defaulted = target.extent.start.offset == owner.extent.start.offset or target.location.offset == owner.location.offset
        if copies and defaulted:
            return
        made = "||" if defaulted else self.reference(target)
        # Whether an object is copied or moved depends on the C++ version.
        binding = "ambiguous" if copies or self.doubtful(cursor, target) else "direct"
        self.add(location, self.name(owner), binding, made + "|" + self.reference(owner), enclosing)

    # --- Walk ----------------------------------------------------------------------

    def walk(self, cursor, enclosing):
        for child in cursor.get_children():
            kind = child.kind
            if kind == K.MACRO_INSTANTIATION or kind == K.MACRO_DEFINITION:
                if self.local(child):
                    self.known.add((child.location.line, child.location.column))
                continue
            if cursor.kind == K.TRANSLATION_UNIT:
                if kind == K.FUNCTION_DECL and not self.cpp:
                    self.declared[child.spelling] = child
                if not self.local(child):
                    continue
            if kind in VALUES:
                self.variables.add(child.spelling)
            inner = enclosing
            if (kind.is_declaration() or kind == K.MEMBER_REF) and self.local(child):
                self.known.add((child.location.line, child.location.column))
            if kind in FUNCTIONS and self.local(child):
                if child.is_definition() or kind in MEMBERS and child.is_pure_virtual_method():
                    parent = child.semantic_parent
                    member = parent is not None and parent.kind in CLASSES
                    inner = self.declare(child, "method" if member else "function") or enclosing
                    self.functions.append((child.extent.start.line, child.extent.end.line, inner))
            elif kind in CLASSES and child.is_definition() and self.local(child):
                inner = self.declare(child, CLASSES[kind]) or enclosing
            elif kind == K.CALL_EXPR and self.local(child):
                self.call(child, enclosing)
            elif kind == K.INCLUSION_DIRECTIVE:
                continue
            self.walk(child, inner)

    def includes(self, unit):
        found = {}
        for inclusion in unit.get_includes():
            if inclusion.depth == 1 and inclusion.location.file is not None and inclusion.location.file.name == self.main:
                found[inclusion.location.line] = inclusion.include.name
        for m in re.finditer(r'^[ \t]*#[ \t]*include[ \t]*([<"])([^>"\n]+)[>"]', self.original, re.M):
            line = self.original.count("\n", 0, m.start(2)) + 1
            target = found.get(line, "")
            self.imports.append({"raw_path": m.group(2), "imported_name": target[len(ROOT):] if target.startswith(ROOT) else "", "line": line})

    def leftovers(self, unit):
        """Reports calls that Clang gave up on, so that none is lost."""
        blank = lambda m: re.sub(r"[^\n]", " ", m.group(0))
        code = re.sub(r'//[^\n]*|/\*.*?\*/|"(?:\\.|[^"\\\n])*"|\'(?:\\.|[^\'\\\n])+\'', blank, self.data.decode("latin-1"), flags=re.S)
        code = re.sub(r"^[ \t]*#(?:[^\n\\]|\\.|\\\n)*", blank, code, flags=re.M | re.S)
        lines = code.split("\n")
        ranges = lib.clang_getSkippedRanges(unit, unit.get_file(self.main))
        if ranges:
            for i in range(ranges.contents.count):
                r = ranges.contents.ranges[i]
                for n in range(r.start.line - 1, min(r.end.line, len(lines))):
                    lines[n] = ""
            lib.clang_disposeSourceRangeList(ranges)
        for start, end, name in self.functions:
            for n in range(start - 1, min(end, len(lines))):
                for m in re.finditer(r"((?:\.|->|::)\s*)?\b([A-Za-z_]\w*)\s*\(", lines[n]):
                    at = (n + 1, m.start(2) + 1)
                    if at in self.known or m.group(2) in KEYWORDS:
                        continue
                    self.known.add(at)
                    declared = self.declared.get(m.group(2))
                    if declared is not None and not m.group(1) and m.group(2) not in self.variables:
                        # C has no overloads, so the name is enough.
                        where = declared.location.file
                        ours = where is not None and where.name.startswith(ROOT) and declared.extent.end.offset
                        self.calls.append({"callee": m.group(2), "local": True, "line": at[0], "col": at[1], "binding": ("ambiguous" if m.group(2) in self.macros else "direct") if ours else "unbound", "hint": self.reference(declared), "enclosing_qn": self.enclosing(at[0])})
                        continue
                    self.calls.append({"callee": ("?" + m.group(1).strip() if m.group(1) else "") + m.group(2), "local": not m.group(1), "line": at[0], "col": at[1], "binding": "value" if m.group(1) else "unbound", "hint": "", "enclosing_qn": self.enclosing(at[0])})

    def enclosing(self, line):
        best = None
        for start, end, name in self.functions:
            if start <= line <= end and (best is None or end - start <= best[0]):
                best = (end - start, name)
        return best[1] if best else ""

    def run(self):
        unit = self.parse()
        self.overloads, self.broken = {}, set()
        if self.cpp:
            self.survey(unit)
        self.walk(unit.cursor, "")
        self.includes(unit)
        self.leftovers(unit)
        for call in self.calls:
            if call["enclosing_qn"] not in self.names:
                call["enclosing_qn"] = ""
        return {"symbols": self.symbols, "imports": self.imports, "calls": self.calls}


def main():
    out = os.fdopen(os.dup(1), "w", encoding="utf-8")
    os.dup2(2, 1)
    sys.setrecursionlimit(20000)
    for line in sys.stdin:
        try:
            answer = Reader(json.loads(line)).run()
        except (RecursionError, cindex.TranslationUnitLoadError, ValueError, KeyError) as e:
            answer = {"error": f"{type(e).__name__}: {e}"[:500]}
        out.write(json.dumps(answer) + "\n")
        out.flush()


if __name__ == "__main__":
    main()
