# PDF Protect node

Type: `pdf-protect`
Category: `Document`

Encrypts or decrypts PDF bytes in memory through pdfcpu.

## Behavior

This node is registered as `pdf-protect` in the opt-in `pdfs` pack. It reads PDF bytes from the configured input property, applies the selected operation with AES-256, and writes PDF bytes to the configured output property. Standard file metadata (`msg.filename` and `msg.file`) is stamped, along with a small secret-free `msg.pdf` summary.

Encryption uses the user password as owner password when no separate owner password is configured. Decryption accepts either the configured user password or owner password. Encrypted output grants all PDF permissions; v1 does not expose permission restriction flags. Encrypting an already-encrypted PDF, decrypting an unencrypted PDF, or using an incorrect password is a deterministic node error.

Password fields use `format: "credential"` and are registered as credential keys. They are never copied to output payloads, metadata, errors, or fixtures.

## Configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `operation` | `string` | `encrypt` | `encrypt` or `decrypt`. |
| `property` | `string` | `payload` | Input property containing PDF bytes. |
| `outputProperty` | `string` | `payload` | Output property receiving transformed PDF bytes. |
| `userPassword` | `string` | empty | Credential-backed document-open password. Required for encryption. |
| `ownerPassword` | `string` | empty | Credential-backed owner/permissions password. Optional for encryption; either password may decrypt. |
| `maxBytes` | `integer` | `26214400` | Maximum input size in bytes (25 MiB). |

## Implementation

- `node.go` contains the executor, validation, schema, and registration.
- `editor.html` contains the editor integration.
- `node_test.go` contains behavioral and secret-handling tests.
- Shared input guards and metadata stamping live in `../pdfio`.
