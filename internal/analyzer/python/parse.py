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


class Visitor(ast.NodeVisitor):
    def __init__(self, mod):
        self.mod = mod
        self.scope = []
        self.symbols = []
        self.imports = []
        self.calls = []

    def add_symbol(self, node, kind, name, qn, parent, signature_text, doc):
        self.symbols.append({
            "kind": kind,
            "name": name,
            "qualified_name": qn,
            "parent_qualified_name": parent,
            "start_line": getattr(node, "lineno", 1),
            "end_line": getattr(node, "end_lineno", getattr(node, "lineno", 1)),
            "signature": clip(signature_text),
            "doc": clip(doc),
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

    def visit_FunctionDef(self, node):
        self.handle_function(node, "function")

    def visit_AsyncFunctionDef(self, node):
        self.handle_function(node, "async function")

    def handle_function(self, node, _flavor):
        parent = self.scope[-1] if self.scope else ""
        kind = "method" if parent and self.is_class_scope() else "function"
        qn = (parent + "." if parent else self.mod + ".") + node.name
        if not parent:
            qn = self.mod + "." + node.name
        doc = ast.get_docstring(node) or ""
        self.add_symbol(node, kind, node.name, qn, parent, signature(node), doc)
        self.scope.append(qn)
        for stmt in node.body:
            self.visit(stmt)
        self.scope.pop()
        # Decorators and defaults are evaluated in the enclosing scope, but their
        # call expressions rarely belong to this function body.

    def is_class_scope(self):
        if not self.scope:
            return False
        return any(s["kind"] == "class" and s["qualified_name"] == self.scope[-1] for s in self.symbols)

    def visit_ClassDef(self, node):
        parent = self.scope[-1] if self.scope else ""
        qn = (parent + "." if parent else self.mod + ".") + node.name
        if not parent:
            qn = self.mod + "." + node.name
        doc = ast.get_docstring(node) or ""
        self.add_symbol(node, "class", node.name, qn, parent, class_signature(node), doc)
        self.scope.append(qn)
        for stmt in node.body:
            self.visit(stmt)
        self.scope.pop()

    def visit_Call(self, node):
        if self.scope:
            callee = dotted(node.func)
            if callee:
                self.calls.append({
                    "enclosing_qn": self.scope[-1],
                    "callee": callee,
                    "local": isinstance(node.func, ast.Name),
                    "line": getattr(node, "lineno", 1),
                    "col": getattr(node, "col_offset", 0) + 1,
                    "hint": "",
                })
        self.generic_visit(node)


def main():
    payload = json.load(sys.stdin)
    rel_path = payload.get("path") or ""
    content = payload.get("content") or ""
    mod = module_name(rel_path)
    visitor = Visitor(mod)
    try:
        tree = ast.parse(content, filename=rel_path)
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
