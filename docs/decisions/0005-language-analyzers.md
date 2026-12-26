# 0005: One real parser for each language

- Status: accepted and implemented on 2026-12-26

## Decision

Each language is read by its own compiler or by an established parser, as a library: Go's parser and type checker,
Python's `ast`, the TypeScript compiler, the Eclipse compiler for Java, Clang for C and C++, and
rust-analyzer's parser for Rust. All give the same kind of answer, and the resolver links files afterwards.

## Rules

1. **Reading only.** Nothing builds a project, installs its packages or runs its plugins, macros or build scripts. This is why
   only the parser of rust-analyzer is used: the full program runs build scripts.
2. **One file at a time.** A result depends on the file alone, so it can be cached. C and C++ are the exception: a file is read
   with its headers, and they are part of the cache key.
3. **The programs live in the analyzer image**, which has no network and no secrets.
4. **A missing program is an error for each file.** There is no simpler parser to fall back to.
5. **Accuracy is measured again** after a change, against a compiler where possible.

## Consequences

- The analyzer image is 850 MB. The `app` image does not change.
- Code that does not build can still be read. What only a build knows, such as compiler flags or generated code, is
  missing.
- Rust has no type information, so more of its calls stay unresolved.
- The Eclipse compiler is version 3.47.0, because 3.48.0 needs a newer Java than the one in the image.
