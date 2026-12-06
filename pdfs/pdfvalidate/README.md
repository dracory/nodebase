# PDF Validate node

Type: `pdf-validate`  
Category: `Document`

Validates PDF bytes and reports a machine-readable result instead of failing the flow for corrupt input.

## Behavior

This node is registered as `pdf-validate` in the opt-in `pdfs` pack. It reads PDF bytes from the configured input property, runs pdfcpu validation in `strict` or `relaxed` mode, and replaces `msg.payload` with a result object:

```json
{
  "valid": true,
  "mode": "strict",
  "errors": [],
  "warnings": [],
  "pdfVersion": "1.7",
  "pageCount": 1
}
```

Corrupt or nonconforming PDFs produce `valid: false` with details in `errors`/`warnings`. Missing input, non-binary input, oversized input, non-PDF input, and invalid node configuration remain node errors.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `property` | `string` | `payload` | Input Property — Message property containing PDF bytes (`payload`, `payload.*` or `msg.*`). |
| `maxBytes` | `integer` | `26214400` | Max Input Bytes — Maximum accepted input size in bytes. Defaults to 25 MiB. |
| `mode` | `string` | `strict` | Validation Mode — `strict` enforces spec compliance; `relaxed` tolerates common real-world divergences. |

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `editor.html` contains the editor integration.
- `node_test.go` contains behavioral tests.
- Shared input guards live in `../pdfio`.
