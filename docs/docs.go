// Package docs aggregates the opt-in document-extraction node pack:
// importing it (blank import) registers every document text-extraction
// node type with the nodes registry. The pack is intentionally NOT
// imported by nodebase/builtin — consumers pay the PDF reader weight
// (ledongthuc/pdf) only when they import this package:
//
//	import _ "github.com/dracory/nodebase/docs"
//
// Document-extraction nodes that need a PDF parsing library belong
// under this pack — never as top-level folders imported by builtin.
package docs

import (
	_ "github.com/dracory/nodebase/docs/doctotext"
)
