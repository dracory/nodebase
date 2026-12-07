# PDF Extract node

Type: `pdf-extract`
Category: `Document`

Extracts raw XMP metadata streams, embedded image resources, or embedded file attachments from one PDF binary payload. The node is registered only by importing the opt-in `pdfs` pack; it is not part of `builtin`.

## Operations

| Operation | Behavior |
| --- | --- |
| `metadata` | Replaces `msg.payload` with a machine-readable object containing raw, unparsed XMP/XML metadata stream entries. |
| `images` | Extracts embedded image resources and expands one binary image artifact per output message. |
| `attachments` | Extracts embedded file attachments and expands one binary attachment artifact per output message. |

There is intentionally no `text` operation. pdfcpu v0.16.4 does not provide true text extraction; raw page-content extraction is not text extraction. This node also differs from `pdf-info`: `pdf-info` summarizes document properties and structure, while `pdf-extract` `metadata` returns the raw XMP metadata streams themselves.

Image extraction returns embedded image resources, not rendered page regions. If a PDF reuses the same image object on several selected pages, that object can appear once for each selected page.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `operation` | string | `metadata` | `metadata`, `images`, or `attachments`. |
| `property` | string | `payload` | Message property containing PDF bytes (`payload`, `payload.*`, or `msg.*`). |
| `pageSelection` | string | empty | Images only. Empty means all pages. Non-empty syntax is comma-separated positive 1-based `N`, `START-END`, `START-`, `even`, or `odd`. |
| `maxBytes` | integer | `26214400` (25 MiB) | Maximum input PDF size. Zero selects this default; negative values are invalid. |
| `maxArtifactBytes` | integer | `26214400` (25 MiB) | Maximum extracted bytes for one metadata stream, image, or attachment. Zero selects this default; negative values are invalid. |
| `maxTotalBytes` | integer | `104857600` (100 MiB) | Maximum sum of extracted bytes retained for one execution, including metadata stream bytes. Zero selects this default; negative values are invalid. |

Whitespace in `pageSelection`, zero, negative or reversed ranges, negation, pdfcpu `l` forms, invalid syntax, out-of-range pages, and selections resolving to no pages are errors. A non-empty `pageSelection` with `metadata` or `attachments` is a configuration error.

## Output contracts

### Metadata

The payload becomes:

```text
{
  operation: "metadata",
  source: {byteSize, sha256, pageCount},
  entryCount: N,
  entries: [...]
}
```

`source` is exactly the input byte size, lowercase hexadecimal SHA-256 digest, and input page count. Entries sort by ascending metadata object number and contain zero-based `index`, `objectNumber`, `parentObjectNumber`, `parentType`, `byteSize`, content type `application/xml`, and string `content`. Content is raw XMP/XML: it is not parsed, normalized, or merged.

`metadata` is a single-message operation. Because executor interface implementation is static, `Expand` follows the filein/html convention and returns that single output unexpanded.

### Images and attachments

All extraction completes in `Execute`. `Expand` emits one message per artifact with payload `[]byte`, standard split/join-compatible `parts` metadata (`id`, type `array`, zero-based `index`, `count`, preserving any prior frame under `parts.parts`), generic file metadata, and `pdfExtract` metadata.

`metadata.file` and `metadata.filename` use a safe suggested output filename, inferred content type, and byte size so fsOut-style consumers can write non-PDF artifacts. This deliberately does not use `pdfio.StampPDFFile`, because extracted artifacts are not PDFs.

`pdfExtract` always contains `operation`, zero-based `artifactIndex`, `byteSize`, `filename`, `contentType`, and the same exact `source` object described above. Images also include `pageNumber`, `objectNumber`, `resourceName`, `format`, and pdfcpu's boolean `thumbnail`, `imageMask`, `hasImageMask`, `hasSoftMask`, and `interpolate` fields. Width and height are omitted because pdfcpu does not reliably populate them during extraction. Attachments also include `id` and, when present, original `fileName`, `description`, and RFC3339 `modified`.

Images sort by page number, then object number. Attachments sort by id, then filename, then original extraction index. Image content type is inferred with `mime.TypeByExtension` from the extracted format; attachment content type is inferred from the filename extension. Both fall back to `application/octet-stream`.

Attachment filenames are hostile untrusted input. Output names are reduced to conservative ASCII basenames with no path separators, control characters, leading/trailing dots or spaces, or Windows device names. Empty results use deterministic `attachment-0001`-style names, and duplicates receive deterministic numeric suffixes.

If extraction succeeds but finds zero image or attachment artifacts, `Execute` succeeds and `Expand` returns zero messages: no message continues downstream.

## Errors and limits

Missing, empty, non-binary, oversized, non-PDF, corrupt, or inaccessible encrypted input is a node error. Context cancellation, extraction failures, unsupported extraction resources, page-selection errors, per-artifact limit violations, and total extracted-byte limit violations are also node errors. pdfcpu's fail unsupported-resource policy is enabled explicitly. No partial sequence is emitted after an extraction error.

The PDF is read, validated, and optimized once with a structural configuration. `maxBytes` is copied to pdfcpu `MaxInputBytes`. Structural object-stream and page-content decoding deliberately does **not** use `maxArtifactBytes`, because ordinary PDF structure is not an extracted output artifact. Instead it uses pdfcpu v0.16.4's finite default structural limits: currently 512 MiB per decoded stream, 512 MiB per image buffer, and pdfcpu's internal cumulative decoded-stream allowance. This is a decompression safety boundary, not part of the output contract.

After structural validation, the node installs a tighter artifact configuration on the already validated context before decoding actual metadata streams, image streams, or attachment streams. `MaxDecodeBytes` and `MaxImageBytes` receive the effective per-artifact budget, capped by the available total budget. Attachments are extracted one listed attachment id at a time so the remaining total budget can be tightened per artifact without reparsing the PDF. Images use the same artifact budget for image-stream decode and rendered/decoded image buffers. Node-side per-artifact and total accounting still checks the exact bytes returned to the node before retention or expansion.

This boundary is not perfect because pdfcpu does not expose completely independent structural and artifact decode subsystems. In particular, metadata/attachment stream decoding uses pdfcpu's per-cross-reference-table cumulative accounting, which is shared with earlier structural decoding and cannot be reset through the public API. In pdfcpu v0.16.4 that cumulative allowance has a floor of 1 GiB for per-stream limits up to 512 MiB. Consequently very large jobs can encounter this internal cumulative memory cap before `maxTotalBytes`; that is deliberate resource protection, not output byte accounting. Also, `MaxImageBytes` measures decoded/rendered image buffers rather than the final encoded artifact bytes, so a valid image can be rejected when its in-memory representation exceeds the artifact budget even if its compressed output would be smaller.

Node-side total enforcement is exact for bytes retained and later expanded, but it is not a hard peak-memory guarantee while pdfcpu is decoding. pdfcpu materializes extraction groups before returning control to the node: all metadata entries are collected together, and all images for one page are decoded/rendered together. Temporary memory can therefore include a whole group of artifacts, subject to the per-artifact and pdfcpu-internal cumulative caps, before node-side total accounting can reject it. Attachments are the exception: they are decoded one listed id at a time with a tightened remaining budget. Once control returns to the node, exact per-artifact and total byte accounting is enforced before retention or expansion.

Artifact expansion is in-memory: extracted bytes are retained on the executor instance between `Execute` and `Expand`. The host must expand that instance before reusing or replacing it for another input message.
