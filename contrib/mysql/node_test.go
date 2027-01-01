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

type fakeMySQLRows struct {
	cols     []string
	types    []string
	values   [][]driver.Value
	index    int
	closeErr error
}

func (r *fakeMySQLRows) Columns() []string { return r.cols }
func (r *fakeMySQLRows) Close() error      { return r.closeErr }
func (r *fakeMySQLRows) ColumnTypeDatabaseTypeName(i int) string {
	if i < len(r.types) {
		return r.types[i]
	}
	return ""
}
func (r *fakeMySQLRows) Next(dest []driver.Value) error {
	if r.index >= len(r.values) {
		return io.EOF
	}
	copy(dest, r.values[r.index])
	r.index++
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
	if _, err := buildConnectionSpec(map[string]any{"host": "h", "db": "d", "charset": "utf8mb4_unicode_ci"}); err != nil {
		t.Fatalf("buildConnectionSpec: %v", err)
	}
}
