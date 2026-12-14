# Digest node

Type: `digest`  
Category: `function`

Creates a hex hash digest of the message payload.

## Behavior

This node is registered as `digest` and runs as part of a workflow. Its exact runtime behavior is implemented in `node.go`; this document summarizes the editor-facing purpose and configuration contract.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `algorithm` | `string` | `MD5` | Algorithm — MD5, SHA1, SHA256, SHA384 or SHA512 |

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `editor.html` contains the editor integration.
- `node_test.go`, when present, contains behavioral tests.
