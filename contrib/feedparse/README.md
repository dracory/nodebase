# Feed Parse node

Type: `feedparse`  
Category: `network`

Polls an RSS/Atom feed and emits one message per new item.

## Behavior

This node is registered as `feedparse` and runs as part of a workflow. Its exact runtime behavior is implemented in `node.go`; this document summarizes the editor-facing purpose and configuration contract.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `url` | `string` |  | URL — feed URL to poll |
| `interval` | `number` | `15` | Interval (minutes) |
| `ignorefirst` | `boolean` | `false` | Ignore First |
| `sendarray` | `boolean` | `false` | Send Array |

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `feed.go` maps the established `gofeed` RSS/Atom parser into the Node-RED contrib wire shape.
- `editor.html` contains the editor integration.
- `feed_test.go`, when present, contains behavioral tests.
