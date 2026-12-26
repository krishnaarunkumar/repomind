//! Reads one Rust file per request line and answers with one line of JSON.
//!
//! The parser is the one of rust-analyzer. It knows no types, so a receiver is
//! described by where it comes from, and the resolver of RepoMind follows that
//! through the repository: `type:Repo|.find|?|:owner` is the field owner of
//! what find returns, without its error, on a value of type Repo.

use std::collections::HashMap;
use std::io::{BufRead, Write};

use ra_ap_syntax::ast::{self, AstNode, HasArgList, HasGenericArgs, HasGenericParams, HasModuleItem, HasName, HasTypeBounds};
use ra_ap_syntax::{Edition, SourceFile, SyntaxKind, SyntaxNode, T, TextSize};
use serde_json::{Value, json};

/// Macros of the standard library and of common crates that evaluate what they
/// are given. What any other macro does with its input is not known.
const PLAIN_MACROS: &[&str] = &[
    "println", "print", "eprintln", "eprint", "format", "write", "writeln", "panic", "assert", "assert_eq", "assert_ne", "debug_assert",
    "debug_assert_eq", "debug_assert_ne", "vec", "dbg", "todo", "unimplemented", "unreachable", "matches", "format_args", "info", "warn", "error",
    "debug", "trace", "bail", "ensure", "anyhow",
];

fn main() {
    let stdin = std::io::stdin();
    let mut out = std::io::stdout().lock();
    for line in stdin.lock().lines() {
        let Ok(line) = line else { return };
        // Deeply nested code needs a lot of stack.
        let answer = std::thread::Builder::new().stack_size(256 << 20).spawn(move || answer(&line)).map(|t| t.join());
        let answer = match answer {
            Ok(Ok(a)) => a,
            _ => json!({"error": "the parser failed on this file"}),
        };
        if writeln!(out, "{answer}").and_then(|_| out.flush()).is_err() {
            return;
        }
    }
}

fn answer(line: &str) -> Value {
    let request: Value = match serde_json::from_str(line) {
        Ok(v) => v,
        Err(e) => return json!({"error": e.to_string()}),
    };
    let text = request["content"].as_str().unwrap_or_default();
    let path = request["path"].as_str().unwrap_or_default();
    let parse = SourceFile::parse(text, Edition::CURRENT);
    let mut reader = Reader::new(path, text);
    if let Some(e) = parse.errors().first() {
        let (line, _) = reader.position(e.range().start());
        return json!({"error": format!("line {line}: {e}")});
    }
    reader.items(parse.tree().items(), &Context::default());
    json!({"symbols": reader.symbols, "imports": reader.imports, "calls": reader.calls, "exports": reader.exports, "values": reader.values})
}

/// Where the code being read is.
#[derive(Clone, Default)]
struct Context {
    /// Inline modules, joined by "::".
    module: String,
    /// The path of the enclosing function or type, from the file.
    owner: String,
    /// What Self stands for.
    this: String,
    /// Type parameters with their bounds.
    generics: HashMap<String, String>,
    /// Names from use lines and items inside a function.
    local: HashMap<String, String>,
}

#[derive(Default)]
struct Scopes(Vec<HashMap<String, String>>);

impl Scopes {
    fn get(&self, name: &str) -> Option<&String> {
        self.0.iter().rev().find_map(|s| s.get(name))
    }
    fn set(&mut self, name: String, from: String) {
        if let Some(s) = self.0.last_mut() {
            s.insert(name, from);
        }
    }
}

struct Reader<'a> {
    text: &'a str,
    prefix: String,
    lines: Vec<usize>,
    /// Added to positions while reading the input of a macro.
    offset: usize,
    doubt: bool,
    symbols: Vec<Value>,
    imports: Vec<Value>,
    calls: Vec<Value>,
    exports: Vec<Value>,
    values: Vec<Value>,
}

fn join(a: &str, b: &str) -> String {
    match (a.is_empty(), b.is_empty()) {
        (true, _) => b.to_string(),
        (_, true) => a.to_string(),
        _ => format!("{a}::{b}"),
    }
}

/// The path that a file has by its name. The resolver finds the real module.
fn prefix(path: &str) -> String {
    let stem = path.strip_suffix(".rs").unwrap_or(path);
    let (krate, rest) = match stem.rfind("/src/") {
        Some(i) => (stem[..i].rsplit('/').next().unwrap_or("crate"), &stem[i + 5..]),
        None => ("crate", stem.strip_prefix("src/").unwrap_or(stem)),
    };
    let mut parts: Vec<&str> = if krate == "crate" && rest.contains('/') && !stem.starts_with("src/") { vec![] } else { vec![krate] };
    parts.extend(rest.split('/').filter(|p| !p.is_empty()));
    if parts.len() > 1 && matches!(parts.last(), Some(&"mod" | &"lib" | &"main")) {
        parts.pop();
    }
    parts.join("::")
}

impl<'a> Reader<'a> {
    fn new(path: &str, text: &'a str) -> Self {
        let lines = std::iter::once(0).chain(text.match_indices('\n').map(|(i, _)| i + 1)).collect();
        Reader { text, prefix: prefix(path), lines, offset: 0, doubt: false, symbols: vec![], imports: vec![], calls: vec![], exports: vec![], values: vec![] }
    }

    fn position(&self, at: TextSize) -> (usize, usize) {
        let at = usize::from(at) + self.offset;
        let line = self.lines.partition_point(|&start| start <= at);
        (line, at - self.lines[line - 1] + 1)
    }

    // --- Types ---------------------------------------------------------------

    /// A type as text, without references and lifetimes, and with Self and
    /// type parameters replaced by what is known about them.
    fn ty(&self, t: &ast::Type, cx: &Context) -> String {
        match t {
            ast::Type::RefType(r) => r.ty().map(|t| self.ty(&t, cx)).unwrap_or_default(),
            ast::Type::ParenType(p) => p.ty().map(|t| self.ty(&t, cx)).unwrap_or_default(),
            ast::Type::SliceType(s) => format!("Vec<{}>", s.ty().map(|t| self.ty(&t, cx)).unwrap_or_default()),
            ast::Type::ArrayType(s) => format!("Vec<{}>", s.ty().map(|t| self.ty(&t, cx)).unwrap_or_default()),
            ast::Type::DynTraitType(d) => format!("dyn {}", self.bounds(d.type_bound_list(), cx)),
            ast::Type::ImplTraitType(d) => format!("dyn {}", self.bounds(d.type_bound_list(), cx)),
            ast::Type::PathType(p) => p.path().map(|p| self.type_path(&p, cx)).unwrap_or_default(),
            _ => String::new(),
        }
    }

    fn bounds(&self, list: Option<ast::TypeBoundList>, cx: &Context) -> String {
        let all: Vec<String> = list.into_iter().flat_map(|l| l.bounds()).filter_map(|b| b.ty()).map(|t| self.ty(&t, cx)).filter(|t| !t.is_empty()).collect();
        all.join("+")
    }

    fn type_path(&self, path: &ast::Path, cx: &Context) -> String {
        let name = self.path(path, cx);
        if let Some(bound) = cx.generics.get(&name) {
            return if bound.is_empty() { String::new() } else { format!("dyn {bound}") };
        }
        let args: Vec<String> = path
            .segment()
            .and_then(|s| s.generic_arg_list())
            .into_iter()
            .flat_map(|l| l.generic_args())
            .filter_map(|a| match a {
                ast::GenericArg::TypeArg(t) => Some(t.ty().map(|t| self.ty(&t, cx)).unwrap_or_default()),
                _ => None,
            })
            .collect();
        if args.is_empty() || name.contains('<') { name } else { format!("{name}<{}>", args.join(",")) }
    }

    /// A path as text, without type arguments.
    fn path(&self, path: &ast::Path, cx: &Context) -> String {
        let mut parts = vec![];
        let mut at = Some(path.clone());
        while let Some(p) = at {
            let Some(segment) = p.segment() else { return String::new() };
            if let Some(anchor) = segment.type_anchor() {
                // <T as Trait>::name means the method of the trait.
                let types: Vec<ast::Type> = anchor.syntax().children().filter_map(ast::Type::cast).collect();
                let base = match types.last() {
                    Some(ast::Type::PathType(t)) => t.path().map(|p| self.path(&p, cx)).unwrap_or_default(),
                    Some(t) => self.ty(t, cx),
                    None => String::new(),
                };
                parts.push(base);
            } else if let Some(name) = segment.name_ref() {
                parts.push(name.text().to_string());
            }
            if segment.coloncolon_token().is_some() && p.qualifier().is_none() {
                parts.push(String::new());
            }
            at = p.qualifier();
        }
        parts.reverse();
        if let Some(first) = parts.first_mut() {
            if first == "Self" && !cx.this.is_empty() {
                *first = cx.this.clone();
            } else if let Some(to) = cx.local.get(first.as_str()) {
                *first = to.clone();
            } else if parts.len() > 1 && let Some(bound) = cx.generics.get(parts[0].as_str()) {
                parts[0] = format!("dyn {bound}");
            }
        }
        parts.join("::")
    }

    fn generics(&self, node: &impl HasGenericParams, cx: &Context) -> Context {
        let mut inner = cx.clone();
        let params: Vec<ast::TypeParam> = node.generic_param_list().into_iter().flat_map(|l| l.type_or_const_params()).filter_map(|p| match p {
            ast::TypeOrConstParam::Type(t) => Some(t),
            _ => None,
        }).collect();
        for p in &params {
            if let Some(name) = p.name() {
                inner.generics.insert(name.text().to_string(), String::new());
            }
        }
        for p in &params {
            if let Some(name) = p.name() {
                let bound = self.bounds(p.type_bound_list(), &inner);
                inner.generics.insert(name.text().to_string(), bound);
            }
        }
        for p in node.where_clause().into_iter().flat_map(|w| w.predicates()) {
            let Some(ast::Type::PathType(t)) = p.ty() else { continue };
            let name = t.syntax().text().to_string();
            let bound = self.bounds(p.type_bound_list(), &inner);
            if let Some(b) = inner.generics.get_mut(&name) {
                *b = if b.is_empty() { bound } else { format!("{b}+{bound}") };
            }
        }
        inner
    }

    // --- Items ---------------------------------------------------------------

    fn declare(&mut self, node: &impl HasName, kind: &str, cx: &Context, body: Option<TextSize>, extra: Value) -> Option<String> {
        let name = node.name()?.text().to_string();
        let own = join(&cx.owner, &name);
        // Comments and attributes before the declaration are not part of it.
        let start = node.syntax().children_with_tokens().find(|c| !matches!(c.kind(), SyntaxKind::COMMENT | SyntaxKind::WHITESPACE | SyntaxKind::ATTR | SyntaxKind::DOC_COMMENT))?.text_range().start();
        let end = node.syntax().text_range().end();
        let from = usize::from(start) + self.offset;
        let to = usize::from(body.unwrap_or(end)) + self.offset;
        let signature = self.text.get(from..to).unwrap_or_default().split_whitespace().collect::<Vec<_>>().join(" ");
        let doc = node.syntax().children_with_tokens().take_while(|c| c.text_range().start() < start).map(|c| c.to_string()).filter(|c| c.starts_with("///") || c.starts_with("/**"))
            .flat_map(|c| c.lines().map(|l| l.trim().trim_start_matches(['/', '*']).trim_end_matches("*/").trim().to_string()).collect::<Vec<_>>()).collect::<Vec<_>>().join("\n");
        let mut symbol = json!({
            "kind": kind, "name": name, "qualified_name": join(&self.prefix, &own),
            "parent_qualified_name": if cx.owner == cx.module { String::new() } else { join(&self.prefix, &cx.owner) },
            "start_line": self.position(start).0, "end_line": self.position(end - TextSize::from(1)).0,
            "signature": signature.trim_end_matches(['{', ';', ' ']).chars().take(300).collect::<String>(),
            "doc": doc.trim().chars().take(2000).collect::<String>(), "ref": own,
        });
        if let (Some(s), Value::Object(e)) = (symbol.as_object_mut(), extra) {
            s.extend(e);
        }
        self.symbols.push(symbol);
        Some(own)
    }

    fn export(&mut self, cx: &Context, name: &str, to: String) {
        self.exports.push(json!({"name": format!("{}|{name}", cx.module), "ref": to}));
    }

    fn items(&mut self, items: impl Iterator<Item = ast::Item>, cx: &Context) {
        for item in items {
            self.item(item, cx);
        }
    }

    fn item(&mut self, item: ast::Item, cx: &Context) {
        match item {
            ast::Item::Module(m) => {
                let Some(name) = m.name().map(|n| n.text().to_string()) else { return };
                match m.item_list() {
                    Some(list) => {
                        let mut inner = cx.clone();
                        inner.module = join(&cx.module, &name);
                        inner.owner = inner.module.clone();
                        self.export(cx, &format!("mod {name}"), "inline".into());
                        self.items(list.items(), &inner);
                    }
                    None => {
                        let path = m.syntax().children().filter_map(ast::Attr::cast).map(|a| a.syntax().text().to_string()).find_map(|a| {
                            let rest = a.strip_prefix("#[path")?.trim_start().strip_prefix('=')?.trim().strip_prefix('"')?.to_string();
                            rest.split('"').next().map(str::to_string)
                        });
                        self.export(cx, &format!("mod {name}"), path.unwrap_or_default());
                    }
                }
            }
            ast::Item::Use(u) => {
                for (name, path, line) in self.uses(&u) {
                    self.imports.push(json!({"raw_path": path, "imported_name": cx.module, "alias": if name == "*" || path.ends_with(&name) { "" } else { &name }, "line": line}));
                    self.export(cx, &name, path);
                }
            }
            ast::Item::Fn(f) => self.function(&f, "function", cx, json!({})),
            ast::Item::Struct(s) => {
                let end = s.field_list().map(|f| f.syntax().text_range().start());
                let inner = self.generics(&s, cx);
                let Some(own) = self.declare(&s, "struct", cx, end, json!({})) else { return };
                self.fields(s.field_list(), &own, &inner);
            }
            ast::Item::Union(s) => {
                let end = s.record_field_list().map(|f| f.syntax().text_range().start());
                self.declare(&s, "struct", cx, end, json!({}));
            }
            ast::Item::Enum(e) => {
                let end = e.variant_list().map(|f| f.syntax().text_range().start());
                self.declare(&e, "enum", cx, end, json!({}));
            }
            ast::Item::TypeAlias(t) => {
                let inner = self.generics(&t, cx);
                let to = t.ty().map(|t| self.ty(&t, &inner)).unwrap_or_default();
                if let Some(own) = self.declare(&t, "type", cx, None, json!({})) {
                    self.values.push(json!({"name": format!("alias {own}"), "type": to, "exact": false}));
                }
            }
            ast::Item::Trait(t) => {
                let mut inner = self.generics(&t, cx);
                let bases = self.bounds(t.type_bound_list(), &inner);
                let end = t.assoc_item_list().map(|f| f.syntax().text_range().start());
                let bases: Vec<&str> = bases.split('+').filter(|b| !b.is_empty()).collect();
                let Some(own) = self.declare(&t, "interface", cx, end, json!({"bases": bases})) else { return };
                let name = own.strip_prefix(&cx.module).unwrap_or(&own).trim_start_matches("::").to_string();
                inner.this = format!("dyn {name}");
                inner.owner = own;
                for item in t.assoc_item_list().into_iter().flat_map(|l| l.assoc_items()) {
                    if let ast::AssocItem::Fn(f) = item {
                        let empty = f.body().is_none();
                        self.function(&f, "method", &inner, json!({"abstract": empty, "bases": ["", inner.this.trim_start_matches("dyn ")]}));
                    }
                }
            }
            ast::Item::Impl(i) => {
                let mut inner = self.generics(&i, cx);
                // `impl Trait for Type` has two types, `impl Type` has one.
                let of = i.trait_().map(|t| self.ty(&t, &inner)).unwrap_or_default();
                let this = i.self_ty().map(|t| self.ty(&t, &inner)).unwrap_or_default();
                let name = this.split('<').next().unwrap_or_default().to_string();
                inner.this = name.clone();
                if !of.is_empty() {
                    self.values.push(json!({"name": format!("impl {}|{name}", cx.module), "type": of, "exact": false}));
                }
                let shown = name.trim_start_matches("dyn ").rsplit("::").next().unwrap_or_default().to_string();
                inner.owner = join(&cx.owner, if shown.is_empty() { "impl" } else { &shown });
                for item in i.assoc_item_list().into_iter().flat_map(|l| l.assoc_items()) {
                    match item {
                        ast::AssocItem::Fn(f) => self.function(&f, "method", &inner, json!({"bases": [name, of]})),
                        ast::AssocItem::TypeAlias(t) => {
                            if let (Some(n), Some(to)) = (t.name(), t.ty()) {
                                let to = self.ty(&to, &inner);
                                self.values.push(json!({"name": format!("assoc {}|{name}|{}", cx.module, n.text()), "type": to, "exact": false}));
                            }
                        }
                        _ => {}
                    }
                }
            }
            ast::Item::Const(c) => self.value(c.body(), cx),
            ast::Item::Static(s) => {
                if let (Some(n), Some(t)) = (s.name(), s.ty()) {
                    let to = self.ty(&t, cx);
                    self.values.push(json!({"name": format!("static {}", join(&cx.module, &n.text())), "type": to, "exact": false}));
                }
                self.value(s.body(), cx);
            }
            ast::Item::ExternBlock(_) | ast::Item::MacroRules(_) | ast::Item::MacroDef(_) | ast::Item::MacroCall(_) => {}
            _ => {}
        }
    }

    fn value(&mut self, body: Option<ast::Expr>, cx: &Context) {
        if let Some(body) = body {
            self.walk(body.syntax(), cx, &mut Scopes(vec![HashMap::new()]));
        }
    }

    fn fields(&mut self, list: Option<ast::FieldList>, own: &str, cx: &Context) {
        match list {
            Some(ast::FieldList::RecordFieldList(l)) => {
                for f in l.fields() {
                    if let (Some(n), Some(t)) = (f.name(), f.ty()) {
                        let to = self.ty(&t, cx);
                        self.values.push(json!({"name": format!("field {own}.{}", n.text()), "type": to, "exact": false}));
                    }
                }
            }
            Some(ast::FieldList::TupleFieldList(l)) => {
                for (i, f) in l.fields().enumerate() {
                    if let Some(t) = f.ty() {
                        let to = self.ty(&t, cx);
                        self.values.push(json!({"name": format!("field {own}.{i}"), "type": to, "exact": false}));
                    }
                }
            }
            None => {}
        }
    }

    fn uses(&self, u: &ast::Use) -> Vec<(String, String, usize)> {
        fn go(r: &Reader, tree: ast::UseTree, base: &str, out: &mut Vec<(String, String, usize)>) {
            let own = tree.path().map(|p| r.path(&p, &Context::default())).unwrap_or_default();
            let path = join(base, &own);
            let line = r.position(tree.syntax().text_range().start()).0;
            if let Some(list) = tree.use_tree_list() {
                for t in list.use_trees() {
                    go(r, t, &path, out);
                }
            } else if tree.star_token().is_some() {
                out.push(("*".into(), path, line));
            } else {
                // `use a::b::{self}` means b.
                let path = path.strip_suffix("::self").unwrap_or(&path).to_string();
                let name = match tree.rename() {
                    Some(n) => n.name().map(|n| n.text().to_string()).unwrap_or_else(|| "_".into()),
                    None => path.rsplit("::").next().unwrap_or_default().to_string(),
                };
                out.push((name, path, line));
            }
        }
        let mut out = vec![];
        if let Some(t) = u.use_tree() {
            go(self, t, "", &mut out);
        }
        out
    }

    fn function(&mut self, f: &ast::Fn, kind: &str, cx: &Context, mut extra: Value) {
        let mut inner = self.generics(f, cx);
        let list = f.param_list();
        extra["static"] = json!(list.as_ref().is_none_or(|l| l.self_param().is_none()));
        if let Some(t) = f.ret_type().and_then(|r| r.ty()) {
            let to = self.ty(&t, &inner);
            // Only await gives the value of an async function.
            extra["returns"] = json!(if f.async_token().is_some() && !to.is_empty() { format!("Async<{to}>") } else { to });
        }
        let Some(own) = self.declare(f, kind, cx, f.body().map(|b| b.syntax().text_range().start()), extra) else { return };
        let Some(body) = f.body() else { return };
        inner.owner = own;
        let mut scopes = Scopes(vec![HashMap::new()]);
        if list.as_ref().is_some_and(|l| l.self_param().is_some()) {
            scopes.set("self".into(), format!("type:{}", cx.this));
        }
        for p in list.into_iter().flat_map(|l| l.params()) {
            let from = p.ty().map(|t| self.ty(&t, &inner)).unwrap_or_default();
            if let Some(pat) = p.pat() {
                self.bind(&pat, if from.is_empty() { String::new() } else { format!("type:{from}") }, &mut scopes, &inner);
            }
        }
        self.block(body.syntax(), &inner, &mut scopes);
    }

    // --- Bodies --------------------------------------------------------------

    /// Records the names of a pattern. An empty origin means unknown.
    fn bind(&self, pat: &ast::Pat, from: String, scopes: &mut Scopes, cx: &Context) {
        match pat {
            ast::Pat::IdentPat(p) => {
                if let Some(n) = p.name() {
                    scopes.set(n.text().to_string(), from);
                }
            }
            ast::Pat::RefPat(p) => {
                if let Some(p) = p.pat() {
                    self.bind(&p, from, scopes, cx);
                }
            }
            ast::Pat::ParenPat(p) => {
                if let Some(p) = p.pat() {
                    self.bind(&p, from, scopes, cx);
                }
            }
            ast::Pat::TupleStructPat(p) => {
                let name = p.path().map(|p| p.syntax().text().to_string()).unwrap_or_default();
                let inner = if !from.is_empty() && matches!(name.as_str(), "Some" | "Ok") { format!("{from}|?") } else { String::new() };
                for f in p.fields() {
                    self.bind(&f, inner.clone(), scopes, cx);
                }
            }
            other => {
                for p in other.syntax().descendants().skip(1).filter_map(ast::IdentPat::cast) {
                    if let Some(n) = p.name() {
                        scopes.set(n.text().to_string(), String::new());
                    }
                }
                for f in other.syntax().descendants().filter_map(ast::RecordPatField::cast) {
                    if let (None, Some(ast::Pat::IdentPat(p))) = (f.name_ref(), f.pat())
                        && let Some(n) = p.name()
                    {
                        scopes.set(n.text().to_string(), String::new());
                    }
                }
            }
        }
    }

    /// How a value came to be, or nothing.
    fn origin(&self, e: &ast::Expr, cx: &Context, scopes: &Scopes) -> String {
        let step = |inner: Option<ast::Expr>, step: String| {
            let from = inner.map(|e| self.origin(&e, cx, scopes)).unwrap_or_default();
            if from.is_empty() || from.len() > 600 { String::new() } else { format!("{from}|{step}") }
        };
        match e {
            ast::Expr::ParenExpr(p) => p.expr().map(|e| self.origin(&e, cx, scopes)).unwrap_or_default(),
            ast::Expr::RefExpr(p) => p.expr().map(|e| self.origin(&e, cx, scopes)).unwrap_or_default(),
            ast::Expr::PrefixExpr(p) if p.syntax().text().to_string().starts_with('*') => p.expr().map(|e| self.origin(&e, cx, scopes)).unwrap_or_default(),
            ast::Expr::CastExpr(c) => c.ty().map(|t| self.ty(&t, cx)).filter(|t| !t.is_empty()).map(|t| format!("type:{t}")).unwrap_or_default(),
            ast::Expr::PathExpr(p) => {
                let Some(path) = p.path() else { return String::new() };
                let text = path.syntax().text().to_string();
                if let Some(from) = scopes.get(&text) {
                    return from.clone();
                }
                let path = self.path(&path, cx);
                if path.is_empty() || !path.contains("::") && path.starts_with(|c: char| c.is_lowercase()) { String::new() } else { format!("path:{path}") }
            }
            ast::Expr::RecordExpr(r) => r.path().map(|p| format!("type:{}", self.path(&p, cx))).unwrap_or_default(),
            ast::Expr::CallExpr(c) => match c.expr() {
                Some(ast::Expr::PathExpr(p)) => {
                    let Some(path) = p.path() else { return String::new() };
                    if scopes.get(&path.syntax().text().to_string()).is_some() {
                        return String::new();
                    }
                    let name = self.path(&path, cx);
                    let last = name.rsplit("::").next().unwrap_or_default();
                    let first = c.arg_list().and_then(|a| a.args().next());
                    // Box::new(x) and the like are used as if they were x.
                    if matches!(name.as_str(), "Box::new" | "Rc::new" | "Arc::new" | "Some" | "Ok" | "std::sync::Arc::new" | "Box::pin") {
                        let inner = first.map(|e| self.origin(&e, cx, scopes)).unwrap_or_default();
                        return match inner.strip_prefix("type:") {
                            Some(t) if !t.contains('|') && matches!(last, "Some" | "Ok") => format!("type:Option<{t}>"),
                            _ if matches!(last, "Some" | "Ok") => String::new(),
                            _ => inner,
                        };
                    }
                    if matches!(name.as_str(), "Arc::clone" | "Rc::clone") {
                        return first.map(|e| self.origin(&e, cx, scopes)).unwrap_or_default();
                    }
                    if name.is_empty() { String::new() } else { format!("call:{name}") }
                }
                _ => String::new(),
            },
            ast::Expr::MethodCallExpr(m) => m.name_ref().map(|n| step(m.receiver(), format!(".{}", n.text()))).unwrap_or_default(),
            ast::Expr::FieldExpr(f) => {
                let name = f.name_ref().map(|n| n.text().to_string()).or_else(|| f.index_token().map(|t| t.text().to_string()));
                name.map(|n| step(f.expr(), format!(":{n}"))).unwrap_or_default()
            }
            ast::Expr::TryExpr(t) => step(t.expr(), "?".into()),
            ast::Expr::AwaitExpr(t) => step(t.expr(), "await".into()),
            // A range gives a part of the list, which has the same type.
            ast::Expr::IndexExpr(t) if matches!(t.index(), Some(ast::Expr::RangeExpr(_))) => t.base().map(|e| self.origin(&e, cx, scopes)).unwrap_or_default(),
            ast::Expr::IndexExpr(t) => step(t.base(), "[]".into()),
            _ => String::new(),
        }
    }

    fn block(&mut self, node: &SyntaxNode, cx: &Context, scopes: &mut Scopes) {
        // Items and use lines count in the whole block.
        let mut inner = cx.clone();
        let list: Vec<ast::Item> = node.descendants().filter(|n| n.parent().is_some_and(|p| p.kind() == SyntaxKind::STMT_LIST && p.parent().as_ref() == Some(node))).filter_map(ast::Item::cast).collect();
        for item in &list {
            match item {
                ast::Item::Use(u) => {
                    for (name, path, line) in self.uses(u) {
                        self.imports.push(json!({"raw_path": path, "imported_name": cx.module, "alias": "", "line": line}));
                        if name != "*" {
                            inner.local.insert(name, path);
                        } else {
                            // Which names it brings is not known here.
                            self.exports.push(json!({"name": format!("{}|local *", cx.module), "ref": path}));
                        }
                    }
                }
                ast::Item::Fn(f) => {
                    if let Some(n) = f.name() {
                        inner.local.insert(n.text().to_string(), format!("self::{}", join(cx.owner.strip_prefix(&cx.module).unwrap_or(&cx.owner).trim_start_matches("::"), &n.text())));
                    }
                }
                ast::Item::Struct(s) => {
                    if let Some(n) = s.name() {
                        inner.local.insert(n.text().to_string(), format!("self::{}", join(cx.owner.strip_prefix(&cx.module).unwrap_or(&cx.owner).trim_start_matches("::"), &n.text())));
                    }
                }
                _ => {}
            }
        }
        for item in list {
            if !matches!(item, ast::Item::Use(_)) {
                self.item(item, &inner);
            }
        }
        scopes.0.push(HashMap::new());
        for child in node.children() {
            self.walk(&child, &inner, scopes);
        }
        scopes.0.pop();
    }

    fn walk(&mut self, node: &SyntaxNode, cx: &Context, scopes: &mut Scopes) {
        if ast::Item::can_cast(node.kind()) && node.kind() != SyntaxKind::MACRO_CALL {
            return; // Read by block.
        }
        if let Some(b) = ast::BlockExpr::cast(node.clone()) {
            return self.block(b.syntax(), cx, scopes);
        }
        if let Some(l) = ast::LetStmt::cast(node.clone()) {
            self.children(node, cx, scopes);
            let typed = l.ty().map(|t| self.ty(&t, cx)).filter(|t| !t.is_empty() && !t.contains('_')).map(|t| format!("type:{t}"));
            let from = typed.or_else(|| l.initializer().map(|e| self.origin(&e, cx, scopes))).unwrap_or_default();
            if let Some(p) = l.pat() {
                self.bind(&p, from, scopes, cx);
            }
            return;
        }
        if let Some(c) = ast::ClosureExpr::cast(node.clone()) {
            scopes.0.push(HashMap::new());
            for p in c.param_list().into_iter().flat_map(|l| l.params()) {
                let from = p.ty().map(|t| self.ty(&t, cx)).filter(|t| !t.is_empty()).map(|t| format!("type:{t}")).unwrap_or_default();
                if let Some(p) = p.pat() {
                    self.bind(&p, from, scopes, cx);
                }
            }
            if let Some(b) = c.body() {
                self.walk(b.syntax(), cx, scopes);
            }
            scopes.0.pop();
            return;
        }
        if let Some(f) = ast::ForExpr::cast(node.clone()) {
            scopes.0.push(HashMap::new());
            if let Some(e) = f.iterable() {
                self.walk(e.syntax(), cx, scopes);
                let from = self.origin(&e, cx, scopes);
                if let Some(p) = f.pat() {
                    self.bind(&p, if from.is_empty() { from } else { format!("{from}|each") }, scopes, cx);
                }
            }
            if let Some(b) = f.loop_body_() {
                self.walk(&b, cx, scopes);
            }
            scopes.0.pop();
            return;
        }
        if let Some(l) = ast::LetExpr::cast(node.clone()) {
            // The names of `if let` live longer than the condition. Keeping
            // them until the block ends hides an outer name, which is safe.
            if let Some(e) = l.expr() {
                self.walk(e.syntax(), cx, scopes);
                let from = self.origin(&e, cx, scopes);
                if let Some(p) = l.pat() {
                    self.bind(&p, from, scopes, cx);
                }
            }
            return;
        }
        if matches!(node.kind(), SyntaxKind::IF_EXPR | SyntaxKind::WHILE_EXPR) {
            scopes.0.push(HashMap::new());
            self.children(node, cx, scopes);
            scopes.0.pop();
            return;
        }
        if let Some(m) = ast::MatchExpr::cast(node.clone()) {
            let from = m.expr().map(|e| self.origin(&e, cx, scopes)).unwrap_or_default();
            if let Some(e) = m.expr() {
                self.walk(e.syntax(), cx, scopes);
            }
            for arm in m.match_arm_list().into_iter().flat_map(|l| l.arms()) {
                scopes.0.push(HashMap::new());
                if let Some(p) = arm.pat() {
                    self.bind(&p, from.clone(), scopes, cx);
                }
                if let Some(g) = arm.guard() {
                    self.walk(g.syntax(), cx, scopes);
                }
                if let Some(e) = arm.expr() {
                    self.walk(e.syntax(), cx, scopes);
                }
                scopes.0.pop();
            }
            return;
        }
        if let Some(c) = ast::CallExpr::cast(node.clone()) {
            self.call(&c, cx, scopes);
        } else if let Some(m) = ast::MethodCallExpr::cast(node.clone()) {
            if let Some(n) = m.name_ref() {
                let receiver = m.receiver();
                let from = receiver.as_ref().map(|e| self.origin(e, cx, scopes)).unwrap_or_default();
                let shown = receiver.map(|r| r.syntax().text().to_string().split_whitespace().collect::<String>()).unwrap_or_default();
                let shown = if shown.chars().count() > 60 { "()".into() } else { shown };
                let binding = if from.is_empty() { "value" } else { "typed" };
                self.add(n.syntax().text_range().start(), format!("{shown}.{}", n.text()), binding, from, cx);
            }
        } else if let Some(m) = ast::MacroCall::cast(node.clone()) {
            return self.macro_call(&m, cx, scopes);
        }
        self.children(node, cx, scopes);
    }

    fn children(&mut self, node: &SyntaxNode, cx: &Context, scopes: &mut Scopes) {
        for child in node.children() {
            self.walk(&child, cx, scopes);
        }
    }

    fn add(&mut self, at: TextSize, callee: String, binding: &str, hint: String, cx: &Context) {
        let (line, col) = self.position(at);
        let binding = if self.doubt && matches!(binding, "direct" | "typed") { "ambiguous" } else { binding };
        self.calls.push(json!({
            "callee": callee, "local": !callee.contains(['.', ':']), "line": line, "col": col, "binding": binding,
            "hint": if hint.is_empty() { hint } else { format!("{}|{hint}", cx.module) },
            "enclosing_qn": if cx.owner == cx.module { String::new() } else { join(&self.prefix, &cx.owner) },
        }));
    }

    fn call(&mut self, c: &ast::CallExpr, cx: &Context, scopes: &Scopes) {
        let Some(callee) = c.expr() else { return };
        let at = callee.syntax().text_range().start();
        let ast::Expr::PathExpr(p) = &callee else {
            return self.add(at, "()".into(), "function_value", String::new(), cx);
        };
        let Some(path) = p.path() else { return };
        let text = path.syntax().text().to_string().split_whitespace().collect::<String>();
        let at = path.segment().map(|s| s.syntax().text_range().start()).unwrap_or(at);
        if scopes.get(&text).is_some() {
            return self.add(at, text, "function_value", String::new(), cx);
        }
        let name = self.path(&path, cx);
        if name.is_empty() {
            return self.add(at, text, "value", String::new(), cx);
        }
        self.add(at, text, "direct", format!("target:{name}"), cx);
    }

    /// The input of a macro is only text to the parser. When it reads as a list
    /// of expressions, the calls in there are taken from it.
    fn macro_call(&mut self, m: &ast::MacroCall, cx: &Context, scopes: &mut Scopes) {
        let Some(tree) = m.token_tree() else { return };
        let name = m.path().and_then(|p| p.segment()).and_then(|s| s.name_ref()).map(|n| n.text().to_string()).unwrap_or_default();
        let mut parts: Vec<(TextSize, String)> = vec![];
        let mut open = true;
        for t in tree.syntax().children_with_tokens() {
            let edge = matches!(t.kind(), T!['('] | T![')'] | T!['['] | T![']'] | T!['{'] | T!['}']);
            if edge {
                continue;
            }
            if matches!(t.kind(), T![,] | T![;]) || t.kind() == T![=>] {
                open = true;
                continue;
            }
            if open {
                if t.kind() == SyntaxKind::WHITESPACE || t.kind() == SyntaxKind::COMMENT {
                    continue;
                }
                parts.push((t.text_range().start(), String::new()));
                open = false;
            }
            if let Some(last) = parts.last_mut() {
                last.1.push_str(&t.to_string());
            }
        }
        let doubt = self.doubt;
        self.doubt = doubt || !PLAIN_MACROS.contains(&name.as_str());
        for (at, text) in parts {
            // `name = value` in a format or a log line.
            let skip = match text.split_once('=') {
                Some((n, rest)) if !rest.starts_with(['=', '>']) && n.trim().chars().all(|c| c.is_alphanumeric() || c == '_') => n.len() + 1,
                _ => 0,
            };
            if !text.contains('(') && !text.contains('!') {
                continue;
            }
            let wrapped = format!("fn f() {{ {} }}", &text[skip..]);
            let parse = SourceFile::parse(&wrapped, Edition::CURRENT);
            if !parse.errors().is_empty() {
                continue;
            }
            let Some(body) = parse.tree().syntax().descendants().find_map(ast::BlockExpr::cast) else { continue };
            let before = self.offset;
            let Some(offset) = (before + usize::from(at) + skip).checked_sub(9) else { continue };
            self.offset = offset;
            self.block(body.syntax(), cx, scopes);
            self.offset = before;
        }
        self.doubt = doubt;
    }
}

trait LoopBody {
    fn loop_body_(&self) -> Option<SyntaxNode>;
}

impl LoopBody for ast::ForExpr {
    fn loop_body_(&self) -> Option<SyntaxNode> {
        self.syntax().children().filter(|c| c.kind() == SyntaxKind::BLOCK_EXPR).last()
    }
}
