// Reads one JavaScript or TypeScript file per line of standard input and
// answers with one line of JSON. Files are only parsed and type-checked, never
// run, and imports are never followed.
//
// A reference says what a name is bound to:
//   local|<declaration in this file>|<members>
//   import|<module>|<exported name>|<members>
// The exported name is "default", "*" for the whole module, or "=" for what
// module.exports holds.
'use strict';
const path = require('node:path');
const ts = require('typescript');

const libDir = path.dirname(require.resolve('typescript'));
const libFiles = new Map();
const { SyntaxKind: K } = ts;

const options = {
  allowJs: true, checkJs: true, noResolve: true, noEmit: true, skipLibCheck: true, strict: true, types: [],
  target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, moduleResolution: ts.ModuleResolutionKind.Bundler,
  moduleDetection: ts.ModuleDetectionKind.Force, jsx: ts.JsxEmit.Preserve, lib: ['lib.esnext.full.d.ts'],
};

function open(name, content) {
  const source = ts.createSourceFile(name, content, { languageVersion: ts.ScriptTarget.ESNext }, true);
  const host = {
    getSourceFile(file) {
      if (file === name) return source;
      if (path.dirname(file) !== libDir) return undefined;
      if (!libFiles.has(file)) {
        const text = ts.sys.readFile(file);
        libFiles.set(file, text === undefined ? undefined : ts.createSourceFile(file, text, ts.ScriptTarget.ESNext, true));
      }
      return libFiles.get(file);
    },
    getDefaultLibFileName: () => path.join(libDir, 'lib.esnext.full.d.ts'),
    getDefaultLibLocation: () => libDir,
    getCurrentDirectory: () => '/',
    getCanonicalFileName: (file) => file,
    useCaseSensitiveFileNames: () => true,
    getNewLine: () => '\n',
    fileExists: (file) => file === name || path.dirname(file) === libDir && ts.sys.fileExists(file),
    readFile: () => undefined,
    writeFile() {},
  };
  const program = ts.createProgram({ rootNames: [name], options, host });
  return { source, checker: program.getTypeChecker(), problems: source.parseDiagnostics };
}

/** Names that Node.js, bundlers and test runners provide. */
const provided = new Set(('require module exports process Buffer global __dirname __filename setImmediate clearImmediate describe it test expect suite '
  + 'beforeEach afterEach beforeAll afterAll before after jest vi cy define $ jQuery').split(' '));

/** Wrappers that return a function which calls the one they are given. */
const wrappers = new Set(['memo', 'forwardRef', 'useCallback']);

const isFunction = (node) => !!node && (ts.isArrowFunction(node) || ts.isFunctionExpression(node));

function bare(node) {
  while (node && (ts.isParenthesizedExpression(node) || ts.isAsExpression(node) || ts.isNonNullExpression(node)
    || ts.isSatisfiesExpression(node) || ts.isTypeAssertionExpression(node))) node = node.expression;
  return node;
}

function functionIn(node) {
  node = bare(node);
  if (isFunction(node)) return node;
  if (node && ts.isCallExpression(node)) {
    const callee = bare(node.expression);
    const name = ts.isIdentifier(callee) ? callee.text : ts.isPropertyAccessExpression(callee) ? callee.name.text : '';
    if (wrappers.has(name) && isFunction(bare(node.arguments[0]))) return bare(node.arguments[0]);
  }
  return undefined;
}

const nameOf = (node) => (node && (ts.isIdentifier(node) || ts.isStringLiteralLike(node) || ts.isPrivateIdentifier(node) || ts.isNumericLiteral(node)) ? node.text : undefined);

/** The module in require('x'), or undefined. */
function required(node) {
  node = bare(node);
  if (node && ts.isAwaitExpression(node)) node = bare(node.expression);
  if (!node || !ts.isCallExpression(node) || node.arguments.length < 1 || !ts.isStringLiteralLike(node.arguments[0])) return undefined;
  if (node.expression.kind === K.ImportKeyword) return { module: node.arguments[0].text, name: '*' };
  return ts.isIdentifier(node.expression) && node.expression.text === 'require' ? { module: node.arguments[0].text, name: '=' } : undefined;
}

/** The member names of module.exports.a.b or exports.a.b. */
function exportPath(node) {
  const names = [];
  for (node = bare(node); ts.isPropertyAccessExpression(node); node = bare(node.expression)) {
    if (names[0] !== undefined && node.name.text === 'exports' && ts.isIdentifier(node.expression) && node.expression.text === 'module') return names;
    if (node.name.text === 'exports' && ts.isIdentifier(node.expression) && node.expression.text === 'module') return names;
    names.unshift(node.name.text);
  }
  return ts.isIdentifier(node) && node.text === 'exports' ? names : undefined;
}

function analyze(relative, content) {
  const { source, checker, problems } = open('/' + relative, content);
  if (problems.length > 0) {
    const { line } = source.getLineAndCharacterOfPosition(problems[0].start ?? 0);
    throw new Error(`line ${line + 1}: ${ts.flattenDiagnosticMessageText(problems[0].messageText, ' ')}`);
  }
  const modulePath = relative.replace(/(\.d)?\.[^./]+$/, '');
  const out = { symbols: [], imports: [], calls: [], exports: [], values: [] };
  const lineOf = (pos) => source.getLineAndCharacterOfPosition(pos).line + 1;

  // --- What is assigned a second time -------------------------------------
  const reassigned = new Set();
  const symbolAt = (node) => {
    const symbol = checker.getSymbolAtLocation(node);
    return symbol && ts.isShorthandPropertyAssignment(node.parent) ? checker.getShorthandAssignmentValueSymbol(node.parent) ?? symbol : symbol;
  };
  const markTargets = (node) => {
    node = bare(node);
    if (ts.isIdentifier(node) || ts.isPropertyAccessExpression(node)) {
      const symbol = symbolAt(ts.isIdentifier(node) ? node : node.name);
      if (symbol) reassigned.add(symbol);
    } else if (ts.isArrayLiteralExpression(node)) node.elements.forEach((e) => markTargets(ts.isSpreadElement(e) ? e.expression : e));
    else if (ts.isObjectLiteralExpression(node)) {
      for (const p of node.properties) {
        if (ts.isPropertyAssignment(p)) markTargets(p.initializer);
        else if (ts.isShorthandPropertyAssignment(p)) markTargets(p.name);
        else if (ts.isSpreadAssignment(p)) markTargets(p.expression);
      }
    } else if (ts.isBinaryExpression(node)) markTargets(node.left);
  };
  const isAssignment = (node) => ts.isBinaryExpression(node) && node.operatorToken.kind >= K.FirstAssignment && node.operatorToken.kind <= K.LastAssignment;

  // --- Declarations --------------------------------------------------------
  const pathOf = new Map(); // From a declaring node to its path.
  const taken = new Map();
  const records = new Map();
  const isStatic = (node) => !!ts.getCombinedModifierFlags(node) && (ts.getCombinedModifierFlags(node) & ts.ModifierFlags.Static) !== 0;

  function doc(node) {
    for (let at = node; at && at !== source; at = at.parent) {
      const found = ts.getJSDocCommentsAndTags(at).find(ts.isJSDoc);
      if (found) return (ts.getTextOfJSDocComment(found.comment) ?? '').trim();
      if (ts.isStatement(at) || ts.isClassElement(at) || ts.isPropertyAssignment(at)) break;
    }
    return '';
  }

  /** Records a declaration. extent is the node whose lines it covers. */
  function declare(kind, name, owner, node, extent, body, extra) {
    let own = owner ? `${owner}.${name}` : name;
    const count = (taken.get(own) ?? 0) + 1;
    taken.set(own, count);
    if (count > 1) own += `#${count}`; // Same name in another block.
    pathOf.set(node, own);
    const start = extent.getStart(source);
    const end = body && body !== extent ? Math.max(start, body.getStart(source)) : extent.getEnd();
    const record = {
      kind, name, qualified_name: `${modulePath}.${own}`, parent_qualified_name: owner ? `${modulePath}.${owner}` : '',
      start_line: lineOf(start), end_line: lineOf(extent.getEnd()),
      signature: content.slice(start, end).replace(/\s+/g, ' ').trim().slice(0, 300), doc: doc(extent).slice(0, 2000), ...extra,
    };
    if (count > 1 && records.get(owner)?.kind === 'class') {
      // A static and an ordinary member share a name, and callers do not say which.
      record.rebound = true;
      records.get(owner + '.' + name).rebound = true;
    }
    out.symbols.push(record);
    records.set(own, record);
    return own;
  }

  const exported = (name, ref) => out.exports.push({ name, ref });
  const has = (node, kind) => !!node.modifiers?.some((m) => m.kind === kind);
  const exportDeclared = (node, name, own) => {
    if (has(node, K.ExportKeyword)) exported(has(node, K.DefaultKeyword) ? 'default' : name, `local|${own}|`);
  };

  function visit(node, owner) {
    if (isAssignment(node)) assignment(node, owner);
    else if ((ts.isPrefixUnaryExpression(node) || ts.isPostfixUnaryExpression(node)) && (node.operator === K.PlusPlusToken || node.operator === K.MinusMinusToken)) markTargets(node.operand);
    else if ((ts.isForOfStatement(node) || ts.isForInStatement(node)) && !ts.isVariableDeclarationList(node.initializer)) markTargets(node.initializer);

    if (ts.isFunctionDeclaration(node)) {
      if (!node.body) return; // An overload or a declaration without code.
      const own = declare('function', node.name?.text ?? 'default', owner, node, node, node.body);
      exportDeclared(node, node.name?.text ?? 'default', own);
      return ts.forEachChild(node, (child) => visit(child, own));
    }
    if (ts.isClassLike(node)) {
      const variable = ts.isVariableDeclaration(node.parent) && nameOf(node.parent.name);
      const name = node.name?.text ?? (variable || (has(node, K.DefaultKeyword) ? 'default' : undefined));
      if (!name) return ts.forEachChild(node, (child) => visit(child, owner));
      const own = declare('class', name, owner, node, node, node.members.pos > 0 ? { getStart: () => node.members.pos - 1 } : undefined);
      if (variable) pathOf.set(node.parent, own);
      exportDeclared(node, name, own);
      return ts.forEachChild(node, (child) => visit(child, own));
    }
    if (ts.isInterfaceDeclaration(node) || ts.isEnumDeclaration(node) || ts.isTypeAliasDeclaration(node)) {
      const kind = ts.isInterfaceDeclaration(node) ? 'interface' : ts.isEnumDeclaration(node) ? 'enum' : 'type';
      if (ts.isInterfaceDeclaration(node) && taken.has(owner ? `${owner}.${node.name.text}` : node.name.text)) return; // Merged with another declaration.
      const body = node.members?.pos > 0 ? { getStart: () => node.members.pos - 1 } : undefined;
      exportDeclared(node, node.name.text, declare(kind, node.name.text, owner, node, node, body));
      return;
    }
    if (ts.isModuleDeclaration(node) && node.body && ts.isIdentifier(node.name)) {
      const own = owner ? `${owner}.${node.name.text}` : node.name.text;
      if (has(node, K.ExportKeyword) && !owner) exported(node.name.text, `local|${own}|`);
      return ts.forEachChild(node.body, (child) => visit(child, own));
    }
    if (ts.isConstructorDeclaration(node) || ts.isMethodDeclaration(node) || ts.isAccessor(node)) {
      const name = ts.isConstructorDeclaration(node) ? 'constructor' : nameOf(node.name);
      const abstract = has(node, K.AbstractKeyword);
      if (!name || (!node.body && !abstract)) return node.body && ts.forEachChild(node.body, (child) => visit(child, owner));
      const own = declare('method', name, owner, node, node, node.body);
      return ts.forEachChild(node, (child) => visit(child, own));
    }
    if (ts.isPropertyDeclaration(node) || ts.isPropertyAssignment(node)) {
      const fn = functionIn(node.initializer);
      const name = nameOf(node.name);
      if (fn && name && owner !== undefined) {
        const own = declare('method', name, owner, node, node, fn.body);
        return ts.forEachChild(node.initializer, (child) => visit(child, own));
      }
      if (name && node.initializer && ts.isObjectLiteralExpression(bare(node.initializer))) {
        return visit(node.initializer, owner ? `${owner}.${name}` : name);
      }
    }
    if (ts.isVariableDeclaration(node) && ts.isIdentifier(node.name) && node.initializer && !ts.isClassLike(bare(node.initializer))) {
      const list = node.parent;
      const statement = ts.isVariableDeclarationList(list) && ts.isVariableStatement(list.parent) ? list.parent : node;
      const fn = functionIn(node.initializer);
      const own = owner ? `${owner}.${node.name.text}` : node.name.text;
      if (fn) {
        const path = declare('function', node.name.text, owner, node, list.declarations?.length === 1 ? statement : node, fn.body);
        if (statement !== node && has(statement, K.ExportKeyword)) exported(node.name.text, `local|${path}|`);
        return ts.forEachChild(node.initializer, (child) => visit(child, path));
      }
      if (statement !== node && has(statement, K.ExportKeyword)) exported(node.name.text, `local|${own}|`);
      if (ts.isObjectLiteralExpression(bare(node.initializer))) return visit(bare(node.initializer), own);
    } else if (ts.isVariableStatement(node) && has(node, K.ExportKeyword)) {
      for (const d of node.declarationList.declarations) if (ts.isIdentifier(d.name) && !d.initializer) exported(d.name.text, `local|${d.name.text}|`);
    }
    ts.forEachChild(node, (child) => visit(child, owner));
  }

  /** Handles a.b = function () {} and everything on module.exports. */
  function assignment(node, owner) {
    const left = bare(node.left);
    const value = bare(node.right);
    const names = exportPath(left);
    if (names) {
      if (names.length > 1) return;
      const name = names[0] ?? '=';
      if (functionIn(value)) exported(name, `local|${declare('function', functionIn(value).name?.text ?? names[0] ?? 'default', owner, value, node, functionIn(value).body)}|`);
      else if (ts.isObjectLiteralExpression(value) && !names.length) {
        for (const p of value.properties) {
          const key = nameOf(p.name);
          if (!key) continue;
          if (ts.isShorthandPropertyAssignment(p)) later.push(() => exportValue(key, p.name));
          else if (ts.isPropertyAssignment(p) && !functionIn(p.initializer)) later.push(() => exportValue(key, p.initializer));
          else later.push(() => pathOf.has(p) && exported(key, `local|${pathOf.get(p)}|`));
        }
      } else later.push(() => exportValue(name, value));
      return;
    }
    if (ts.isPropertyAccessExpression(left) && functionIn(value)) {
      const chain = [];
      let at = left;
      for (; ts.isPropertyAccessExpression(at); at = bare(at.expression)) if (at.name.text !== 'prototype') chain.unshift(at.name.text);
      if (ts.isIdentifier(at)) {
        // A second assignment to the same member makes it uncertain.
        const own = [at.text, ...chain].join('.');
        if (records.has(own)) records.get(own).rebound = true;
        else {
          const name = chain.pop();
          pathOf.set(left, declare('method', name, [at.text, ...chain].join('.'), value, node, functionIn(value).body));
          return;
        }
      }
    }
    markTargets(node.left);
  }
  const later = [];
  const exportValue = (name, node) => {
    const ref = reference(node);
    if (ref) exported(name, ref.text);
  };

  // --- What names refer to -------------------------------------------------
  const importRef = (module, name, members = []) => ({ text: `import|${module}|${name}|${members.join('.')}`, kind: 'import', members });
  const localRef = (own, members = []) => ({ text: `local|${own}|${members.join('.')}`, kind: 'local', own, members });
  const extend = (ref, member) => {
    const [kind, a, b, c] = ref.text.split('|');
    return ref.kind === 'import' ? importRef(a, b, [...(c ? c.split('.') : []), member]) : localRef(a, [...(b ? b.split('.') : []), member], kind);
  };
  const fromLibrary = (declaration) => declaration.getSourceFile() !== source;

  /** The import that a declaration stands for, if it is one. */
  function imported(d) {
    const from = (node) => (node && ts.isStringLiteralLike(node) ? node.text : undefined);
    if (ts.isImportSpecifier(d)) return importRef(from(d.parent.parent.parent.moduleSpecifier), (d.propertyName ?? d.name).text);
    if (ts.isImportClause(d)) return importRef(from(d.parent.moduleSpecifier), 'default');
    if (ts.isNamespaceImport(d)) return importRef(from(d.parent.parent.moduleSpecifier), '*');
    if (ts.isImportEqualsDeclaration(d) && ts.isExternalModuleReference(d.moduleReference)) return importRef(from(d.moduleReference.expression), '=');
    if (ts.isVariableDeclaration(d)) {
      let value = bare(d.initializer);
      const members = [];
      while (value && ts.isPropertyAccessExpression(value)) {
        members.unshift(value.name.text);
        value = bare(value.expression);
      }
      const r = required(value);
      return r && importRef(r.module, r.name, members);
    }
    if (ts.isBindingElement(d) && ts.isObjectBindingPattern(d.parent) && !d.dotDotDotToken) {
      const parent = ts.isVariableDeclaration(d.parent.parent) && imported(d.parent.parent);
      const name = nameOf(d.propertyName ?? d.name);
      return parent && name ? extend(parent, name) : undefined;
    }
    return undefined;
  }

  const isChanged = (symbol, d) => reassigned.has(symbol) || (records.get(pathOf.get(d))?.rebound ?? false);

  /** What an expression refers to without knowing its type. */
  function reference(node) {
    node = bare(node);
    if (!node) return undefined;
    const r = required(node);
    if (r) return importRef(r.module, r.name);
    if (ts.isPropertyAccessExpression(node)) {
      const own = exportPath(node);
      if (own?.length === 1) return localRef(own[0]);
      const base = reference(node.expression);
      return base && extend(base, node.name.text);
    }
    if (!ts.isIdentifier(node)) return undefined;
    const symbol = symbolAt(node);
    const d = symbol?.declarations?.find((x) => pathOf.has(x)) ?? symbol?.declarations?.[0];
    if (!d || fromLibrary(d) || reassigned.has(symbol)) return undefined;
    const alias = imported(d);
    if (alias) return alias;
    if (pathOf.has(d)) return localRef(pathOf.get(d));
    // A variable that holds an object or an instance; members decide.
    if (ts.isVariableDeclaration(d) && ts.isIdentifier(d.name) && d.initializer) return localRef(variablePath(d));
    return undefined;
  }

  function ownerPath(node) {
    for (let at = node.parent; at; at = at.parent) if (pathOf.has(at)) return pathOf.get(at);
    return '';
  }
  const variablePath = (d) => [ownerPath(d), d.name.text].filter(Boolean).join('.');

  /** The class of a type annotation such as Foo or ns.Foo. */
  function typeRef(type) {
    if (type && ts.isUnionTypeNode(type)) {
      const rest = type.types.filter((t) => t.kind !== K.UndefinedKeyword && !(ts.isLiteralTypeNode(t) && t.literal.kind === K.NullKeyword));
      type = rest.length === 1 ? rest[0] : undefined;
    }
    if (!type || !ts.isTypeReferenceNode(type)) return undefined;
    const names = [];
    let at = type.typeName;
    for (; ts.isQualifiedName(at); at = at.left) names.unshift(at.right.text);
    const base = reference(at);
    return base && names.reduce(extend, base);
  }

  /** The class of what a declaration holds: written down, or constructed. */
  function held(d) {
    if (!d || !(ts.isVariableDeclaration(d) || ts.isPropertyDeclaration(d) || ts.isParameter(d) || ts.isPropertySignature(d))) return undefined;
    if (d.type) {
      const ref = typeRef(d.type);
      return ref && { ref, exact: false };
    }
    const value = bare(d.initializer);
    if (value && ts.isNewExpression(value)) {
      const ref = reference(value.expression);
      return ref && { ref, exact: ts.isVariableDeclaration(d) };
    }
    return undefined;
  }

  function enclosingClass(node) {
    const container = ts.getThisContainer(node, false, false);
    const parent = container?.parent;
    return parent && ts.isClassLike(parent) && pathOf.has(parent) ? { own: pathOf.get(parent), isStatic: isStatic(container) } : undefined;
  }

  const bound = (binding, hint = '') => ({ binding, hint });

  function byName(node) {
    const symbol = symbolAt(node);
    const d = symbol?.valueDeclaration ?? symbol?.declarations?.[0];
    if (!d) return bound(provided.has(node.text) ? 'builtin' : 'unbound');
    if (fromLibrary(d)) return bound('builtin');
    const declared = symbol.declarations.find((x) => pathOf.has(x));
    if (declared) return isChanged(symbol, declared) ? bound('ambiguous') : bound('direct', `local|${pathOf.get(declared)}|`);
    const alias = imported(d);
    if (alias) return reassigned.has(symbol) ? bound('ambiguous') : bound('direct', alias.text);
    return bound('function_value');
  }

  function byMember(node, name, nameNode) {
    const object = bare(node.expression);
    if (object.kind === K.SuperKeyword) {
      const own = enclosingClass(object);
      return own ? bound('super', `local|${own.own}|`) : bound('value');
    }
    const members = exportPath(node);
    if (members?.length === 1) {
      const local = out.exports.find((e) => e.name === members[0]);
      return local ? bound('direct', local.ref) : bound('value');
    }
    const symbol = nameNode && checker.getSymbolAtLocation(nameNode);
    const all = symbol?.declarations ?? [];
    const d = all.find((x) => pathOf.has(x)) ?? all[0];
    const root = ts.isIdentifier(object) ? symbolAt(object) : undefined;
    const rootIs = root?.valueDeclaration;
    // JavaScript variables can hold something else later. A written type is kept.
    const unsure = root && reassigned.has(root) && !rootIs?.type;
    if (object.kind === K.ThisKeyword) {
      const own = enclosingClass(object);
      if (own && (!d || (pathOf.has(d) && ts.isClassLike(d.parent)))) {
        return own.isStatic ? bound('direct', `local|${own.own}|${name}`) : bound('self', `local|${own.own}|`);
      }
    }
    if (d && fromLibrary(d)) return bound('builtin');
    if (d && pathOf.has(d)) {
      if (unsure || isChanged(symbol, d) || all.filter((x) => pathOf.has(x)).length > 1) return bound('ambiguous');
      const own = pathOf.get(d);
      if (!ts.isClassLike(d.parent) || isStatic(d)) return bound('direct', `local|${own}|`);
      const cls = `local|${pathOf.get(d.parent)}|`;
      const made = ts.isNewExpression(object) || (rootIs && ts.isVariableDeclaration(rootIs) && !rootIs.type && rootIs.initializer && ts.isNewExpression(bare(rootIs.initializer)));
      return bound(made ? 'instance' : 'typed', cls);
    }
    if (d) return bound(ts.isMethodSignature(d) || ts.isPropertySignature(d) ? 'interface' : 'function_value');
    if (unsure) return bound('value');

    // The type is not known inside this file. It may come from an import.
    if (ts.isNewExpression(object)) {
      const ref = reference(object.expression);
      return ref ? bound('instance', ref.text) : bound('value');
    }
    const holder = ts.isIdentifier(object) ? rootIs : ts.isPropertyAccessExpression(object) ? checker.getSymbolAtLocation(object.name)?.valueDeclaration : undefined;
    const value = held(holder);
    if (value) return bound(value.exact ? 'instance' : 'typed', value.ref.text);
    const ref = reference(object);
    return ref ? bound('direct', extend(ref, name).text) : bound('value');
  }

  const text = (node) => {
    node = bare(node);
    if (ts.isIdentifier(node)) return node.text;
    if (node.kind === K.ThisKeyword) return 'this';
    if (node.kind === K.SuperKeyword) return 'super';
    if (ts.isPropertyAccessExpression(node)) return `${text(node.expression)}.${node.name.text}`;
    return '()';
  };

  function call(node, target, enclosing) {
    target = bare(target);
    let result;
    let callee = text(target);
    if (target.kind === K.SuperKeyword) {
      const own = enclosingClass(target);
      result = own ? bound('super', `local|${own.own}|`) : bound('value');
    } else if (ts.isIdentifier(target)) result = byName(target);
    else if (ts.isPropertyAccessExpression(target)) result = byMember(target, target.name.text, target.name);
    else if (ts.isElementAccessExpression(target) && ts.isStringLiteralLike(target.argumentExpression)) {
      callee = `${text(target.expression)}.${target.argumentExpression.text}`;
      result = byMember(target, target.argumentExpression.text, target.argumentExpression);
    } else result = bound('function_value');
    const at = source.getLineAndCharacterOfPosition((target.name ?? target).getStart(source));
    out.calls.push({
      callee: callee.slice(-200), local: ts.isIdentifier(target), line: at.line + 1, col: at.character + 1,
      binding: result.binding, hint: result.hint, enclosing_qn: enclosing ? `${modulePath}.${enclosing}` : '',
    });
  }

  function addImport(module, node, name = '', alias = '') {
    out.imports.push({ raw_path: module, imported_name: name, alias, line: lineOf(node.getStart(source)) });
  }

  function findCalls(node, enclosing) {
    const own = pathOf.get(node);
    if (own !== undefined && records.has(own)) enclosing = own;
    if (ts.isImportDeclaration(node) || (ts.isExportDeclaration(node) && node.moduleSpecifier)) {
      addImport(node.moduleSpecifier.text, node);
      return;
    }
    if (ts.isImportEqualsDeclaration(node) && ts.isExternalModuleReference(node.moduleReference)) {
      addImport(node.moduleReference.expression.text, node, '', node.name.text);
      return;
    }
    if (ts.isCallExpression(node) || ts.isNewExpression(node)) {
      const r = required(node);
      if (r) addImport(r.module, node);
      else if (node.expression.kind !== K.ImportKeyword) call(node, node.expression, enclosing);
    } else if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
      if (!ts.isIdentifier(node.tagName) || !/^[a-z]/.test(node.tagName.text)) call(node, node.tagName, enclosing);
    }
    ts.forEachChild(node, (child) => findCalls(child, enclosing));
  }

  visit(source, '');
  later.forEach((run) => run());

  // Exports and types that need every declaration to be known.
  for (const node of source.statements) {
    if (ts.isExportDeclaration(node)) {
      const from = node.moduleSpecifier?.text;
      if (!node.exportClause) exported('*', `import|${from}|*|`);
      else if (ts.isNamespaceExport(node.exportClause)) exported(node.exportClause.name.text, `import|${from}|*|`);
      else {
        for (const e of node.exportClause.elements) {
          const name = (e.propertyName ?? e.name).text;
          if (from !== undefined) exported(e.name.text, `import|${from}|${name}|`);
          else {
            const symbol = checker.getExportSpecifierLocalTargetSymbol(e);
            const d = symbol?.declarations?.find((x) => pathOf.has(x)) ?? symbol?.declarations?.[0];
            const ref = d && (imported(d)?.text ?? `local|${pathOf.get(d) ?? name}|`);
            if (ref) exported(e.name.text, ref);
          }
        }
      }
    } else if (ts.isExportAssignment(node)) {
      const fn = functionIn(node.expression);
      const name = node.isExportEquals ? '=' : 'default';
      if (fn) exported(name, `local|${declare('function', fn.name?.text ?? 'default', '', fn, node, fn.body)}|`);
      else exportValue(name, node.expression);
    } else if (ts.isVariableStatement(node)) {
      for (const d of node.declarationList.declarations) {
        const value = ts.isIdentifier(d.name) && !reassigned.has(checker.getSymbolAtLocation(d.name)) && held(d);
        if (value) out.values.push({ name: d.name.text, type: value.ref.text, exact: value.exact });
      }
    }
  }
  const findClasses = (node) => {
    if ((ts.isClassLike(node) || ts.isInterfaceDeclaration(node)) && pathOf.has(node)) {
      // An interface extends interfaces, a class implements them.
      const token = ts.isInterfaceDeclaration(node) ? K.ExtendsKeyword : K.ImplementsKeyword;
      const list = (node.heritageClauses ?? []).filter((h) => h.token === token).flatMap((h) => h.types.map((t) => reference(t.expression)?.text));
      if (list.length > 0) records.get(pathOf.get(node)).implements = list.filter(Boolean);
    }
    if (ts.isClassLike(node) && pathOf.has(node)) {
      const record = records.get(pathOf.get(node));
      const parent = node.heritageClauses?.find((h) => h.token === K.ExtendsKeyword)?.types[0];
      if (parent) record.bases = [reference(parent.expression)?.text ?? '?'];
      const fields = new Set();
      const findFields = (n) => {
        if (isAssignment(n) && ts.isPropertyAccessExpression(n.left) && n.left.expression.kind === K.ThisKeyword) fields.add(n.left.name.text);
        ts.forEachChild(n, findFields);
      };
      node.members.forEach(findFields);
      record.assigned_attributes = [...fields].sort();
    }
    ts.forEachChild(node, findClasses);
  };
  findClasses(source);
  for (const [node, own] of pathOf) {
    const symbol = node.name && ts.isIdentifier(node.name) && checker.getSymbolAtLocation(node.name);
    if (symbol && reassigned.has(symbol) && records.has(own)) records.get(own).rebound = true;
  }
  findCalls(source, undefined);
  return out;
}

if (require.main === module) {
  const lines = require('node:readline').createInterface({ input: process.stdin, crlfDelay: Infinity });
  lines.on('line', (line) => {
    let answer;
    try {
      const request = JSON.parse(line);
      answer = analyze(request.path, request.content);
    } catch (error) {
      answer = { error: String(error?.message ?? error).slice(0, 500) };
    }
    process.stdout.write(JSON.stringify(answer) + '\n');
  });
}
module.exports = { analyze };
