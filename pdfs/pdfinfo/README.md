# PDF Info node

Type: `pdf-info`  
Category: `Document`

Extracts a machine-readable summary of a PDF document.

## Behavior

This node is registered as `pdf-info` in the opt-in `pdfs` pack. It reads PDF bytes from the configured input property, runs pdfcpu's info extraction, and replaces `msg.payload` with a summary object containing version, page count, metadata, dimensions, encryption/permissions, forms, signatures, attachments, bookmarks, and related structural flags.

Missing input, non-binary input, oversized input, non-PDF input, and unreadable PDFs are node errors.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `property` | `string` | `payload` | Input Property — Message property containing PDF bytes (`payload`, `payload.*` or `msg.*`). |
| `maxBytes` | `integer` | `26214400` | Max Input Bytes — Maximum accepted input size in bytes. Defaults to 25 MiB. |

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `editor.html` contains the editor integration.
- `node_test.go` contains behavioral tests.
- Shared input guards live in `../pdfio`.
