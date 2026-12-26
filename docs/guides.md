# Using RepoMind

Start the server with the guide for [Linux](DEPLOYMENT-LINUX.md) or [Windows](DEPLOYMENT-WINDOWS.md).

## Add and index a repository

On the **Repositories** page, enter the path of a Git repository as the server sees it, for example
`/repos/my-project`, and choose **Add and index**. The button in the top bar shows progress.

- **Re-index** analyses the files that changed.
- **Full rebuild** analyses every file.
- Removing a repository deletes RepoMind's records. Your files are never changed.

Skipped: symbolic links, empty files, files over 2 MB, hidden directories, and directories such as
`vendor`, `node_modules`, `venv`, `dist` and `build`.

## Find a symbol

Press **Ctrl+K** (or **Cmd+K**) anywhere, or open **Symbols & search**. Search matches names, signatures
and comments. A symbol page shows its callers, callees and imports, each with its confidence.

## Read the graph

Choose a focus symbol and a depth. Solid blue lines are confirmed calls, dashed amber lines are probable
ones. Without a focus symbol, the graph shows the most connected symbols.

## Analyse impact

Pick the symbol you plan to change. **Callers affected** shows who depends on it, **Dependencies** shows
what it relies on. Read the whole report:

1. The notice at the top states the outcome and what the analysis cannot see.
2. **Direct callers** and **Transitive impact** are confirmed, with the path to each.
3. **Runs when a file loads** lists calls outside any function.
4. **Calls that may reach this** could not be resolved. Check them by hand.
5. **Probable paths** depend on at least one likely match.

"No callers detected" does not mean that the change is safe.

## Use the API

`openapi.yaml` describes every endpoint.

```bash
api=http://localhost:8080/api/v1/repositories
json='Content-Type: application/json'

curl -X POST $api -H "$json" -d '{"provider":"local","path":"/repos/my-project"}'
curl -X POST $api/1/index -H "$json" -d '{"mode":"full"}'
curl $api/1/index-status
curl "$api/1/search?q=OpenStore"
curl -X POST $api/1/impact -H "$json" -d '{"symbol":"sym_...","direction":"downstream","depth":5}'
```

A symbol ID stays the same between runs while the symbol keeps its file, name and kind.

## When something is wrong

- **A job failed**: the message is on the repository card. The previous index is still available.
- **A file is missing**: check the list of skipped files above.
- **A caller is missing**: look at the unresolved calls in the impact report.
