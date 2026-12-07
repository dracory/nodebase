# PDF Merge node

Type: `pdf-merge`
Category: `Document`

Merges an ordered array of PDF byte items into a single PDF document, preserving input order exactly.

## Behavior

This node is registered as `pdf-merge` in the opt-in `pdfs` pack. It reads an ordered array of PDF binary items from the configured input property, validates every item with the shared `pdfio` guards (non-empty, size limit, `%PDF-` magic bytes), merges them in order with pdfcpu, and replaces `msg.payload` with the merged PDF bytes.

Accepted input forms:

- `[]any` / `[]interface{}` whose items are `[]byte` or `string`
- `[][]byte`
- `[]string`

Output metadata is stamped with `pdfio.StampPDFFile`:

```json
{
  "filename": "merged.pdf",
  "file": {
    "suggestedName": "merged.pdf",
    "contentType": "application/pdf",
    "size": 12345
  },
  "pdf": {
    "inputCount": 3,
    "pageCount": 3
  }
}
```

The `pdf` summary reports the number of merged inputs and, where available, the merged page count. The suggested file name is the deterministic default `merged.pdf`.

Missing input, non-array input, empty arrays, corrupt or non-PDF items, oversized items, and invalid node configuration are node errors. Per-item validation errors identify the failing index (for example `payload[1]`).

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `property` | `string` | `payload` | Input Property — Message property containing an ordered array of PDF binary items (`payload`, `payload.*` or `msg.*`). |
| `maxBytes` | `integer` | `26214400` | Max Input Bytes Per Item — Maximum accepted size in bytes per input item. Defaults to 25 MiB. |

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `editor.html` contains the editor integration.
- `node_test.go` contains behavioral tests.
- Shared input guards and metadata stamping live in `../pdfio`.
- Merging uses pdfcpu's in-memory `api.MergeRaw` with an offline configuration; no files are written to disk.
