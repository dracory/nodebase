# SQL String Format node

Type: `sqlstring-format`  
Category: `function`

Formats a SQL query string with values taken from message properties.

## Behavior

This node is registered as `sqlstring-format` and runs as part of a workflow. Its exact runtime behavior is implemented in `node.go`; this document summarizes the editor-facing purpose and configuration contract.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `query` | `string` |  | Query — SQL query with ? placeholders |
| `vars` | `string` |  | Vars — comma-separated msg property paths supplying the placeholder values |
| `outField` | `string` | `topic` | Result to — message property that receives the formatted query |

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `format.go` contains the sqlstring-style placeholder formatter.
- `editor.html` contains the editor integration.
- `node_test.go`, `format_test.go`, when present, contain behavioral tests.
