import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Deque;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import org.eclipse.jdt.core.JavaCore;
import org.eclipse.jdt.core.compiler.IProblem;
import org.eclipse.jdt.core.dom.*;

/**
 * Reads one file with the Eclipse compiler. Only this file and the Java
 * library are known, so a type from another file is described by the names it
 * could have, in the order in which Java looks them up. The resolver of
 * RepoMind picks the one that exists.
 *
 * <p>A receiver is written as types|steps|functions. Types are the possible
 * names, steps are method calls that lead from there to the receiver, and
 * functions are static imports to try last.
 */
final class Analyzer extends ASTVisitor {
    private final String path;
    private final String content;
    private CompilationUnit unit;
    private String pkg = "";
    private final Map<String, String> imports = new HashMap<>();
    private final List<String> onDemand = new ArrayList<>();
    private final Map<String, List<String>> staticImports = new HashMap<>();
    private final List<String> staticOnDemand = new ArrayList<>();

    private record Scope(String name, boolean type) {}

    private final Deque<Scope> scopes = new ArrayDeque<>();
    private final Map<ASTNode, String> names = new HashMap<>();
    private final Map<String, Integer> anonymous = new HashMap<>();
    private final Json symbols = new Json().open('[');
    private final Json importList = new Json().open('[');
    private final Json calls = new Json().open('[');

    Analyzer(String path, String content) {
        this.path = path;
        this.content = content;
    }

    Json run() {
        ASTParser parser = ASTParser.newParser(AST.getJLSLatest());
        parser.setKind(ASTParser.K_COMPILATION_UNIT);
        parser.setSource(content.toCharArray());
        parser.setUnitName("/" + path);
        parser.setEnvironment(new String[0], new String[0], null, true);
        parser.setResolveBindings(true);
        parser.setBindingsRecovery(true);
        Map<String, String> options = JavaCore.getOptions();
        JavaCore.setComplianceOptions(JavaCore.latestSupportedJavaVersion(), options);
        options.put(JavaCore.COMPILER_DOC_COMMENT_SUPPORT, JavaCore.ENABLED);
        parser.setCompilerOptions(options);
        unit = (CompilationUnit) parser.createAST(null);
        for (IProblem p : unit.getProblems()) {
            if (p.isError() && (p.getID() & IProblem.Syntax) != 0) {
                throw new IllegalArgumentException("line " + p.getSourceLineNumber() + ": " + p.getMessage());
            }
        }
        if (unit.getPackage() != null) pkg = unit.getPackage().getName().getFullyQualifiedName();
        for (Object o : unit.imports()) readImport((ImportDeclaration) o);
        unit.accept(this);
        return new Json().open('{').key("symbols").attach(symbols.close(']')).key("imports").attach(importList.close(']'))
            .key("calls").attach(calls.close(']')).close('}');
    }

    private void readImport(ImportDeclaration node) {
        String name = node.getName().getFullyQualifiedName();
        importList.raw(new Json().open('{').put("raw_path", name).put("imported_name", node.isOnDemand() ? "*" : "").put("line", line(node.getStartPosition())).close('}'));
        String last = name.substring(name.lastIndexOf('.') + 1);
        if (!node.isStatic()) {
            if (node.isOnDemand()) onDemand.add(name);
            else imports.put(last, name);
        } else if (node.isOnDemand()) staticOnDemand.add(name);
        else {
            staticImports.computeIfAbsent(last, k -> new ArrayList<>()).add(name.substring(0, name.lastIndexOf('.')));
            imports.putIfAbsent(last, name); // It may name a nested type.
        }
    }

    private int line(int position) {
        return Math.max(1, unit.getLineNumber(position));
    }

    // --- Types -------------------------------------------------------------

    /** The names that a type may have, most likely first, joined by commas. */
    private String candidates(String name) {
        int dot = name.indexOf('.');
        String first = dot < 0 ? name : name.substring(0, dot);
        String rest = dot < 0 ? "" : name.substring(dot);
        Set<String> out = new LinkedHashSet<>();
        String exact = imports.get(first);
        if (exact != null) return exact + rest;
        // A nested type of an enclosing one, which may also be inherited.
        for (Scope s : scopes) if (s.type) out.add(s.name + "." + name);
        out.add(pkg.isEmpty() ? name : pkg + "." + name);
        for (String p : onDemand) out.add(p + "." + name);
        if (dot >= 0) out.add(name);
        return String.join(",", out);
    }

    private String typeRef(ITypeBinding type) {
        if (type == null || type.isPrimitive() || type.isArray() || type.isNullType()) return "";
        type = type.getErasure();
        if (!known(type)) return candidates(plain(type.getName()));
        ASTNode declared = unit.findDeclaringNode(type.getKey());
        if (declared instanceof AnonymousClassDeclaration a) return names.getOrDefault(a, "");
        if (declared != null && names.containsKey(declared)) return names.get(declared);
        String name = type.getQualifiedName();
        return name.isEmpty() ? "" : plain(name);
    }

    private static String plain(String name) {
        int generic = name.indexOf('<');
        return generic < 0 ? name : name.substring(0, generic);
    }

    private static boolean known(ITypeBinding type) {
        // A List of an unknown type is a known type itself.
        return type != null && !(type.isParameterizedType() ? type.getTypeDeclaration() : type).isRecovered();
    }

    private static String simple(ITypeBinding type) {
        if (type == null) return "";
        return type.isNullType() ? "null" : plain(type.getErasure().getName());
    }

    // --- Declarations ------------------------------------------------------

    private String owner() {
        return scopes.isEmpty() ? pkg : scopes.peek().name;
    }

    private String declare(ASTNode node, String kind, String name, Javadoc doc, ASTNode body, List<String> bases, Json extra) {
        String own = owner().isEmpty() ? name : owner() + "." + name;
        names.put(node, own);
        int start = start(node);
        int last = node.getStartPosition() + node.getLength() - 1;
        int end = body == null ? last + 1 : body.getStartPosition();
        if (body == null) {
            int brace = content.indexOf('{', start);
            if (kind.equals("class") || kind.equals("interface") || kind.equals("enum")) end = brace > 0 && brace < end ? brace : end;
        }
        String signature = content.substring(start, Math.max(start, end)).replaceAll("\\s+", " ").trim();
        Json symbol = new Json().open('{').put("kind", kind).put("name", name).put("qualified_name", own)
            .put("parent_qualified_name", scopes.isEmpty() ? "" : owner()).put("start_line", line(start)).put("end_line", line(last))
            .put("signature", signature.substring(0, Math.min(300, signature.length()))).put("doc", text(doc)).put("bases", bases);
        if (extra != null) symbol.merge(extra);
        symbols.raw(symbol.close('}'));
        return own;
    }

    private String text(Javadoc doc) {
        if (doc == null) return "";
        String raw = content.substring(doc.getStartPosition(), doc.getStartPosition() + doc.getLength());
        String clean = raw.replaceAll("^/\\*\\*|\\*/$", "").replaceAll("(?m)^\\s*\\* ?", "").replaceAll("(?s)\\n\\s*@\\w.*", "")
            .replaceAll("\\{@\\w+ ([^}]*)\\}", "$1").replaceAll("<[^>]{1,40}>", "").trim();
        return clean.substring(0, Math.min(2000, clean.length()));
    }

    private void enter(String name, boolean type) {
        scopes.push(new Scope(name, type));
    }

    private List<String> bases(Type parent, List<?> interfaces) {
        List<String> out = new ArrayList<>();
        if (parent != null) out.add(typeRef(parent));
        for (Object t : interfaces) out.add(typeRef((Type) t));
        return out;
    }

    private String typeRef(Type type) {
        ITypeBinding binding = type.resolveBinding();
        if (known(binding)) return typeRef(binding);
        while (type instanceof ParameterizedType p) type = p.getType();
        if (type.isArrayType() || type.isPrimitiveType()) return "";
        if (type instanceof SimpleType s) return candidates(s.getName().getFullyQualifiedName());
        if (type instanceof QualifiedType q) return candidates(plain(q.toString()));
        return type instanceof NameQualifiedType n ? candidates(n.getQualifier() + "." + n.getName()) : "";
    }

    private boolean type(AbstractTypeDeclaration node, String kind, List<String> bases) {
        enter(declare(node, kind, node.getName().getIdentifier(), node.getJavadoc(), null, bases, null), true);
        return true;
    }

    @Override public boolean visit(TypeDeclaration node) {
        List<String> bases = bases(node.getSuperclassType(), node.superInterfaceTypes());
        return type(node, node.isInterface() ? "interface" : "class", bases);
    }

    @Override public boolean visit(RecordDeclaration node) {
        return type(node, "class", bases(null, node.superInterfaceTypes()));
    }

    @Override public boolean visit(EnumDeclaration node) {
        return type(node, "enum", bases(null, node.superInterfaceTypes()));
    }

    @Override public boolean visit(AnnotationTypeDeclaration node) {
        return type(node, "interface", List.of());
    }

    @Override public boolean visit(AnonymousClassDeclaration node) {
        String base = "";
        String name = "anonymous";
        if (node.getParent() instanceof ClassInstanceCreation c) {
            base = typeRef(c.getType());
            name = plain(c.getType().toString());
            name = name.substring(name.lastIndexOf('.') + 1);
        } else if (node.getParent() instanceof EnumConstantDeclaration c) {
            name = c.getName().getIdentifier();
            base = owner();
        }
        int number = anonymous.merge(owner() + "." + name, 1, Integer::sum);
        enter(declare(node, "class", name + "$" + number, null, null, base.isEmpty() ? List.of() : List.of(base), null), true);
        return true;
    }

    @Override public boolean visit(MethodDeclaration node) {
        List<String> params = new ArrayList<>();
        for (Object o : node.parameters()) {
            SingleVariableDeclaration p = (SingleVariableDeclaration) o;
            IVariableBinding v = p.resolveBinding();
            String type = v != null && known(v.getType()) ? simple(v.getType()) : plain(p.getType().toString());
            type = type.substring(type.lastIndexOf('.') + 1);
            // A type parameter stands for any type within its bound.
            ITypeBinding element = v == null || v.getType() == null ? null : v.getType().isArray() ? v.getType().getElementType() : v.getType();
            if (element != null && element.isTypeVariable()) {
                String bound = simple(element);
                type = "?" + (bound.equals("Object") ? "" : bound) + "[]".repeat(v.getType().getDimensions());
            }
            // Java also compares what is between < and >. The mark says so.
            Type written = p.getType() instanceof ArrayType a ? a.getElementType() : p.getType();
            if (written instanceof ParameterizedType g && g.typeArguments().stream().anyMatch(x -> !(x instanceof WildcardType w && w.getBound() == null))) {
                int brackets = type.indexOf('[');
                type = brackets < 0 ? type + "<" : type.substring(0, brackets) + "<" + type.substring(brackets);
            }
            if (p.isVarargs()) type = (type.endsWith("[]") ? type.substring(0, type.length() - 2) : type) + "...";
            params.add(type);
        }
        Json extra = new Json().put("params", params).put("static", Modifier.isStatic(node.getModifiers()));
        boolean isInterface = node.getParent() instanceof TypeDeclaration t && t.isInterface() || node.getParent() instanceof AnnotationTypeDeclaration;
        extra.put("access", Modifier.isPrivate(node.getModifiers()) ? "private" : isInterface || (node.getModifiers() & (Modifier.PUBLIC | Modifier.PROTECTED)) != 0 ? "" : "package");
        extra.put("abstract", node.getBody() == null && (isInterface || Modifier.isAbstract(node.getModifiers())));
        if (node.isCompactConstructor() && node.getParent() instanceof RecordDeclaration r) {
            for (Object o : r.recordComponents()) params.add(plain(((SingleVariableDeclaration) o).getType().toString()));
            extra = new Json().put("params", params);
        }
        Type result = node.getReturnType2();
        if (result != null && (result.resolveBinding() == null || !result.resolveBinding().isTypeVariable())) {
            // For a List of something, the resolver also needs the something.
            StringBuilder ref = new StringBuilder(typeRef(result));
            if (result instanceof ParameterizedType p) for (Object a : p.typeArguments()) ref.append(';').append(typeRef(bound((Type) a)));
            extra.put("returns", ref.toString());
        }
        enter(declare(node, "method", node.getName().getIdentifier(), node.getJavadoc(), node.getBody(), List.of(), extra), false);
        return true;
    }

    @Override public void endVisit(TypeDeclaration node) { scopes.pop(); }
    @Override public void endVisit(RecordDeclaration node) { scopes.pop(); }
    @Override public void endVisit(EnumDeclaration node) { scopes.pop(); }
    @Override public void endVisit(AnnotationTypeDeclaration node) { scopes.pop(); }
    @Override public void endVisit(AnonymousClassDeclaration node) { scopes.pop(); }
    @Override public void endVisit(MethodDeclaration node) { scopes.pop(); }

    // --- Calls -------------------------------------------------------------

    private void call(ASTNode at, String callee, String binding, String hint, List<?> arguments, IMethodBinding exact) {
        List<String> args = new ArrayList<>();
        boolean all = true;
        for (Object a : arguments) {
            ITypeBinding t = ((Expression) a).resolveTypeBinding();
            String type = argument((Expression) a);
            args.add(type);
            all = all && !type.isEmpty() && !type.equals("->") && known(t);
        }
        int target = 0;
        if (all && exact != null && comparable(exact) && unit.findDeclaringNode(exact.getMethodDeclaration()) instanceof MethodDeclaration d) target = line(start(d));
        int position = at.getStartPosition();
        calls.raw(new Json().open('{').put("callee", callee.length() > 200 ? callee.substring(callee.length() - 200) : callee)
            .put("local", callee.indexOf('.') < 0).put("line", line(position)).put("col", unit.getColumnNumber(position) + 1)
            .put("binding", binding).put("hint", hint).put("enclosing_qn", scopes.isEmpty() ? "" : owner()).put("args", args)
            .put("target_line", target).close('}'));
    }

    /** Where a declaration starts, without the comments before it. */
    private static int start(ASTNode node) {
        int first = Integer.MAX_VALUE;
        for (Object o : node.structuralPropertiesForType()) {
            Object value = node.getStructuralProperty((StructuralPropertyDescriptor) o);
            for (Object child : value instanceof List<?> list ? list : value == null ? List.of() : List.of(value)) {
                if (child instanceof ASTNode c && !(c instanceof Javadoc)) first = Math.min(first, c.getStartPosition());
            }
        }
        // Without modifiers, the keyword of a type is just before its name.
        return first == Integer.MAX_VALUE || !(node instanceof BodyDeclaration) ? node.getStartPosition() : first;
    }

    private String enclosingTypes() {
        List<String> out = new ArrayList<>();
        for (Scope s : scopes) if (s.type) out.add(s.name);
        return String.join(",", out);
    }

    private String enclosingType() {
        for (Scope s : scopes) if (s.type) return s.name;
        return "";
    }

    /** Whether every overload uses types that are known in this file. */
    private static boolean comparable(IMethodBinding method) {
        for (IMethodBinding m : method.getDeclaringClass().getDeclaredMethods()) {
            if (!m.getName().equals(method.getName())) continue;
            for (ITypeBinding p : m.getParameterTypes()) if (!known(p.isArray() ? p.getElementType() : p)) return false;
        }
        return true;
    }

    /**
     * Describes an argument as name;supertypes;reference. Supertypes are given
     * when all are known, and the reference when the resolver has to find them.
     */
    private String argument(Expression e) {
        e = strip(e);
        if (e instanceof LambdaExpression || e instanceof MethodReference) return "->";
        ITypeBinding t = e.resolveTypeBinding();
        if (t == null) return "";
        if (t.isNullType() || t.isPrimitive()) return simple(t);
        ITypeBinding element = t.isArray() ? t.getElementType() : t;
        String brackets = "[]".repeat(t.getDimensions());
        if (element.isPrimitive()) return simple(t);
        if (element.isTypeVariable()) return "?" + brackets + ";" + String.join(",", supertypes(element)) + ";";
        if (simple(element).equals("Object") && brackets.isEmpty() && !surelyObject(e)) return "";
        if (!known(element) || element.isFromSource()) return simple(element) + brackets + ";;" + typeRef(element);
        return simple(element) + brackets + ";" + String.join(",", supertypes(element)) + ";";
    }

    /** The compiler also reports Object when it knows nothing. */
    private static boolean surelyObject(Expression e) {
        if (e instanceof CastExpression || e instanceof ClassInstanceCreation || e instanceof ArrayAccess) return true;
        if (variable(e) instanceof IVariableBinding v) {
            ASTNode d = v.getVariableDeclaration() == null ? null : ((CompilationUnit) e.getRoot()).findDeclaringNode(v);
            Type type = d instanceof SingleVariableDeclaration s ? s.getType()
                : d != null && d.getParent() instanceof FieldDeclaration f ? f.getType()
                : d != null && d.getParent() instanceof VariableDeclarationStatement s ? s.getType() : null;
            return type != null && !type.isVar();
        }
        if (e instanceof MethodInvocation m && m.resolveMethodBinding() != null) {
            return m.resolveMethodBinding().getMethodDeclaration().getReturnType().getQualifiedName().equals("java.lang.Object");
        }
        return false;
    }

    private static Set<String> supertypes(ITypeBinding type) {
        Set<String> out = new LinkedHashSet<>();
        Deque<ITypeBinding> todo = new ArrayDeque<>(List.of(type));
        while (!todo.isEmpty()) {
            ITypeBinding t = todo.poll();
            if (!t.isTypeVariable() && !out.add(simple(t))) continue;
            if (t.isTypeVariable()) for (ITypeBinding b : t.getTypeBounds()) todo.add(b);
            if (t.getSuperclass() != null) todo.add(t.getSuperclass());
            for (ITypeBinding i : t.getInterfaces()) todo.add(i);
        }
        out.add("Object");
        return out;
    }

    private static boolean fromLibrary(IMethodBinding m) {
        return m != null && m.getDeclaringClass() != null && !m.getDeclaringClass().isFromSource() && !m.getDeclaringClass().isRecovered();
    }

    @Override public boolean visit(MethodInvocation node) {
        String name = node.getName().getIdentifier();
        IMethodBinding method = node.resolveMethodBinding();
        Expression receiver = strip(node.getExpression());
        if (receiver == null) {
            List<String> functions = new ArrayList<>(staticImports.getOrDefault(name, List.of()));
            functions.addAll(staticOnDemand);
            if (fromLibrary(method)) call(node.getName(), name, "builtin", "", node.arguments(), null);
            else call(node.getName(), name, "self", enclosingTypes() + "||" + String.join(",", functions), node.arguments(), method);
            return true;
        }
        String callee = text(receiver) + "." + name;
        if (receiver instanceof ThisExpression t) {
            call(node.getName(), callee, fromLibrary(method) ? "builtin" : "self", (t.getQualifier() == null ? enclosingType() : typeRef(t.resolveTypeBinding())) + "||", node.arguments(), method);
        } else if (fromLibrary(method)) {
            call(node.getName(), callee, "builtin", "", node.arguments(), null);
        } else {
            String[] found = receiver(receiver);
            call(node.getName(), callee, found[0], found[1], node.arguments(), method);
        }
        return true;
    }

    /** The binding and the hint for a receiver. */
    private String[] receiver(Expression e) {
        e = strip(e);
        if (e instanceof Name n) {
            IBinding b = n.resolveBinding();
            if (b instanceof ITypeBinding t) return new String[] {"package", typeRef(t) + "||"};
            if (!(b instanceof IVariableBinding)) {
                // Without a variable of this name it is a type, unless a parent
                // class in another file has such a field.
                String text = n.getFullyQualifiedName();
                String last = text.substring(text.lastIndexOf('.') + 1);
                if (Character.isUpperCase(last.charAt(0))) return new String[] {"package", candidates(text) + "||"};
                return new String[] {"value", ""};
            }
        }
        ITypeBinding type = e.resolveTypeBinding();
        if (e instanceof Name n && n.resolveBinding() instanceof IVariableBinding v && unit.findDeclaringNode(v) instanceof VariableDeclarationFragment d && d.getInitializer() != null) {
            boolean fixed = Modifier.isFinal(v.getModifiers()) || !v.isField() && v.isEffectivelyFinal();
            Expression made = strip(d.getInitializer());
            if (fixed && made instanceof ClassInstanceCreation c && c.getAnonymousClassDeclaration() == null) return receiver(made);
            if (d.getParent() instanceof VariableDeclarationStatement s && s.getType().isVar()) {
                String[] found = receiver(made);
                return found[0].equals("instance") ? new String[] {"typed", found[1]} : found[0].equals("package") ? new String[] {"value", ""} : found;
            }
        }
        if (e instanceof MethodInvocation m && m.getExpression() != null && (type == null || simple(type).equals("Object"))) {
            String element = element(m);
            if (!element.isEmpty()) return new String[] {"typed", element + "||"};
        }
        if (type != null && !type.isTypeVariable()) {
            String ref = typeRef(type);
            // The method is not one of Object, so this type is only a stand-in.
            if (ref.equals("java.lang.Object")) ref = "";
            return ref.isEmpty() ? new String[] {"value", ""} : new String[] {e instanceof ClassInstanceCreation ? "instance" : "typed", ref + "||"};
        }
        if (type != null) return type.getErasure().getQualifiedName().equals("java.lang.Object") ? new String[] {"value", ""} : new String[] {"typed", typeRef(type) + "||"};
        if (e instanceof MethodInvocation m) {
            // The method is in another file, so its result type is found later.
            String step = m.getName().getIdentifier() + "/" + m.arguments().size();
            if (m.getExpression() == null || strip(m.getExpression()) instanceof ThisExpression) return new String[] {"typed", enclosingTypes() + "|" + step + "|"};
            String[] inner = receiver(m.getExpression());
            if (inner[1].isEmpty()) return inner;
            if (inner[1].startsWith("java.")) return new String[] {"value", ""};
            String[] parts = inner[1].split("\\|", -1);
            return new String[] {"typed", parts[0] + "|" + (parts[1].isEmpty() ? step : parts[1] + "," + step) + "|"};
        }
        return new String[] {"value", ""};
    }

    /**
     * The type that a call such as orders.get(0) returns when orders is a
     * List of a class from another file. The library says that the result is
     * its first type parameter, and the declaration of the variable names it.
     */
    private String element(MethodInvocation call) {
        if (!(strip(call.getExpression()) instanceof Expression e) || !(variable(e) instanceof IVariableBinding v)) return "";
        ASTNode declared = unit.findDeclaringNode(v);
        Type type = declared instanceof SingleVariableDeclaration d ? d.getType()
            : declared != null && declared.getParent() instanceof FieldDeclaration f ? f.getType()
            : declared != null && declared.getParent() instanceof VariableDeclarationStatement s ? s.getType() : null;
        ITypeBinding library = e.resolveTypeBinding();
        if (!(type instanceof ParameterizedType p) || !known(library)) return "";
        library = library.getTypeDeclaration();
        String found = "";
        for (IMethodBinding m : library.getDeclaredMethods()) {
            if (!m.getName().equals(call.getName().getIdentifier()) || m.getParameterTypes().length != call.arguments().size()) continue;
            String result = "";
            ITypeBinding[] parameters = library.getTypeParameters();
            for (int i = 0; i < parameters.length && i < p.typeArguments().size(); i++) {
                if (parameters[i].isEqualTo(m.getReturnType())) result = typeRef(bound((Type) p.typeArguments().get(i)));
            }
            if (result.isEmpty() || !found.isEmpty() && !found.equals(result)) return "";
            found = result;
        }
        return found;
    }

    private static Type bound(Type type) {
        return type instanceof WildcardType w && w.getBound() != null && w.isUpperBound() ? w.getBound() : type;
    }

    private static IBinding variable(Expression e) {
        return e instanceof Name n ? n.resolveBinding() : e instanceof FieldAccess f ? f.resolveFieldBinding() : null;
    }

    private static Expression strip(Expression e) {
        while (e instanceof ParenthesizedExpression p) e = p.getExpression();
        return e;
    }

    private static String text(Expression e) {
        e = strip(e);
        if (e instanceof Name n) return n.getFullyQualifiedName();
        if (e instanceof ThisExpression) return "this";
        if (e instanceof FieldAccess f) return text(f.getExpression()) + "." + f.getName().getIdentifier();
        return "()";
    }

    @Override public boolean visit(SuperMethodInvocation node) {
        IMethodBinding method = node.resolveMethodBinding();
        String type = node.getQualifier() == null ? enclosingType() : candidates(node.getQualifier().getFullyQualifiedName());
        call(node.getName(), "super." + node.getName().getIdentifier(), fromLibrary(method) ? "builtin" : "super", type + "||", node.arguments(), method);
        return true;
    }

    @Override public boolean visit(ClassInstanceCreation node) {
        String ref = typeRef(node.getType());
        String name = plain(node.getType().toString());
        call(node.getType(), name, "direct", ref + "||", node.arguments(), node.getAnonymousClassDeclaration() == null ? node.resolveConstructorBinding() : null);
        return true;
    }

    @Override public boolean visit(EnumConstantDeclaration node) {
        call(node.getName(), node.getName().getIdentifier(), "direct", enclosingType() + "|this|", node.arguments(), node.getAnonymousClassDeclaration() == null ? node.resolveConstructorBinding() : null);
        return true;
    }

    @Override public boolean visit(ConstructorInvocation node) {
        call(node, "this", "direct", enclosingType() + "|this|", node.arguments(), node.resolveConstructorBinding());
        return true;
    }

    @Override public boolean visit(SuperConstructorInvocation node) {
        call(node, "super", fromLibrary(node.resolveConstructorBinding()) ? "builtin" : "super", enclosingType() + "|super|", node.arguments(), node.resolveConstructorBinding());
        return true;
    }
}
