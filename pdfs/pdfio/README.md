# PDF I/O helpers

Shared input and metadata helpers for the opt-in `pdfs` pack.

## Input bytes

`InputBytes` resolves a configurable message property with `nodebase.LookupMessageProperty`, then applies the shared PDF guards: exact binary coercion, non-empty input, configurable maximum size, and a `%PDF-` magic-byte check.

`Bytes` intentionally accepts only `[]byte` and `string` values. It does not use `nodebase.PayloadBytes` because that helper JSON-serializes other values for byte-oriented consumers such as hash or compression. PDF input is file-format binary data: JSON-encoding a map, number, or other non-binary value would never produce a meaningful PDF. Exact coercion keeps non-binary input in the input-error class instead of disguising it as generated JSON bytes.

## pdfcpu configuration

`Configuration` returns a stateless offline pdfcpu configuration suitable for in-memory bytes. It uses `model.NewStatelessConfiguration()`, so these strictly in-memory nodes do not read or initialize host user configuration state. `ValidationMode` maps the node-facing `strict`/`relaxed` strings to pdfcpu validation modes.

## Output metadata

`StampPDFFile` stamps `msg.filename` and `msg.file` (`suggestedName`, `contentType`, `size`) for nodes whose payload is a generated PDF byte string.
