package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
	mysqlDriver "github.com/go-sql-driver/mysql"
)

func TestMySQLDatabaseSchemaExposesCredentials(t *testing.T) {
	schema, ok := nodebase.NodeSchemaFor("MySQLdatabase")
	if !ok {
		t.Fatal("MySQLdatabase schema missing")
	}
	properties, _ := schema["properties"].(map[string]interface{})
	for _, key := range []string{"user", "password"} {
		field, _ := properties[key].(map[string]interface{})
		if field["format"] != "credential" {
			t.Fatalf("%s schema field = %+v, want credential format", key, field)
		}
	}
}

func TestBuildConnectionSpec(t *testing.T) {
	spec, err := buildConnectionSpec(map[string]any{
		"host": "db.example.com", "port": "3306", "db": "kuikie_live",
		"user": "u", "password": "p", "charset": "UTF8", "tz": "+00:00",
	})
	if err != nil {
		t.Fatalf("buildConnectionSpec: %v", err)
	}
	cfg := spec.config
	if cfg.User != "u" || cfg.Passwd != "p" || cfg.Addr != "db.example.com:3306" || cfg.DBName != "kuikie_live" {
		t.Fatalf("config = %+v", cfg)
	}
	if cfg.TLSConfig != "true" || cfg.Loc != time.UTC || !cfg.ParseTime || !cfg.MultiStatements || cfg.Timeout != 30*time.Second {
		t.Fatalf("config options = %+v", cfg)
	}
	if !strings.Contains(spec.key, "charset=utf8") {
		t.Fatalf("pool key does not retain normalized charset: %q", spec.key)
	}
}

func TestBuildConnectionSpecDefaults(t *testing.T) {
	spec, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d"})
	if err != nil {
		t.Fatalf("buildConnectionSpec: %v", err)
	}
	if spec.config.Addr != "h:3306" || !strings.Contains(spec.key, "charset=utf8mb4") {
		t.Fatalf("spec = %+v key %q", spec.config, spec.key)
	}
}

func TestBuildConnectionSpecTLSModes(t *testing.T) {
	for _, mode := range []string{"true", "false", "skip-verify", "preferred"} {
		spec, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d", "tlsMode": mode})
		if err != nil || spec.config.TLSConfig != mode {
			t.Errorf("mode %q spec=%+v err=%v", mode, spec.config, err)
		}
	}
	if _, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d", "tlsMode": "invalid"}); err == nil {
		t.Fatal("invalid direct tls mode should fail closed")
	}
}

func TestBuildConnectionSpecCharsetFallback(t *testing.T) {
	spec, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d", "charset": "utf8mb4,utf8"})
	if err != nil {
		t.Fatalf("buildConnectionSpec: %v", err)
	}
	if !strings.Contains(spec.key, "charset=utf8mb4,utf8") {
		t.Fatalf("pool key does not retain charset fallback list: %q", spec.key)
	}
	if _, err := mysqlDriver.NewConnector(spec.config); err != nil {
		t.Fatalf("connector setup rejected charset fallback: %v", err)
	}
}

func TestBuildConnectionSpecFixedOffsets(t *testing.T) {
	for _, tc := range []struct {
		tz     string
		offset int
	}{
		{"+05:30", 5*3600 + 30*60},
		{"-04:00", -4 * 3600},
	} {
		spec, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d", "tz": tc.tz})
		if err != nil {
			t.Fatalf("buildConnectionSpec(%s): %v", tc.tz, err)
		}
		_, offset := time.Now().In(spec.config.Loc).Zone()
		if offset != tc.offset || spec.config.Loc.String() != tc.tz {
			t.Fatalf("tz %s location = %v offset %d", tc.tz, spec.config.Loc, offset)
		}
	}
	if _, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d", "tz": "+15:00"}); err == nil {
		t.Fatal("invalid fixed offset should fail")
	}
}

func TestValidateRejectsInvalidTLSMode(t *testing.T) {
	node := NewQueryNode(nodestore.NewNode("q-invalid", "mysql"), &QueryConfig{Host: "h", TLSMode: "bogus"}, nil)
	if err := node.Validate(); err == nil {
		t.Fatal("expected invalid TLS mode error")
	}
}

func TestNormalizeTLSModeDefaultSecure(t *testing.T) {
	mode, err := normalizeTLSMode("")
	if err != nil || mode != "true" {
		t.Fatalf("normalizeTLSMode empty = %q, %v", mode, err)
	}
	if _, err := normalizeTLSMode("bogus"); err == nil {
		t.Fatal("expected unsupported mode error")
	}
}

func TestBindArgsArray(t *testing.T) {
	args, named := bindArgs([]any{"a", float64(1)})
	if named != nil || len(args) != 2 || args[0] != "a" {
		t.Fatalf("args=%v named=%v", args, named)
	}
}

func TestBindArgsMap(t *testing.T) {
	args, named := bindArgs(map[string]any{"id": 5})
	if args != nil || named["id"] != 5 {
		t.Fatalf("args=%v named=%v", args, named)
	}
}

func TestBindArgsScalar(t *testing.T) {
	args, named := bindArgs("SELECT 1")
	if args != nil || named != nil {
		t.Fatalf("args=%v named=%v", args, named)
	}
}

func TestExpandNamedParams(t *testing.T) {
	out := expandNamedParams(
		"SELECT * FROM t WHERE id=:id AND name=:name AND note=':literal'",
		map[string]any{"id": float64(5), "name": "O'Brien", "literal": "wrong"},
	)
	want := "SELECT * FROM t WHERE id=5 AND name='O\\'Brien' AND note=':literal'"
	if out != want {
		t.Fatalf("out = %q", out)
	}
}

func TestExpandNamedParamsMissingKey(t *testing.T) {
	out := expandNamedParams("SELECT :missing", map[string]any{})
	if out != "SELECT :missing" {
		t.Fatalf("out = %q", out)
	}
}

func TestEscapeValue(t *testing.T) {
	cases := map[any]string{
		nil:        "NULL",
		true:       "true",
		"it's":     "'it\\'s'",
		float64(1): "1",
	}
	for in, want := range cases {
		if got := escapeValue(in); got != want {
			t.Errorf("escapeValue(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestStringOfNumbers(t *testing.T) {
	if stringOf("3306") != "3306" || stringOf(float64(3306)) != "3306" {
		t.Fatal("stringOf should accept strings and numbers")
	}
}

type fakeMySQLConnector struct {
	conn *fakeMySQLConn
}

func (c *fakeMySQLConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c *fakeMySQLConnector) Driver() driver.Driver                        { return fakeMySQLDriver{} }

type fakeMySQLDriver struct{}

func (fakeMySQLDriver) Open(string) (driver.Conn, error) { return nil, io.EOF }

type fakeMySQLResult struct {
	insertID int64
	affected int64
}

func (r fakeMySQLResult) LastInsertId() (int64, error) { return r.insertID, nil }
func (r fakeMySQLResult) RowsAffected() (int64, error) { return r.affected, nil }

type fakeMySQLResultSet struct {
	cols   []string
	types  []string
	values [][]driver.Value
	index  int
}

type fakeMySQLRows struct {
	cols     []string
	types    []string
	values   [][]driver.Value
	index    int
	sets     []fakeMySQLResultSet
	setIndex int
	closeErr error
}

func (r *fakeMySQLRows) resultSets() []fakeMySQLResultSet {
	if r.sets == nil {
		r.sets = []fakeMySQLResultSet{{cols: r.cols, types: r.types, values: r.values, index: r.index}}
	}
	return r.sets
}

func (r *fakeMySQLRows) currentResultSet() *fakeMySQLResultSet {
	sets := r.resultSets()
	if r.setIndex >= len(sets) {
		return &sets[len(sets)-1]
	}
	return &sets[r.setIndex]
}

func (r *fakeMySQLRows) Columns() []string { return r.currentResultSet().cols }
func (r *fakeMySQLRows) Close() error      { return r.closeErr }
func (r *fakeMySQLRows) ColumnTypeDatabaseTypeName(i int) string {
	types := r.currentResultSet().types
	if i < len(types) {
		return types[i]
	}
	return ""
}
func (r *fakeMySQLRows) Next(dest []driver.Value) error {
	set := r.currentResultSet()
	if set.index >= len(set.values) {
		return io.EOF
	}
	copy(dest, set.values[set.index])
	set.index++
	return nil
}
func (r *fakeMySQLRows) HasNextResultSet() bool {
	return r.setIndex+1 < len(r.resultSets())
}
func (r *fakeMySQLRows) NextResultSet() error {
	if !r.HasNextResultSet() {
		return io.EOF
	}
	r.setIndex++
	return nil
}

type fakeMySQLConn struct {
	execs       []string
	execArgs    [][]driver.NamedValue
	queries     []string
	queryArgs   [][]driver.NamedValue
	execResults []driver.Result
	queryRows   []driver.Rows
}

func (c *fakeMySQLConn) Prepare(string) (driver.Stmt, error) { return nil, io.EOF }
func (c *fakeMySQLConn) Close() error                        { return nil }
func (c *fakeMySQLConn) Begin() (driver.Tx, error)           { return nil, io.EOF }
func (c *fakeMySQLConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.execs = append(c.execs, query)
	c.execArgs = append(c.execArgs, append([]driver.NamedValue(nil), args...))
	if len(c.execResults) == 0 {
		return fakeMySQLResult{}, nil
	}
	res := c.execResults[0]
	c.execResults = c.execResults[1:]
	return res, nil
}
func (c *fakeMySQLConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.queries = append(c.queries, query)
	c.queryArgs = append(c.queryArgs, append([]driver.NamedValue(nil), args...))
	if len(c.queryRows) == 0 {
		return &fakeMySQLRows{}, nil
	}
	rows := c.queryRows[0]
	c.queryRows = c.queryRows[1:]
	return rows, nil
}

func fakeMySQLDB(conn *fakeMySQLConn) *sql.DB {
	return sql.OpenDB(&fakeMySQLConnector{conn: conn})
}

func TestExecuteQueryInsertReturnsResultHeader(t *testing.T) {
	conn := &fakeMySQLConn{execResults: []driver.Result{fakeMySQLResult{insertID: 42, affected: 1}}}
	result, err := executeQuery(context.Background(), fakeMySQLDB(conn), "INSERT INTO orders(name) VALUES (?)", []any{"first"})
	if err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	header, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("insert result type = %T (%+v), want header", result, result)
	}
	if header["insertId"] != int64(42) || header["affectedRows"] != int64(1) {
		t.Fatalf("header = %+v", header)
	}
	if len(conn.execs) != 1 || len(conn.queries) != 0 {
		t.Fatalf("execs=%v queries=%v", conn.execs, conn.queries)
	}
}

func TestExecuteQuerySelectReturnsRows(t *testing.T) {
	conn := &fakeMySQLConn{queryRows: []driver.Rows{&fakeMySQLRows{
		cols:   []string{"id", "name"},
		values: [][]driver.Value{{int64(7), []byte("Ada")}},
	}}}
	result, err := executeQuery(context.Background(), fakeMySQLDB(conn), "SELECT id, name FROM users WHERE id=?", []any{7})
	if err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	rows, ok := result.([]map[string]any)
	if !ok || len(rows) != 1 || rows[0]["id"] != int64(7) || rows[0]["name"] != "Ada" {
		t.Fatalf("rows = %#v", result)
	}
}

func TestExecuteQueryMultiStatementResultsAndArgs(t *testing.T) {
	conn := &fakeMySQLConn{
		execResults: []driver.Result{fakeMySQLResult{insertID: 42, affected: 1}},
		queryRows: []driver.Rows{&fakeMySQLRows{
			cols:   []string{"id"},
			values: [][]driver.Value{{int64(42)}},
		}},
	}
	result, err := executeQuery(context.Background(), fakeMySQLDB(conn),
		"INSERT INTO orders(name) VALUES (?); SELECT id FROM orders WHERE id = ?",
		[]any{"first", 42})
	if err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	results, ok := result.([]any)
	if !ok || len(results) != 2 {
		t.Fatalf("multi result = %#v", result)
	}
	header, _ := results[0].(map[string]any)
	if header["insertId"] != int64(42) {
		t.Fatalf("insert header = %#v", results[0])
	}
	rows, _ := results[1].([]map[string]any)
	if len(rows) != 1 || rows[0]["id"] != int64(42) {
		t.Fatalf("select rows = %#v", results[1])
	}
	if len(conn.execArgs) != 1 || len(conn.execArgs[0]) != 1 || conn.execArgs[0][0].Value != "first" {
		t.Fatalf("exec args = %#v", conn.execArgs)
	}
	if len(conn.queryArgs) != 1 || len(conn.queryArgs[0]) != 1 || conn.queryArgs[0][0].Value != int64(42) {
		t.Fatalf("query args = %#v", conn.queryArgs)
	}
}

func TestExecuteQueryIgnoresSurplusPositionalPayload(t *testing.T) {
	conn := &fakeMySQLConn{execResults: []driver.Result{fakeMySQLResult{insertID: 42, affected: 1}}}
	_, err := executeQuery(context.Background(), fakeMySQLDB(conn),
		"INSERT INTO orders(name) VALUES ('first')",
		[]any{"first", "unused"})
	if err != nil {
		t.Fatalf("executeQuery should ignore surplus mysql2 payload values: %v", err)
	}
	if len(conn.execArgs) != 1 || len(conn.execArgs[0]) != 0 {
		t.Fatalf("exec args = %#v", conn.execArgs)
	}
}

func TestExecuteQueryDecodesJSONColumns(t *testing.T) {
	conn := &fakeMySQLConn{queryRows: []driver.Rows{&fakeMySQLRows{
		cols:   []string{"doc", "price"},
		types:  []string{"JSON", "DECIMAL"},
		values: [][]driver.Value{{[]byte(`{"enabled":true,"count":2}`), []byte("12.30")}},
	}}}
	result, err := executeQuery(context.Background(), fakeMySQLDB(conn), "SELECT doc, price FROM orders", nil)
	if err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	rows := result.([]map[string]any)
	doc, ok := rows[0]["doc"].(map[string]any)
	if !ok || doc["enabled"] != true || doc["count"] != float64(2) {
		t.Fatalf("json value = %#v", rows[0]["doc"])
	}
	if rows[0]["price"] != "12.30" {
		t.Fatalf("decimal must stay a string for mysql2 parity, got %#v", rows[0]["price"])
	}
}

func TestExecuteQueryPropagatesRowsCloseError(t *testing.T) {
	conn := &fakeMySQLConn{queryRows: []driver.Rows{&fakeMySQLRows{
		cols:     []string{"id"},
		closeErr: io.ErrUnexpectedEOF,
	}}}
	if _, err := executeQuery(context.Background(), fakeMySQLDB(conn), "SELECT id FROM users", nil); err == nil {
		t.Fatal("rows close error should propagate")
	}
}

func TestSplitMySQLStatementsIgnoresQuotedSemicolonsAndPlaceholders(t *testing.T) {
	statements := splitMySQLStatements("SELECT '?;'; -- ?;\nUPDATE t SET note='x;y' WHERE id=?")
	if len(statements) != 2 {
		t.Fatalf("statements = %#v", statements)
	}
	if statements[0].placeholders != 0 || statements[1].placeholders != 1 {
		t.Fatalf("placeholders = %#v", statements)
	}
}

func TestSplitMySQLStatementsKeepsProgramDefinitionWhole(t *testing.T) {
	query := "CREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END"
	statements := splitMySQLStatements(query)
	if len(statements) != 1 || statements[0].text != query {
		t.Fatalf("statements = %#v", statements)
	}
}

func TestSplitMySQLStatementsKeepsReplacementProgramWhole(t *testing.T) {
	statements := splitMySQLStatements("DROP PROCEDURE IF EXISTS p; CREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END")
	if len(statements) != 2 {
		t.Fatalf("statements = %#v", statements)
	}
	if statements[0].text != "DROP PROCEDURE IF EXISTS p" || !strings.HasPrefix(statements[1].text, "CREATE PROCEDURE") {
		t.Fatalf("statements = %#v", statements)
	}
}

func TestMySQLStatementReturnsRowsCompatibilityEdges(t *testing.T) {
	for _, query := range []string{
		"CHECK TABLE orders",
		"INSERT INTO orders(name) VALUES ('a') RETURNING id",
		"WITH c AS (SELECT 1) SELECT * FROM c",
	} {
		if !mysqlStatementReturnsRows(query) {
			t.Errorf("%s should return rows", query)
		}
	}
	if mysqlStatementReturnsRows("WITH c AS (SELECT 1) UPDATE orders SET id = 1") {
		t.Fatal("WITH UPDATE should not be treated as a row query")
	}
}

func TestSplitMySQLStatementsSplitsAfterProgramBodyEnd(t *testing.T) {
	parts := splitMySQLStatements("INSERT INTO t VALUES (1); CREATE PROCEDURE p() BEGIN SELECT CASE WHEN 1 THEN 1 ELSE 2 END; SELECT 2; END; SELECT 3")
	if len(parts) != 3 {
		t.Fatalf("got %d statements: %#v", len(parts), parts)
	}
	if !strings.Contains(parts[1].text, "SELECT 2") {
		t.Fatalf("procedure body truncated: %#v", parts[1].text)
	}
	if parts[2].text != "SELECT 3" || !parts[2].returnsRows {
		t.Fatalf("following statement not preserved: %#v", parts[2])
	}
}

func TestMySQLStatementReturnsRowsReturningIdentifier(t *testing.T) {
	for _, statement := range []string{
		"INSERT INTO returning VALUES (1)",
		"UPDATE returning SET value = 1",
		"DELETE FROM returning WHERE id = 1",
	} {
		if mysqlStatementReturnsRows(statement) {
			t.Fatalf("identifier treated as RETURNING clause: %s", statement)
		}
	}
}

func TestBuildConnectionSpecLegacyCharsetDisablesInterpolation(t *testing.T) {
	spec, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d", "charset": "gbk"})
	if err != nil {
		t.Fatalf("buildConnectionSpec: %v", err)
	}
	if spec.config.InterpolateParams {
		t.Fatal("gbk must not enable unsafe backslash interpolation")
	}
	if _, err := mysqlDriver.NewConnector(spec.config); err != nil {
		t.Fatalf("connector setup rejected legacy charset: %v", err)
	}
}

func TestExpandMySQLListValuesExpandsSlices(t *testing.T) {
	query, args, err := expandMySQLListValues("SELECT * FROM t WHERE id IN (?) AND note = '?' AND other = ?", []any{[]any{1, 2}, "x"})
	if err != nil {
		t.Fatalf("expandMySQLListValues: %v", err)
	}
	if query != "SELECT * FROM t WHERE id IN (?,?) AND note = '?' AND other = ?" {
		t.Fatalf("query rewritten to %q", query)
	}
	if len(args) != 3 || args[0] != 1 || args[1] != 2 || args[2] != "x" {
		t.Fatalf("args rewritten to %#v", args)
	}
}

func TestExpandMySQLListValuesBulkRowsAndEmptyList(t *testing.T) {
	query, args, err := expandMySQLListValues("INSERT INTO t VALUES ?", []any{[]any{[]any{1, 2}, []any{3, 4}}})
	if err != nil {
		t.Fatalf("expandMySQLListValues: %v", err)
	}
	if query != "INSERT INTO t VALUES (?,?),(?,?)" {
		t.Fatalf("bulk query rewritten to %q", query)
	}
	if len(args) != 4 {
		t.Fatalf("bulk args rewritten to %#v", args)
	}
	query, args, err = expandMySQLListValues("INSERT INTO t VALUES (?)", []any{[]any{}})
	if err != nil {
		t.Fatalf("empty expandMySQLListValues: %v", err)
	}
	if query != "INSERT INTO t VALUES ()" || len(args) != 0 {
		t.Fatalf("empty list became query %q args %#v", query, args)
	}
}

func TestExpandMySQLListValuesIdentifierPlaceholder(t *testing.T) {
	query, args, err := expandMySQLListValues("SELECT ?? FROM t WHERE id=?", []any{"users.id", 7})
	if err != nil {
		t.Fatalf("expandMySQLListValues: %v", err)
	}
	if query != "SELECT `users`.`id` FROM t WHERE id=?" {
		t.Fatalf("identifier query rewritten to %q", query)
	}
	if len(args) != 1 || args[0] != 7 {
		t.Fatalf("identifier args rewritten to %#v", args)
	}
}

func TestSplitMySQLStatementsCountsIdentifierPlaceholderOnce(t *testing.T) {
	parts := splitMySQLStatements("SELECT ?? FROM t WHERE id=?")
	if len(parts) != 1 || parts[0].placeholders != 2 {
		t.Fatalf("placeholders=%#v", parts)
	}
}

func TestBuildConnectionSpecAcceptsCollation(t *testing.T) {
	spec, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d", "charset": "utf8mb4_unicode_ci"})
	if err != nil {
		t.Fatalf("buildConnectionSpec: %v", err)
	}
	if spec.config.Collation != "utf8mb4_unicode_ci" || !strings.Contains(spec.key, "collation=utf8mb4_unicode_ci") {
		t.Fatalf("collation not retained in config/pool key: %+v key %q", spec.config, spec.key)
	}
}

func TestEscapeMySQLStringPreservesNonUTF8Bytes(t *testing.T) {
	input := string([]byte{'c', 'a', 'f', 0xe9})
	got := escapeMySQLString(input)
	want := string([]byte{'\'', 'c', 'a', 'f', 0xe9, '\''})
	if got != want {
		t.Fatalf("escaped bytes = %v, want %v", []byte(got), []byte(want))
	}
}

func TestWithParenthesizedMainQueryReturnsRows(t *testing.T) {
	query := "WITH c AS (SELECT 1 AS n) (SELECT n FROM c)"
	if !mysqlStatementReturnsRows(query) {
		t.Fatal("parenthesized CTE main query should return rows")
	}
	if mysqlStatementReturnsRows("WITH c AS (SELECT 1) UPDATE orders SET id = 1") {
		t.Fatal("WITH UPDATE should still be classified as a write")
	}
}

func TestSplitMySQLStatementsProcedureWithoutOuterBegin(t *testing.T) {
	parts := splitMySQLStatements("DROP PROCEDURE IF EXISTS p; CREATE PROCEDURE p() IF 1 = 1 THEN SELECT 1; END IF")
	if len(parts) != 2 {
		t.Fatalf("got %d statements: %#v", len(parts), parts)
	}
	if !strings.Contains(parts[1].text, "END IF") {
		t.Fatalf("procedure truncated: %#v", parts[1].text)
	}
}

func TestSplitMySQLStatementsQualifiedEndIdentifier(t *testing.T) {
	parts := splitMySQLStatements("DROP PROCEDURE IF EXISTS p; CREATE PROCEDURE p() BEGIN SELECT t.end FROM t; END")
	if len(parts) != 2 {
		t.Fatalf("got %d statements: %#v", len(parts), parts)
	}
	if !strings.HasSuffix(parts[1].text, "END") {
		t.Fatalf("procedure truncated: %#v", parts[1].text)
	}
}

func TestDeleteQuotedTableReturningReturnsRows(t *testing.T) {
	if !mysqlStatementReturnsRows("DELETE FROM `orders` RETURNING id") {
		t.Fatal("DELETE from quoted table with RETURNING should return rows")
	}
	if mysqlStatementReturnsRows("DELETE FROM returning WHERE id = 1") {
		t.Fatal("unquoted table named returning must not be a RETURNING clause")
	}
}

func TestSplitMySQLStatementsNoBackslashEscapes(t *testing.T) {
	query := "SELECT 'C:\\data\\', ?"
	if parts := splitMySQLStatements(query); len(parts) != 1 || parts[0].placeholders != 0 {
		t.Fatalf("default mode placeholders = %#v", parts)
	}
	parts := splitMySQLStatements(query, true)
	if len(parts) != 1 || parts[0].placeholders != 1 {
		t.Fatalf("NO_BACKSLASH_ESCAPES placeholders = %#v", parts)
	}
}

func TestSplitMySQLStatementsTracksSQLModeChanges(t *testing.T) {
	parts := splitMySQLStatements("SET sql_mode='NO_BACKSLASH_ESCAPES'; SELECT 'C:\\data\\', ?", false)
	if len(parts) != 2 {
		t.Fatalf("got %d statements: %#v", len(parts), parts)
	}
	if parts[1].placeholders != 1 || !parts[1].noBackslashEscapes {
		t.Fatalf("mode-aware statement = %#v", parts[1])
	}
}

func TestExecuteQueryReadsSQLModeForBackslashPlaceholders(t *testing.T) {
	conn := &fakeMySQLConn{queryRows: []driver.Rows{
		&fakeMySQLRows{cols: []string{"sql_mode"}, values: [][]driver.Value{{[]byte("NO_BACKSLASH_ESCAPES")}}},
		&fakeMySQLRows{cols: []string{"n"}, values: [][]driver.Value{{int64(1)}}},
	}}
	query := "SELECT 'C:\\data\\', ?"
	if _, err := executeQuery(context.Background(), fakeMySQLDB(conn), query, []any{1}); err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	if len(conn.queries) != 2 || conn.queries[1] != query {
		t.Fatalf("queries = %#v", conn.queries)
	}
	if len(conn.queryArgs) != 2 || len(conn.queryArgs[1]) != 1 {
		t.Fatalf("query args = %#v", conn.queryArgs)
	}
}

func TestExpandMySQLListValuesIdentifierList(t *testing.T) {
	query, args, err := expandMySQLListValues("SELECT ?? FROM users WHERE id=?", []any{[]any{"id", "name"}, 7})
	if err != nil {
		t.Fatalf("expandMySQLListValues: %v", err)
	}
	if query != "SELECT `id`, `name` FROM users WHERE id=?" {
		t.Fatalf("identifier list query = %q", query)
	}
	if len(args) != 1 || args[0] != 7 {
		t.Fatalf("identifier list args = %#v", args)
	}
}

func TestSplitMySQLStatementsDefinerProcedures(t *testing.T) {
	for _, query := range []string{
		"CREATE DEFINER = CURRENT_USER PROCEDURE p() BEGIN SELECT 1; END; SELECT 2",
		"CREATE DEFINER=`root`@`localhost` PROCEDURE p() BEGIN SELECT 1; END; SELECT 2",
	} {
		parts := splitMySQLStatements(query)
		if len(parts) != 2 {
			t.Fatalf("got %d statements for %q: %#v", len(parts), query, parts)
		}
		if !strings.Contains(parts[0].text, "SELECT 1; END") || !strings.HasPrefix(parts[1].text, "SELECT 2") {
			t.Fatalf("definer routine split incorrectly: %#v", parts)
		}
	}
}

func TestBuildConnectionSpecMixedCollationFallbackPairs(t *testing.T) {
	spec, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d", "charset": "utf8mb4_0900_ai_ci,utf8"})
	if err != nil {
		t.Fatalf("buildConnectionSpec: %v", err)
	}
	if len(spec.configs) != 2 {
		t.Fatalf("configs = %d, want independent collated and plain fallback attempts", len(spec.configs))
	}
	if spec.configs[0].Collation != "utf8mb4_0900_ai_ci" {
		t.Fatalf("first collation = %q", spec.configs[0].Collation)
	}
	if spec.configs[1].Collation != "" {
		t.Fatalf("plain fallback inherited collation %q", spec.configs[1].Collation)
	}
	parts := strings.Split(spec.key, "|fallback=")
	if len(parts) != 2 || !strings.Contains(parts[0], "charset=utf8mb4") || !strings.Contains(parts[1], "charset=utf8") {
		t.Fatalf("fallback pool key = %q", spec.key)
	}
}

func TestExpandNamedParamsNoBackslashEscapesDoublesQuotes(t *testing.T) {
	input := string([]byte{'x', '\'', ';', ' ', 'd', 'r', 'o', 'p', '\\', 0xe9})
	out := expandNamedParams("SELECT :value", map[string]any{"value": input}, true)
	want := string([]byte{'S', 'E', 'L', 'E', 'C', 'T', ' ', '\'', 'x', '\'', '\'', ';', ' ', 'd', 'r', 'o', 'p', '\\', 0xe9, '\''})
	if out != want {
		t.Fatalf("out bytes = %v (%q), want %v (%q)", []byte(out), out, []byte(want), want)
	}
	if strings.Contains(out, `\'`) {
		t.Fatalf("NO_BACKSLASH_ESCAPES output contains backslash quote escape: %q", out)
	}
}

func TestExecuteQueryNamedParamsReadSessionSQLMode(t *testing.T) {
	conn := &fakeMySQLConn{queryRows: []driver.Rows{
		&fakeMySQLRows{cols: []string{"sql_mode"}, values: [][]driver.Value{{[]byte("NO_BACKSLASH_ESCAPES")}}},
		&fakeMySQLRows{cols: []string{"n"}, values: [][]driver.Value{{int64(1)}}},
	}}
	if _, err := executeQuery(context.Background(), fakeMySQLDB(conn), "SELECT :value AS n", nil, map[string]any{"value": "it's"}); err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	if len(conn.queries) != 2 {
		t.Fatalf("queries = %#v", conn.queries)
	}
	if conn.queries[1] != "SELECT 'it''s' AS n" {
		t.Fatalf("expanded query = %q", conn.queries[1])
	}
}

func fakeMySQLCallHeaderRows(affected int64) *fakeMySQLRows {
	return &fakeMySQLRows{cols: []string{"ROW_COUNT()"}, values: [][]driver.Value{{affected}}}
}

func TestExecuteQueryCallResultShapes(t *testing.T) {
	t.Run("no row sets", func(t *testing.T) {
		conn := &fakeMySQLConn{queryRows: []driver.Rows{&fakeMySQLRows{}, fakeMySQLCallHeaderRows(1)}}
		result, err := executeQuery(context.Background(), fakeMySQLDB(conn), "CALL no_rows()", nil)
		if err != nil {
			t.Fatalf("executeQuery: %v", err)
		}
		header, ok := result.(map[string]any)
		if !ok || header["affectedRows"] != int64(1) || header["insertId"] != int64(0) {
			t.Fatalf("no-row CALL result = %#v", result)
		}
	})

	t.Run("one row set", func(t *testing.T) {
		conn := &fakeMySQLConn{queryRows: []driver.Rows{&fakeMySQLRows{
			cols:   []string{"n"},
			values: [][]driver.Value{{int64(42)}},
		}, fakeMySQLCallHeaderRows(0)}}
		result, err := executeQuery(context.Background(), fakeMySQLDB(conn), "CALL one_row_set()", nil)
		if err != nil {
			t.Fatalf("executeQuery: %v", err)
		}
		results, ok := result.([]any)
		if !ok || len(results) != 2 {
			t.Fatalf("one-set CALL result = %#v", result)
		}
		rows, _ := results[0].([]map[string]any)
		if len(rows) != 1 || rows[0]["n"] != int64(42) {
			t.Fatalf("CALL rows = %#v", results[0])
		}
		header, _ := results[1].(map[string]any)
		if header["affectedRows"] != int64(0) || header["insertId"] != int64(0) {
			t.Fatalf("CALL trailing header = %#v", results[1])
		}
	})

	t.Run("multiple row sets", func(t *testing.T) {
		conn := &fakeMySQLConn{queryRows: []driver.Rows{&fakeMySQLRows{sets: []fakeMySQLResultSet{
			{cols: []string{"a"}, values: [][]driver.Value{{int64(1)}}},
			{cols: []string{"b"}, values: [][]driver.Value{{int64(2)}, {int64(3)}}},
		}}, fakeMySQLCallHeaderRows(0)}}
		result, err := executeQuery(context.Background(), fakeMySQLDB(conn), "CALL multiple_row_sets()", nil)
		if err != nil {
			t.Fatalf("executeQuery: %v", err)
		}
		results, ok := result.([]any)
		if !ok || len(results) != 3 {
			t.Fatalf("multi-set CALL result = %#v", result)
		}
		first, _ := results[0].([]map[string]any)
		second, _ := results[1].([]map[string]any)
		if len(first) != 1 || len(second) != 2 {
			t.Fatalf("CALL row sets = %#v", results)
		}
		if _, ok := results[2].(map[string]any); !ok {
			t.Fatalf("CALL trailing header = %#v", results[2])
		}
	})
}

func TestCharsetFallbackContinuesAfterRejectedClientCharset(t *testing.T) {
	if !isMySQLCharsetFallbackError(&mysqlDriver.MySQLError{Number: 1231}) {
		t.Fatal("error 1231 should allow the next charset fallback")
	}
	if isMySQLCharsetFallbackError(&mysqlDriver.MySQLError{Number: 1045}) {
		t.Fatal("authentication failure must remain fatal")
	}
}

func TestExecuteQueryNamedParamsTrackSQLModeChanges(t *testing.T) {
	conn := &fakeMySQLConn{queryRows: []driver.Rows{
		&fakeMySQLRows{cols: []string{"sql_mode"}, values: [][]driver.Value{{[]byte("NO_BACKSLASH_ESCAPES")}}},
	}}
	_, err := executeQuery(context.Background(), fakeMySQLDB(conn),
		"SET SESSION sql_mode=''; INSERT INTO files(path) VALUES (:path)",
		nil,
		map[string]any{"path": `C:\new`},
	)
	if err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	if len(conn.execs) != 2 {
		t.Fatalf("execs = %#v", conn.execs)
	}
	want := `INSERT INTO files(path) VALUES ('C:\\new')`
	if conn.execs[1] != want {
		t.Fatalf("expanded insert = %q, want %q", conn.execs[1], want)
	}
}

func TestExecuteQueryNamedParamsTrackParameterizedSQLMode(t *testing.T) {
	conn := &fakeMySQLConn{queryRows: []driver.Rows{
		&fakeMySQLRows{cols: []string{"sql_mode"}, values: [][]driver.Value{{[]byte("NO_BACKSLASH_ESCAPES")}}},
	}}
	_, err := executeQuery(context.Background(), fakeMySQLDB(conn),
		"SET SESSION sql_mode=:mode; INSERT INTO files(path) VALUES (:path)",
		nil,
		map[string]any{"mode": "", "path": `C:\new`},
	)
	if err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	if len(conn.execs) != 2 {
		t.Fatalf("execs = %#v", conn.execs)
	}
	want := `INSERT INTO files(path) VALUES ('C:\\new')`
	if conn.execs[1] != want {
		t.Fatalf("expanded insert = %q, want %q", conn.execs[1], want)
	}
}

func TestExecuteQueryNamedSQLModeControlsLaterStatementSplitting(t *testing.T) {
	conn := &fakeMySQLConn{queryRows: []driver.Rows{
		&fakeMySQLRows{cols: []string{"sql_mode"}, values: [][]driver.Value{{[]byte("NO_BACKSLASH_ESCAPES")}}},
		&fakeMySQLRows{cols: []string{"note", "label"}, values: [][]driver.Value{{[]byte("it's; ready"), []byte("x")}}},
	}}
	_, err := executeQuery(context.Background(), fakeMySQLDB(conn),
		"SET SESSION sql_mode=:mode; SELECT 'it\\'s; ready' AS note, :label AS label",
		nil,
		map[string]any{"mode": "", "label": "x"},
	)
	if err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	if len(conn.execs) != 1 || len(conn.queries) != 2 {
		t.Fatalf("execs = %#v queries = %#v", conn.execs, conn.queries)
	}
	want := `SELECT 'it\'s; ready' AS note, 'x' AS label`
	if conn.queries[1] != want {
		t.Fatalf("select = %q, want %q", conn.queries[1], want)
	}
}

func TestMySQLStatementSQLModeIgnoresNonSessionTargets(t *testing.T) {
	tests := []struct {
		statement string
		changed   bool
		mode      bool
	}{
		{"SET sql_mode='NO_BACKSLASH_ESCAPES'", true, true},
		{"SET SESSION sql_mode='NO_BACKSLASH_ESCAPES'", true, true},
		{"SET @@sql_mode='NO_BACKSLASH_ESCAPES'", true, true},
		{"SET @@session.sql_mode='NO_BACKSLASH_ESCAPES'", true, true},
		{"SET GLOBAL sql_mode='NO_BACKSLASH_ESCAPES'", false, false},
		{"SET @@global.sql_mode='NO_BACKSLASH_ESCAPES'", false, false},
		{"SET @sql_mode='NO_BACKSLASH_ESCAPES'", false, false},
	}
	for _, tt := range tests {
		mode, changed := mysqlStatementSQLMode(tt.statement, false)
		if changed != tt.changed || mode != tt.mode {
			t.Errorf("%s: mode/changed = %v/%v, want %v/%v", tt.statement, mode, changed, tt.mode, tt.changed)
		}
	}
}

func TestExecuteQueryGlobalSQLModeDoesNotControlSessionSplitting(t *testing.T) {
	conn := &fakeMySQLConn{queryRows: []driver.Rows{
		&fakeMySQLRows{cols: []string{"sql_mode"}, values: [][]driver.Value{{[]byte("")}}},
		&fakeMySQLRows{cols: []string{"note"}, values: [][]driver.Value{{[]byte("it's; ready")}}},
	}}
	_, err := executeQuery(context.Background(), fakeMySQLDB(conn),
		"SET GLOBAL sql_mode=:mode; SELECT 'it\\'s; ready' AS note",
		nil,
		map[string]any{"mode": "NO_BACKSLASH_ESCAPES"},
	)
	if err != nil {
		t.Fatalf("executeQuery: %v", err)
	}
	if len(conn.execs) != 1 || len(conn.queries) != 2 {
		t.Fatalf("execs = %#v queries = %#v", conn.execs, conn.queries)
	}
	want := `SELECT 'it\'s; ready' AS note`
	if conn.queries[1] != want {
		t.Fatalf("select = %q, want %q", conn.queries[1], want)
	}
}
