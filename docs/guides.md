# Using RepoMind

Start the server with the guide for [Linux](DEPLOYMENT-LINUX.md) or [Windows](DEPLOYMENT-WINDOWS.md).

## Add and index a repository

With [GitHub connected](GITHUB.md), choose one of your repositories or paste the address of a public one,
then a branch or commit. The branch on a repository's card switches to another one. The current city stays
until the new one is ready.

For a repository on the server's disk, enter its path as the server sees it, for example
`/repos/my-project`. With accounts, only the first account can do this, under **This computer**. The button
in the top bar shows progress.

- **Re-index** analyses the files that changed.
- **Rebuild** analyses every file.
- Removing a repository deletes RepoMind's records. Your files are never changed.

Skipped: symbolic links, empty files, files over 2 MB, hidden directories, and directories such as
`vendor`, `node_modules`, `venv`, `dist` and `build`.

## Find a symbol

Press **Ctrl+K** (or **Cmd+K**) anywhere, or open **Symbols**. Search matches names, signatures
and comments. A symbol page shows its callers, callees and imports, each with its confidence.

## Explore the city

Each building is a folder. Taller means more lines of code, and the colour shows how many folders use it.
Point at a building to see its connections, or select it:

- **Orange** buildings use the selected one. **Blue** ones are used by it. The others sink.
- The dots on an arc travel the way a change spreads.
- Select an arc, or a name in the panel, to see the imports and calls behind it.
- **Show the ripple of a change** follows the links step by step. It shows where to look, not what will
  break; use impact analysis for exact functions.
- Dotted arcs are guesses and can be wrong. They are hidden until you include them.

**Go inside**, or a double-click, opens a building. Each building is then a file of that folder. Select one to
see its functions, the first sentence of their comments, and how often they are called.

**Escape** goes one step back, up to the whole city.

## Read the graph

Choose a focus symbol and a depth. Solid blue lines are confirmed calls, dashed amber lines are probable
ones. Green lines with an open arrow point to the type that is extended or implemented. Without a focus symbol, the graph shows the most connected symbols.

## Analyse impact

Pick the symbol you plan to change. **Callers affected** shows who depends on it, **Dependencies** shows
what it relies on. Read the whole report:

1. The notice at the top states the outcome and what the analysis cannot see.
2. **Direct callers** and **Transitive impact** are confirmed, with the path to each.
3. **Runs when a file loads** lists calls outside any function.
4. **Calls that may reach this** could not be resolved. Check them by hand.
5. **Probable paths** depend on at least one likely match.
6. **Related tests** are the tests from which calls lead to the symbol. Run the nearest first.

"No callers detected" does not mean that the change is safe.

## See what a change touches

Save your edits, choose **Re-index**, and open **Changes**. It compares your files with the last commit, also before you
commit them. Choose an older commit on the left to include everything since then.

Read it from left to right: changed files, the functions in them, the code that uses those, and the tests that lead to
them. The yellow box says what is missing from the answer. The arrow next to a file shows which files often changed in the
same commits, which is a habit and no proof that they depend on each other.

For a repository on GitHub, the indexed commit is compared with an earlier one.

## Prepare context for an AI agent

Open **Context**, describe the task, choose a size and press **Pack the context**. **Copy for an agent** puts the result on the clipboard.

- Use words that could be in the code. The list of words shows which were found.
- If you know a function that matters, choose it under **Start from**.
- Read **What is missing** before you rely on the pack.

[Search by meaning](MEANING.md) can also find code that uses other words. It is off, because it sends code to another company.

## Use the API

`openapi.yaml` describes every endpoint. These examples work on a server without accounts; there are no API
tokens yet.

```bash
api=http://localhost:8080/api/v1/repositories
json='Content-Type: application/json'

curl -X POST $api -H "$json" -d '{"provider":"local","path":"/repos/my-project"}'
curl -X POST $api/1/index -H "$json" -d '{"mode":"full"}'
curl $api/1/index-status
curl "$api/1/search?q=OpenStore"
curl -X POST $api/1/impact -H "$json" -d '{"symbol":"sym_...","direction":"downstream","depth":5}'
curl -X POST $api/1/changes -H "$json" -d '{"base":"main"}'
curl "$api/1/history?path=src/app.py"
curl -X POST $api/1/context -H "$json" -d '{"task":"Add rate limiting to the login","token_budget":8000}'
```

A symbol ID stays the same between runs while the symbol keeps its file, name and kind.

## When something is wrong

- **A job failed**: the message is on the repository card. The previous index is still available.
- **A file is missing**: check the list of skipped files above.
- **A caller is missing**: look at the unresolved calls in the impact report.
