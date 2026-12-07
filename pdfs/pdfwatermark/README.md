# PDF Watermark node

Type: `pdf-watermark`
Category: `Document`

Applies a text watermark or stamp to selected pages of PDF bytes in memory through pdfcpu.

## Behavior

This node is registered as `pdf-watermark` in the opt-in `pdfs` pack. It reads PDF bytes from the configured input property, applies Helvetica text either behind page content (`watermark`) or on top of page content (`stamp`), and writes PDF bytes to the configured output property. Standard file metadata (`msg.filename` and `msg.file`) is stamped, along with a small `msg.pdf` summary.

Version 1 intentionally supports text watermarks only. Image/PDF watermark inputs and raw pdfcpu descriptor strings are not exposed, so unsupported options cannot be silently ignored.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `operation` | `string` | `watermark` | `watermark` behind content or `stamp` on top of content. |
| `property` | `string` | `payload` | Input property containing PDF bytes. |
| `outputProperty` | `string` | `payload` | Output property receiving watermarked PDF bytes. |
| `text` | `string` | empty | Required watermark text. Newlines are supported; maximum 4096 bytes. |
| `pages` | `string` | empty | Optional pdfcpu page selection such as `1`, `1-3`, `odd`, `even`, or `1-,!4`; empty means all pages. |
| `position` | `string` | `c` | Anchor: `tl`, `tc`, `tr`, `l`, `c`, `r`, `bl`, `bc`, or `br`. |
| `rotation` | `number` | `0` | Rotation in degrees, from -180 through 180. |
| `opacity` | `number` | `0.5` | Opacity greater than 0 through 1. |
| `fontSize` | `integer` | `24` | Helvetica font size in points, 1 through 200. |
| `maxBytes` | `integer` | `26214400` | Maximum input size in bytes (25 MiB). |

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `editor.html` contains the editor integration.
- `node_test.go` contains behavioral tests, including selected-page verification.
- Shared input guards and metadata stamping live in `../pdfio`.
