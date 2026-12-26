# 0003: The city interface

- Status: accepted and implemented on 2026-12-26
- Replaces: the dark-first palette and the left sidebar in the UI specification. The rest of that
  specification still applies.

## Decision

The dashboard is bright, and its main picture of a repository is a city. A building is a folder, its
height is the number of lines, and its colour is the number of folders that use it. Selecting a
building sinks the unrelated ones and draws arcs to the related ones.

## Rules

1. **Everything drawn is data.** Height, colour and arcs come from the index. Only the trees and clouds
   are decoration.
2. **A solid arc needs an import or a confirmed call.** A link with only probable calls is a guess. It is
   dotted, hidden at first, and its number is always shown.
3. **A ripple says where to look, not what breaks.** It works on whole folders, so it reaches further than
   the impact report. When it finds nothing, it says that this does not mean safe.
4. **Animation explains a change** and stops for visitors who ask their system for reduced motion.
5. **The panel beside the city lists the same links as text**, for keyboards, screen readers and folders
   that are not drawn.

6. **Inside a building, the same rules apply to files.** Colour counts users in the whole repository, and
   users outside the folder are named in the panel because they are not drawn. A Go import is no
   evidence for a link to a single file, because it names a package.

## Why folders and not symbols

A repository has thousands of symbols, and nobody can read a picture of them. It has tens of folders. Only
the 49 largest are drawn. Going
inside a folder shows its files, and selecting a file lists its symbols.

## Why guesses are hidden

In RepoMind's own code, 13 probable calls say that the store uses the scanner. They are database rows whose
method is also called `Scan`. One wrong solid arc would make every other arc doubtful.
