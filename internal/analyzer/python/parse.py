import ast
import json
import sys


def module_name(rel_path):
    p = rel_path[:-3] if rel_path.endswith(".py") else rel_path
    parts = [part for part in p.replace("\\", "/").split("/") if part]
    if parts and parts[-1] == "__init__":
        parts = parts[:-1]
    return ".".join(parts) if parts else "__init__"


def clip(text, limit=500):
    if not text:
        return ""
    text = " ".join(str(text).split())
    return text[:limit]


def signature(node):
    name = node.name
    try:
        args = ast.unparse(node.args)
    except Exception:
        args = ""
    ret = ""
    if getattr(node, "returns", None) is not None:
        try:
            ret = " -> " + ast.unparse(node.returns)
        except Exception:
            ret = ""
    if isinstance(node, ast.AsyncFunctionDef):
        return f"async def {name}({args}){ret}"
    return f"def {name}({args}){ret}"


def class_signature(node):
    bases = []
    try:
        bases = [ast.unparse(base) for base in node.bases]
    except Exception:
        pass
    suffix = f"({', '.join(bases)})" if bases else ""
    return f"class {node.name}{suffix}"


def dotted(expr):
    if isinstance(expr, ast.Name):
        return expr.id
    if isinstance(expr, ast.Attribute):
        base = dotted(expr.value)
        if base:
            return base + "." + expr.attr
    return None


STDLIB = getattr(sys, "stdlib_module_names", frozenset())
FUNCTIONS = (ast.FunctionDef, ast.AsyncFunctionDef)
COMPREHENSIONS = (ast.ListComp, ast.SetComp, ast.DictComp, ast.GeneratorExp)


class Scope:
    """Names bound in one lexical scope.

    bindings maps a name to every (kind, payload) that binds it. A name with
    more than one binding is never treated as known.
    """

    def __init__(self, kind, qn="", owner="", first_param=""):
        self.kind = kind
        self.qn = qn
        self.owner = owner  # Class qualified name, for method scopes.
        self.first_param = first_param
        self.bindings = {}

    def bind(self, name, kind, payload=None):
        self.bindings.setdefault(name, []).append((kind, payload))


def import_ref(raw, name):
    top = raw.split(".")[0]
    flavor = "stdlib" if top and top in STDLIB else "import"
    return f"{flavor}|{raw}|{name}"


def bind_import(scope, node):
    if isinstance(node, ast.Import):
        for alias in node.names:
            if alias.asname:
                scope.bind(alias.asname, "import", import_ref(alias.name, ""))
            else:
                top = alias.name.split(".")[0]
                entry = ("import", import_ref(top, ""))
                # "import a.b" and "import a.c" both bind the same package a.
                if entry not in scope.bindings.get(top, []):
                    scope.bind(top, *entry)
        return
    raw = "." * (node.level or 0) + (node.module or "")
    for alias in node.names:
        if alias.name != "*":
            scope.bind(alias.asname or alias.name, "import", import_ref(raw, alias.name))


def bind_target(scope, target, value=None):
    if isinstance(target, ast.Name):
        scope.bind(target.id, "assign", value)
    elif isinstance(target, (ast.Tuple, ast.List)):
        for item in target.elts:
            bind_target(scope, item)
    elif isinstance(target, ast.Starred):
        bind_target(scope, target.value)


def collect_bindings(scope, nodes, prefix):
    """Record names bound by nodes without entering nested scopes."""
    declared_elsewhere = set()
    stack = list(reversed(nodes))
    while stack:
        node = stack.pop()
        if isinstance(node, FUNCTIONS):
            scope.bind(node.name, "def", prefix + node.name)
            continue
        if isinstance(node, ast.ClassDef):
            scope.bind(node.name, "def", prefix + node.name)
            continue
        if isinstance(node, ast.Lambda):
            continue
        if isinstance(node, (ast.Global, ast.Nonlocal)):
            declared_elsewhere.update(node.names)
            continue
        if isinstance(node, (ast.Import, ast.ImportFrom)):
            bind_import(scope, node)
            continue
        if isinstance(node, ast.Assign):
            for target in node.targets:
                bind_target(scope, target, node.value)
        elif isinstance(node, (ast.AnnAssign, ast.NamedExpr)):
            bind_target(scope, node.target, node.value)
        elif isinstance(node, ast.AugAssign):
            bind_target(scope, node.target)
        elif isinstance(node, (ast.For, ast.AsyncFor)):
            bind_target(scope, node.target)
        elif isinstance(node, (ast.With, ast.AsyncWith)):
            for item in node.items:
                if item.optional_vars is not None:
                    bind_target(scope, item.optional_vars)
        elif isinstance(node, ast.Delete):
            for target in node.targets:
                bind_target(scope, target)
        elif isinstance(node, ast.ExceptHandler) and node.name:
            scope.bind(node.name, "assign")
        elif type(node).__name__ in ("MatchAs", "MatchStar") and node.name:
            scope.bind(node.name, "assign")
        elif type(node).__name__ == "MatchMapping" and node.rest:
            scope.bind(node.rest, "assign")
        if isinstance(node, COMPREHENSIONS):
            # Comprehension targets are local to it; assignment expressions leak.
            stack.extend(n for n in ast.walk(node) if isinstance(n, ast.NamedExpr))
            continue
        stack.extend(reversed(list(ast.iter_child_nodes(node))))
    for name in declared_elsewhere:
        scope.bindings.pop(name, None)
    return declared_elsewhere


def all_args(args):
    out = list(getattr(args, "posonlyargs", [])) + list(args.args) + list(args.kwonlyargs)
    out.extend(a for a in (args.vararg, args.kwarg) if a is not None)
    return out


def assigned_attributes(node):
    """Attributes a class replaces at runtime, which can hide its methods."""
    names = set()
    for item in ast.walk(node):
        if isinstance(item, ast.Attribute) and isinstance(item.ctx, (ast.Store, ast.Del)):
            if isinstance(item.value, ast.Name) and item.value.id in ("self", "cls"):
                names.add(item.attr)
    for stmt in node.body:
        targets = stmt.targets if isinstance(stmt, ast.Assign) else [getattr(stmt, "target", None)]
        names.update(t.id for t in targets if isinstance(t, ast.Name))
    return sorted(names)


def is_static(node):
    return any(isinstance(d, ast.Name) and d.id == "staticmethod" for d in node.decorator_list)


class Visitor(ast.NodeVisitor):
    def __init__(self, mod, tree):
        self.mod = mod
        self.scope = []  # Qualified names of enclosing symbols.
        self.symbols = []
        self.imports = []
        self.calls = []
        module = Scope("module")
        collect_bindings(module, tree.body, mod + ".")
        # A function that declares "global x" may rebind the module name.
        for node in ast.walk(tree):
            if isinstance(node, ast.Global):
                for name in node.names:
                    module.bind(name, "assign")
        self.env = [module]

    def add_symbol(self, node, kind, name, qn, parent, signature_text, doc, **extra):
        self.symbols.append({
            "kind": kind,
            "name": name,
            "qualified_name": qn,
            "parent_qualified_name": parent,
            "start_line": getattr(node, "lineno", 1),
            "end_line": getattr(node, "end_lineno", getattr(node, "lineno", 1)),
            "signature": clip(signature_text),
            "doc": clip(doc),
            "rebound": len(self.env[-1].bindings.get(name, [])) > 1,
            **extra,
        })

    def visit_Import(self, node):
        for alias in node.names:
            self.imports.append({
                "raw_path": alias.name,
                "imported_name": "",
                "alias": alias.asname or "",
                "line": getattr(node, "lineno", 1),
            })

    def visit_ImportFrom(self, node):
        raw = "." * (node.level or 0) + (node.module or "")
        for alias in node.names:
            self.imports.append({
                "raw_path": raw,
                "imported_name": alias.name,
                "alias": alias.asname or alias.name,
                "line": getattr(node, "lineno", 1),
            })

    def visit_decorators(self, node):
        for decorator in node.decorator_list:
            if not isinstance(decorator, ast.Call):
                self.record_call(decorator, decorator)  # Applying it is a call.
            self.visit(decorator)

    def visit_FunctionDef(self, node):
        self.visit_decorators(node)
        for default in list(node.args.defaults) + [d for d in node.args.kw_defaults if d is not None]:
            self.visit(default)

        parent = self.scope[-1] if self.scope else ""
        in_class = self.env[-1].kind == "class"
        qn = (parent or self.mod) + "." + node.name
        kind = "method" if in_class else "function"
        self.add_symbol(node, kind, node.name, qn, parent, signature(node), ast.get_docstring(node) or "")

        positional = list(getattr(node.args, "posonlyargs", [])) + list(node.args.args)
        bound = in_class and positional and not is_static(node)
        env = Scope("function", qn, parent if in_class else "", positional[0].arg if bound else "")
        for arg in all_args(node.args):
            env.bind(arg.arg, "param")
        rebound = collect_bindings(env, node.body, qn + ".")
        for name in rebound:
            for outer in reversed(self.env[1:]):
                if outer.kind == "function" and name in outer.bindings:
                    outer.bind(name, "assign")
                    break
        self.walk_scope(env, qn, node.body)

    visit_AsyncFunctionDef = visit_FunctionDef

    def visit_ClassDef(self, node):
        self.visit_decorators(node)
        for item in list(node.bases) + [k.value for k in node.keywords]:
            self.visit(item)
        parent = self.scope[-1] if self.scope else ""
        qn = (parent or self.mod) + "." + node.name
        self.add_symbol(node, "class", node.name, qn, parent, class_signature(node),
                        ast.get_docstring(node) or "",
                        bases=[self.reference(base) or "?" for base in node.bases
                               if not (isinstance(base, ast.Name) and base.id == "object")],
                        assigned_attributes=assigned_attributes(node))
        env = Scope("class", qn)
        collect_bindings(env, node.body, qn + ".")
        self.walk_scope(env, qn, node.body)

    def walk_scope(self, env, qn, body):
        self.scope.append(qn)
        self.env.append(env)
        for stmt in body:
            self.visit(stmt)
        self.env.pop()
        self.scope.pop()

    def visit_Lambda(self, node):
        env = Scope("function")
        for arg in all_args(node.args):
            env.bind(arg.arg, "param")
        self.env.append(env)
        self.generic_visit(node)
        self.env.pop()

    def visit_comprehension_scope(self, node):
        env = Scope("function")
        for generator in node.generators:
            bind_target(env, generator.target)
        self.env.append(env)
        self.generic_visit(node)
        self.env.pop()

    visit_ListComp = visit_SetComp = visit_DictComp = visit_GeneratorExp = visit_comprehension_scope

    def lookup(self, name):
        for depth, env in enumerate(reversed(self.env)):
            if env.kind == "class" and depth > 0:
                continue  # Class names are not visible inside its functions.
            if name in env.bindings:
                return env, env.bindings[name]
        return None, []

    def reference(self, expr):
        """Name what expr refers to: "local|qn|rest" or "import|raw|name|rest"."""
        path = dotted(expr)
        if not path:
            return ""
        root, _, rest = path.partition(".")
        _, entries = self.lookup(root)
        if len(entries) != 1:
            return ""
        kind, payload = entries[0]
        if kind == "def":
            return f"local|{payload}|{rest}"
        if kind == "import":
            return f"{payload}|{rest}"
        return ""

    def classify(self, func):
        """Return (callee text, binding, hint) for a called expression."""
        if isinstance(func, ast.Name):
            _, entries = self.lookup(func.id)
            if not entries:
                return func.id, "unbound", ""
            if len(entries) > 1:
                return func.id, "ambiguous", ""
            ref = self.reference(func)
            return func.id, ("direct" if ref else "function_value"), ref
        if not isinstance(func, ast.Attribute):
            return "<expr>", "function_value", ""

        receiver = func.value
        path = dotted(func)
        if path is None:
            if isinstance(receiver, ast.Call):
                inner = receiver.func
                if (isinstance(inner, ast.Name) and inner.id == "super" and not receiver.args
                        and not self.lookup("super")[1]):
                    for env in reversed(self.env):
                        if env.owner:
                            return "super()." + func.attr, "super", env.owner
                ref = self.reference(inner)
                if ref:
                    return "<expr>." + func.attr, "instance", ref
            return "<expr>." + func.attr, "value", ""

        env, entries = self.lookup(path.split(".")[0])
        if not entries:
            return path, "unbound", ""
        if len(entries) > 1:
            return path, "ambiguous", ""
        ref = self.reference(func)
        if ref:
            return path, "direct", ref
        kind, payload = entries[0]
        if isinstance(receiver, ast.Name):
            if kind == "param" and receiver.id == env.first_param:
                return path, "self", env.owner
            if kind == "assign" and isinstance(payload, ast.Call):
                ref = self.reference(payload.func)
                if ref:
                    return path, "instance", ref
        return path, "value", ""

    def record_call(self, node, func):
        callee, binding, hint = self.classify(func)
        self.calls.append({
            "enclosing_qn": self.scope[-1] if self.scope else "",
            "callee": callee,
            "local": isinstance(func, ast.Name),
            "line": getattr(node, "lineno", 1),
            "col": getattr(node, "col_offset", 0) + 1,
            "hint": hint,
            "binding": binding,
        })

    def visit_Call(self, node):
        self.record_call(node, node.func)
        self.generic_visit(node)


def main():
    payload = json.load(sys.stdin)
    rel_path = payload.get("path") or ""
    content = payload.get("content") or ""
    mod = module_name(rel_path)
    try:
        tree = ast.parse(content, filename=rel_path)
        visitor = Visitor(mod, tree)
        visitor.visit(tree)
    except SyntaxError as exc:
        json.dump({"error": f"syntax error at line {exc.lineno}: {exc.msg}"}, sys.stdout)
        return
    except Exception as exc:
        json.dump({"error": f"parse failed: {exc}"}, sys.stdout)
        return
    json.dump({
        "symbols": visitor.symbols,
        "imports": visitor.imports,
        "calls": visitor.calls,
    }, sys.stdout)


if __name__ == "__main__":
    main()
