// Package contrib aggregates the opt-in Node-RED contrib-compat node
// pack: importing it (blank import) registers every contrib port with
// the nodes registry. The pack is intentionally NOT imported by
// nodebase/builtin — consumers pay the dependency weight (e.g. the
// go-sql-driver/mysql driver behind the legacy mysql node) only when
// they import this package:
//
//	import _ "github.com/dracory/nodebase/contrib"
//
// Members:
//   - digest, feedparse, sqlstringformat — contrib ports used by
//     migrated flows.
//   - mysql (+ MySQLdatabase) — LEGACY contrib compat only; the db
//     node is the strategic path for new flows. Do not extend it.
package contrib

import (
	_ "github.com/dracory/nodebase/contrib/digest"
	_ "github.com/dracory/nodebase/contrib/feedparse"
	_ "github.com/dracory/nodebase/contrib/mysql"
	_ "github.com/dracory/nodebase/contrib/sqlstringformat"
)
