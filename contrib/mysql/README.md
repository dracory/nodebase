# MySQL node (legacy contrib compat)

Type: `mysql`, `MySQLdatabase`  
Category: `storage`

LEGACY contrib compatibility port of `node-red-node-mysql`. It runs
`msg.topic` as a SQL query with `msg.payload` as bind values (positional
`?` or `:named`) and replaces the payload with the result rows.

This is **not** a strategic node: the `db` node (neat DSN, multi-driver,
static config SQL) is the recommended path for new flows. This package
exists only so imported legacy flows keep working — do not extend it.

## Behavior

This node is registered as `mysql` (query) and `MySQLdatabase` (config)
and runs as part of a workflow. Its exact runtime behavior is implemented
in `node.go`; this document summarizes the editor-facing purpose and
configuration contract.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `host` | `string` |  | Host |
| `port` | `string` |  | Port |
| `db` | `string` |  | Database |
| `tz` | `string` |  | Timezone |
| `charset` | `string` |  | Charset |
| `user` | `string` |  | User (credential) |
| `password` | `string` |  | Password (credential) |
| `mydb` | `string` |  | MySQL Config (legacy) — id of a MySQLdatabase config node; used only when inline fields are empty |

Credentials resolve only through the node credential store; there is
deliberately no env-var credential fallback.

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `editor.html` contains the editor integration.
- `node_test.go`, when present, contains behavioral tests.
