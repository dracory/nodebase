// Package pdfs aggregates the opt-in PDF node pack: importing it
// (blank import) registers every PDF-family node type with the nodes
// registry. The pack is intentionally NOT imported by nodebase/builtin —
// consumers pay the PDF library weight (gofpdf, Folio, pdfcpu and other
// candidates) only when they import this package:
//
//	import _ "github.com/dracory/nodebase/pdfs"
//
// All PDF-generation and PDF-manipulation nodes belong under this pack —
// never as top-level folders imported by builtin.
package pdfs

import (
	_ "github.com/dracory/nodebase/pdfs/pdf"
	_ "github.com/dracory/nodebase/pdfs/pdfextract"
	_ "github.com/dracory/nodebase/pdfs/pdfhtml"
	_ "github.com/dracory/nodebase/pdfs/pdfinfo"
	_ "github.com/dracory/nodebase/pdfs/pdfmerge"
	_ "github.com/dracory/nodebase/pdfs/pdfprotect"
	_ "github.com/dracory/nodebase/pdfs/pdfsplit"
	_ "github.com/dracory/nodebase/pdfs/pdfvalidate"
	_ "github.com/dracory/nodebase/pdfs/pdfwatermark"
)
