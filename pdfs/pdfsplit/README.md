# PDF Split node

Type: `pdf-split`
Category: `Document`

Splits one PDF binary payload into a sequence of independent valid PDF binary payloads.

## Behavior

The node reads PDF bytes from the configured input property, extracts the requested pages in memory with pdfcpu, and implements nodebase's `MessageExpander` contract. `Execute` performs validation and extraction, while `Expand` emits one cloned message per extracted PDF. Every output message has `msg.payload` set to a `[]byte` containing a complete PDF document; PDF bytes are never concatenated together.

In the default `pages` mode the node emits one single-page PDF for every input page, in input order. In `ranges` mode it emits one PDF for each configured range group.

## Range syntax

The `ranges` setting is a string used only in `ranges` mode. Separate range groups with semicolons or newlines. Each group produces one output PDF.

Inside a group, use a comma-separated positive, 1-based subset of pdfcpu page-selection syntax:

- `5`: page 5 only
- `1-3`: inclusive pages 1 through 3
- `4-`: page 4 through the final input page
- `even`: all even-numbered pages
- `odd`: all odd-numbered pages
- comma combinations such as `1-3,7` or `even,1`

Examples:

```text
1-3;5
```

```text
even
odd
```

Whitespace inside an expression is invalid, though whitespace immediately around a semicolon/newline-separated group is ignored. Empty `ranges`, empty groups (including leading, trailing, or consecutive delimiters), empty comma tokens, zero, reversed ranges, malformed expressions, negation (`!`/`n`), and pdfcpu `l` last-page forms are configuration errors.

Explicit page references beyond the input document's page count are input errors. They are never clipped, and requested pages are never silently skipped. A syntactically valid selection resolving to no pages, such as `even` for a one-page input, is also an error.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `property` | `string` | `payload` | Message property containing PDF bytes (`payload`, `payload.*` or `msg.*`). |
| `maxBytes` | `integer` | `26214400` | Maximum accepted input size in bytes. Zero selects the 25 MiB default; negative values are invalid. |
| `mode` | `string` | `pages` | `pages` emits one single-page PDF per input page; `ranges` emits one PDF per `ranges` group. |
| `ranges` | `string` | `""` | Semicolon- or newline-separated range groups used in `ranges` mode; see Range syntax. |

## Output metadata

Every output carries split/join-compatible metadata at `metadata["parts"]`:

- `id`: shared `parts-N` group identifier allocated with `nodebase.NextGroupSeq()`
- `type`: `array`, so a downstream join collects the independent PDF payloads as an ordered array suitable for PDF merge processing
- `index`: zero-based output index
- `count`: total output count

If the input message already has a `parts` frame, that frame is preserved unchanged under `parts.parts`, matching the nested-parts behavior of the generic split node.

PDF-specific details are available at `metadata["pdfSplit"]`:

- `mode`: `pages` or `ranges`
- `pageRange`: the selection expression for this output (a page number in `pages` mode)
- `pages`: exact selected page numbers in output order
- `startPage`: first selected page in output order
- `endPage`: last selected page in output order
- `pageCount`: number of pages in this output PDF
- `sourcePageCount`: number of pages in the input PDF
- `outputIndex`: zero-based output index

For comma selections, `startPage` and `endPage` describe output order and are not necessarily numeric minimum/maximum values.

## File metadata

Every output clone is stamped with `pdfio.StampPDFFile`: `metadata.filename` and `metadata.file` contain a deterministic unique suggested filename, content type `application/pdf`, and the correct byte size.

Filename forms are:

- single selected page: `split-page-0005.pdf`
- contiguous multi-page selection: `split-pages-0001-0003.pdf`
- non-contiguous comma selection: `split-output-0003-pages-2-4.pdf` (the first number is the one-based output index, followed by a filesystem-safe selection fragment)

If duplicate range groups would otherwise produce the same filename, a deterministic `-output-NNNN` suffix is added so every output filename is unique.

## Errors

Missing input, non-binary input, empty input, oversized input, non-PDF input, corrupt or unreadable PDFs (including inaccessible encrypted files), invalid mode/configuration, invalid range syntax, out-of-range selections, and empty resolved selections fail the node. Operational context cancellation and deadline errors are returned as node errors and remain inspectable with `errors.Is`. pdfcpu failures are wrapped with `pdf-split:` context. The node does not emit partial sequences when validation or extraction fails.

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `editor.html` contains the schema-rendered editor integration.
- `node_test.go` contains deterministic behavioral tests using locally generated gofpdf fixtures.
- Shared input guards, offline pdfcpu configuration, and file stamping live in `../pdfio`.
