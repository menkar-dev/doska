# Adding a dictionary

A dictionary is a small table the administrator edits: labels, custom fields, issue types.

| File | Content |
|---|---|
| `internal/issue/x.go` | the model, the input (`nil` keeps a value), the ports `XRepo` and `XTx` |
| `internal/issue/x_write.go` | create, update, order, delete: the rules and the order of refusals |
| `internal/issue/dictionary.go` | the steps all dictionaries share |
| `internal/store/x_repo.go` | the SQL |
| `internal/service/x.go` | rights (`RequireAdmin`) and the outward JSON |

Take from `dictionary.go`:

- `setName`, `setColor`, `setPos`, `setTo` to check a value and put it into the row;
- `nameOwner` to refuse a name another row has. If a row also answers to a key or aliases, compare all its words,
  as `typeWordsFree` does;
- `reorder` for a new order of keys;
- `archiveEvent` to choose the journal line: archived, restored or changed;
- `record` for every line of the settings journal.

What only one dictionary does stays in its own file. If a shared step would need a flag for the new dictionary, write
the step there instead. The order of refusals is part of the API: the golden files in `internal/web/testdata` hold it.
