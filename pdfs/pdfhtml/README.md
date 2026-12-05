# PDF HTML node

Type: `pdf-html`  
Category: `Document`

Renders HTML/CSS from a message property to a PDF document fully in-process.

## Behavior

This node is registered as `pdf-html` in the opt-in `pdfs` pack. It reads HTML text from the configured input property, renders it with Folio, replaces `msg.payload` with PDF bytes, and stamps the standard file metadata (`msg.filename` and `msg.file`).

The node does not implement a templating language. Compose template or change nodes before it when dynamic HTML is needed. Document-referenced remote and local assets are not fetched; embed assets as data URIs. HTML input is limited to 2 MiB.

Folio may load a Unicode fallback font from standard system font locations when text cannot be encoded by the built-in PDF fonts. That lookup is not document-controlled, but it means output for non-WinAnsi text can depend on the host's installed fonts. The host-controlled fallback font read is outside the document asset budget, so very large system fonts can increase rendering memory use.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `filename` | `string` | `document.pdf` | Filename — Suggested file name stamped into msg.filename / msg.file.suggestedName |
| `property` | `string` | `payload` | Input Property — Message property containing HTML text (payload, payload.* or msg.*). Output PDF bytes always replace msg.payload. Input is limited to 2 MiB. |

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `editor.html` contains the editor integration.
- `node_test.go` contains behavioral tests.
