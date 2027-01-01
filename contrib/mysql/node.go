// Package mysql is a LEGACY contrib-compatibility port of
// node-red-node-mysql: the "MySQLdatabase" connection-config node and
// the "mysql" query node used inside the legacy DB subflow.
//
// This is not a strategic node. The nodebase "db" node (neat DSN,
// multi-driver, static config SQL) is the recommended path for new
// flows; this package exists only so imported legacy flows keep
// working. Do not redesign it; changes should stay limited to migration
// and security compatibility. New flows should prefer db.
//
// Contrib semantics replicated:
//   - MySQLdatabase holds host/port/db/tz/charset plus user/password
//     credentials (registered as credential keys so they stay out of
//     exported flow documents).
//   - mysql executes msg.topic (the SQL string — in Kuikie flows always
//     produced by sqlstring-format) with msg.payload as bind values:
//     an array binds positionally to '?' placeholders; an object binds
//     to ':name' placeholders; anything else runs the query verbatim.
//     Row results replace msg.payload; write statements instead expose the
//     mysql2-style result header (insertId/affectedRows), and batches expose
//     one result per statement.
//
// Migration note: flowimport rewrites each "mysql" node's "mydb"
// reference into inline host/port/db/tz/charset fields, because
// subflow expansion re-mints inner node ids and a config-node reference
// would dangle. Inline user/password are credential-typed and resolved
// through the node credential store — there is deliberately no env-var
// credential fallback.
package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "embed"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
	mysqlDriver "github.com/go-sql-driver/mysql"
)

//go:embed editor.html
var editorHTML string

func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        "MySQLdatabase",
			Name:        "MySQL Config (legacy)",
			Description: "LEGACY contrib compat: MySQL connection settings shared by mysql nodes (port of node-red-node-mysql config node). Prefer the db node for new flows.",
			Icon:        "database",
			Category:    "storage",
			Set:         "legacy",
			Schema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"host":    map[string]interface{}{"type": "string", "title": "Host"},
					"port":    map[string]interface{}{"type": "string", "title": "Port"},
					"db":      map[string]interface{}{"type": "string", "title": "Database"},
					"tz":      map[string]interface{}{"type": "string", "title": "Timezone"},
					"charset": map[string]interface{}{"type": "string", "title": "Charset"},
					"tlsMode": map[string]interface{}{
						"type": "string", "title": "TLS Mode", "default": "true",
						"enum":        []string{"true", "false", "skip-verify", "preferred"},
						"description": "true verifies the server certificate (default); false disables encryption; skip-verify encrypts without certificate verification; preferred uses TLS only when advertised and does not verify the server certificate",
					},
					"user":     map[string]interface{}{"type": "string", "title": "User", "format": "credential"},
					"password": map[string]interface{}{"type": "string", "title": "Password", "format": "credential"},
				},
			},
			EditorHTML: editorHTML,
		},
		Factory: configFactory,
	})
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        "mysql",
			Name:        "MySQL (legacy)",
			Description: "LEGACY contrib compat: runs msg.topic as a SQL query with msg.payload as bind values (port of node-red-node-mysql). Prefer the db node for new flows.",
			Icon:        "database",
			Category:    "storage",
			Set:         "legacy",
			Schema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"host":    map[string]interface{}{"type": "string", "title": "Host"},
					"port":    map[string]interface{}{"type": "string", "title": "Port"},
					"db":      map[string]interface{}{"type": "string", "title": "Database"},
					"tz":      map[string]interface{}{"type": "string", "title": "Timezone"},
					"charset": map[string]interface{}{"type": "string", "title": "Charset"},
					"tlsMode": map[string]interface{}{
						"type": "string", "title": "TLS Mode", "default": "true",
						"enum":        []string{"true", "false", "skip-verify", "preferred"},
						"description": "true verifies the server certificate (default); false disables encryption; skip-verify encrypts without certificate verification; preferred uses TLS only when advertised and does not verify the server certificate",
					},
					"user":     map[string]interface{}{"type": "string", "title": "User", "format": "credential"},
					"password": map[string]interface{}{"type": "string", "title": "Password", "format": "credential"},
					"mydb": map[string]interface{}{
						"type":        "string",
						"title":       "MySQL Config (legacy)",
						"description": "Id of a MySQLdatabase config node; used only when inline fields are empty",
					},
				},
			},
			EditorHTML: editorHTML,
		},
		Factory: queryFactory,
	})

	// user/password are credentials on both node types: masked in the
	// editor, stored outside the flow document, merged at deploy.
	nodebase.RegisterCredentialKeys("MySQLdatabase", []string{"user", "password"})
	nodebase.RegisterCredentialKeys("mysql", []string{"user", "password"})
}

func configFactory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	return nodebase.NewPassThroughNode(n), nil
}

func queryFactory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := new(QueryConfig)
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	return NewQueryNode(n, c, e), nil
}

// flexString accepts Node-RED's string-or-number config values (the
// legacy MySQLdatabase "port" is exported as the string "3306").
type flexString string

// UnmarshalJSON accepts a JSON string or number.
func (f *flexString) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*f = flexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err == nil {
		*f = flexString(n.String())
		return nil
	}
	return fmt.Errorf("mysql: expected string or number, got %s", string(data))
}

// QueryConfig mirrors the contrib mysql node's configuration plus the
// inline connection fields the import rewrite fills in.
type QueryConfig struct {
	MyDB     string     `json:"mydb"`
	Host     string     `json:"host"`
	Port     flexString `json:"port"`
	DB       string     `json:"db"`
	TZ       string     `json:"tz"`
	Charset  string     `json:"charset"`
	TLSMode  string     `json:"tlsMode"`
	User     string     `json:"user"`
	Password string     `json:"password"`
}

// QueryNode executes msg.topic against the configured MySQL target.
type QueryNode struct {
	*nodebase.BaseNode
	config     *QueryConfig
	host       nodebase.NodeHost
	workflowID string
}

// NewQueryNode creates the executor.
func NewQueryNode(node nodestore.NodeInterface, config *QueryConfig, host nodebase.NodeHost) *QueryNode {
	return &QueryNode{
		BaseNode:   nodebase.NewBaseNode(node),
		config:     config,
		host:       host,
		workflowID: node.GetWorkflowID(),
	}
}

// Validate requires either inline connection fields or a mydb
// reference to a MySQLdatabase config node.
func (n *QueryNode) Validate() error {
	if n.config.Host == "" && n.config.MyDB == "" {
		return fmt.Errorf("mysql: host or mydb config reference is required")
	}
	if _, err := normalizeTLSMode(n.config.TLSMode); err != nil {
		return err
	}
	return nil
}

// configNodeLookupper is the optional host seam used to read a
// referenced config node including its injected credential values —
// same pattern as nodebase.lookupConfigNode (unexported there).
type configNodeLookupper interface {
	LookupNodeForConfig(workflowID, nodeID string) (nodestore.NodeInterface, bool)
}

// lookupConfigNode resolves ref through the credential-preserving host
// seam when available, else through NodeHost.LookupNode.
func lookupConfigNode(host nodebase.NodeHost, workflowID, ref string) (nodestore.NodeInterface, bool) {
	if host == nil {
		return nil, false
	}
	if l, ok := host.(configNodeLookupper); ok {
		return l.LookupNodeForConfig(workflowID, ref)
	}
	return host.LookupNode(workflowID, ref)
}

// unmaskCredential converts a credential sentinel back to empty so a
// masked value is never dialed as a literal password.
func unmaskCredential(v string) string {
	if nodestore.IsCredentialSentinel(v) {
		return ""
	}
	return v
}

// pools caches *sql.DB per DSN — executors are rebuilt per message, so
// the pool must outlive them, and identical inlined configs share one.
var pools sync.Map // dsn -> *sql.DB

// Execute resolves the connection target, runs the query, and replaces
// msg.payload with the result rows.
func (n *QueryNode) Execute(ctx context.Context, input nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if input == nil {
		return nil, fmt.Errorf("mysql: nil input message")
	}
	spec, err := n.resolveConnection()
	if err != nil {
		return nil, err
	}
	db, err := poolFor(spec)
	if err != nil {
		return nil, err
	}

	query, _ := input.GetMetadata()["topic"].(string)
	if query == "" {
		if s, ok := input.GetPayload().(string); ok {
			query = s
		}
	}
	if query == "" {
		return nil, fmt.Errorf("mysql: msg.topic is not a string")
	}

	args, named := bindArgs(input.GetPayload())
	result, err := executeQuery(ctx, db, query, args, named)
	if err != nil {
		if os.Getenv("NODERUN_DEBUG_SQL") == "1" {
			return nil, fmt.Errorf("mysql query failed: %w\nquery: %s\nargs: %v", err, query, args)
		}
		return nil, fmt.Errorf("mysql query failed: %w", err)
	}
	return input.SetPayload(result), nil
}

// resolveConnection merges inline config fields with an optional referenced
// MySQLdatabase config node (legacy mydb path). Credentials resolve
// only through the node credential store — no env-var fallback.
func (n *QueryNode) resolveConnection() (connectionSpec, error) {
	fields := map[string]any{
		"host":     n.config.Host,
		"port":     string(n.config.Port),
		"db":       n.config.DB,
		"tz":       n.config.TZ,
		"charset":  n.config.Charset,
		"tlsMode":  n.config.TLSMode,
		"user":     unmaskCredential(n.config.User),
		"password": unmaskCredential(n.config.Password),
	}
	if n.config.MyDB != "" {
		cfgNode, ok := lookupConfigNode(n.host, n.workflowID, n.config.MyDB)
		if !ok || cfgNode == nil {
			return connectionSpec{}, fmt.Errorf("mysql: config node %q not found", n.config.MyDB)
		}
		d := cfgNode.GetData()
		for _, k := range []string{"host", "port", "db", "tz", "charset", "tlsMode", "user", "password"} {
			if s := unmaskCredential(stringOf(d[k])); s != "" {
				fields[k] = s
			}
		}
	}
	// A referenced MySQLdatabase config node overrides inline fields —
	// it is the contrib source of truth; inline fields are the import
	// rewrite's materialization of it. Credentials resolve only through
	// the node credential store.
	return buildConnectionSpec(fields)
}

// connectionSpec carries the structured driver config used to open the
// connector plus a deterministic cache key for pooling. Structured config is
// required for fixed-offset locations: time.LoadLocation cannot parse
// "+05:30", but a connector can use time.FixedZone directly.
type connectionSpec struct {
	key     string
	config  *mysqlDriver.Config
	configs []*mysqlDriver.Config
}

// poolFor builds (once) and returns the shared *sql.DB for a connection spec.
func poolFor(spec connectionSpec) (*sql.DB, error) {
	if v, ok := pools.Load(spec.key); ok {
		return v.(*sql.DB), nil
	}
	configs := spec.configs
	if len(configs) == 0 && spec.config != nil {
		configs = []*mysqlDriver.Config{spec.config}
	}
	if len(configs) == 0 {
		return nil, fmt.Errorf("mysql: connection config missing")
	}
	connectors := make([]driver.Connector, 0, len(configs))
	for _, cfg := range configs {
		connector, err := mysqlDriver.NewConnector(cfg)
		if err != nil {
			return nil, fmt.Errorf("mysql: connector: %w", err)
		}
		connectors = append(connectors, connector)
	}
	var connector driver.Connector = connectors[0]
	if len(connectors) > 1 {
		connector = mysqlFallbackConnector{connectors: connectors}
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(10)
	actual, _ := pools.LoadOrStore(spec.key, db)
	return actual.(*sql.DB), nil
}

type mysqlFallbackConnector struct {
	connectors []driver.Connector
}

func (c mysqlFallbackConnector) Connect(ctx context.Context) (driver.Conn, error) {
	var lastErr error
	for _, connector := range c.connectors {
		conn, err := connector.Connect(ctx)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if !isMySQLCharsetFallbackError(err) {
			return nil, err
		}
	}
	return nil, lastErr
}

func (c mysqlFallbackConnector) Driver() driver.Driver {
	return mysqlDriver.MySQLDriver{}
}

func isMySQLCharsetFallbackError(err error) bool {
	var mysqlErr *mysqlDriver.MySQLError
	if !errors.As(err, &mysqlErr) {
		return false
	}
	return mysqlErr.Number == 1115 || mysqlErr.Number == 1231 || mysqlErr.Number == 1273
}

// normalizeTLSMode validates the go-sql-driver TLS modes exposed by the
// legacy node. Empty means secure-by-default certificate verification.
func normalizeTLSMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "true":
		return "true", nil
	case "false", "skip-verify", "preferred":
		return strings.ToLower(strings.TrimSpace(mode)), nil
	default:
		return "", fmt.Errorf("mysql: unsupported tls mode %q (want true, false, skip-verify, or preferred)", mode)
	}
}

// buildConnectionSpec converts connection fields to structured
// go-sql-driver configuration. tz accepts UTC/Z, IANA location names, and
// fixed numeric offsets such as +05:30 or -04:00.
func buildConnectionSpec(d map[string]any) (connectionSpec, error) {
	host := stringOf(d["host"])
	port := stringOf(d["port"])
	if port == "" {
		port = "3306"
	}
	charset := strings.ToLower(stringOf(d["charset"]))
	if charset == "" {
		charset = "utf8mb4"
	}
	tlsMode, err := normalizeTLSMode(stringOf(d["tlsMode"]))
	if err != nil {
		return connectionSpec{}, err
	}
	location, err := parseMySQLLocation(stringOf(d["tz"]))
	if err != nil {
		return connectionSpec{}, err
	}

	charsets, err := normalizeMySQLCharsetList(charset)
	if err != nil {
		return connectionSpec{}, err
	}
	hasExplicitCollation := false
	for _, item := range charsets {
		if item.collation != "" {
			hasExplicitCollation = true
			break
		}
	}
	groups := charsets
	if !hasExplicitCollation {
		names := make([]string, len(charsets))
		for i, item := range charsets {
			names[i] = item.charset
		}
		// Without explicit collations the driver can safely use its normal
		// comma-separated charset fallback list in one connection attempt.
		groups = []mysqlCharsetCollation{{charset: strings.Join(names, ",")}}
	}

	configs := make([]*mysqlDriver.Config, 0, len(groups))
	keyParts := make([]string, 0, len(groups))
	for _, group := range groups {
		// Parse the charset through the driver's DSN parser rather than the
		// structured Charset option: the parser initializes the driver's private
		// charset fallback representation correctly.
		cfg, err := mysqlDriver.ParseDSN("/?charset=" + group.charset)
		if err != nil {
			return connectionSpec{}, fmt.Errorf("mysql: charset %q: %w", group.charset, err)
		}
		cfg.User = stringOf(d["user"])
		cfg.Passwd = stringOf(d["password"])
		cfg.Net = "tcp"
		cfg.Addr = host + ":" + port
		cfg.DBName = stringOf(d["db"])
		cfg.ParseTime = true
		cfg.MultiStatements = true
		// The reference mysql2 query API formats positional parameters on the
		// client. Interpolation also keeps multi-statement batches on the text
		// protocol; MySQL prepared statements cannot execute those batches. The
		// driver refuses interpolation for legacy multibyte charsets where
		// backslash escaping is unsafe, so those connections use the prepared
		// protocol instead of failing at connect time.
		cfg.InterpolateParams = mysqlCharsetListSafeForInterpolation(group.charset)
		cfg.Collation = group.collation
		cfg.Timeout = 30 * time.Second
		cfg.TLSConfig = tlsMode
		cfg.Loc = location
		configs = append(configs, cfg)
		// FormatDSN is a deterministic pool key here, not the connection mechanism;
		// append the exact zone name/offset because fixed-zone String values are not
		// guaranteed to round-trip through textual DSN parsing.
		keyParts = append(keyParts, fmt.Sprintf("%s|loc=%s", cfg.FormatDSN(), location.String()))
	}
	return connectionSpec{key: strings.Join(keyParts, "|fallback="), config: configs[0], configs: configs}, nil
}

func mysqlCharsetListSafeForInterpolation(charsets string) bool {
	for _, charset := range strings.Split(charsets, ",") {
		switch strings.ToLower(strings.TrimSpace(charset)) {
		case "big5", "sjis", "gbk", "cp932", "gb18030":
			return false
		}
	}
	return true
}

type mysqlCharsetCollation struct {
	charset   string
	collation string
}

func normalizeMySQLCharsetList(raw string) ([]mysqlCharsetCollation, error) {
	parts := strings.Split(raw, ",")
	out := make([]mysqlCharsetCollation, 0, len(parts))
	for _, part := range parts {
		part = strings.ToLower(strings.TrimSpace(part))
		if part == "" {
			return nil, fmt.Errorf("mysql: charset list %q contains an empty entry", raw)
		}
		if !validMySQLCharsetName(part) {
			return nil, fmt.Errorf("mysql: unsupported charset %q", part)
		}
		item := mysqlCharsetCollation{charset: part}
		// Node-RED configs sometimes carry a collation (utf8mb4_unicode_ci)
		// in the charset field. Keep it paired with its own charset so fallback
		// entries do not inherit an incompatible collation.
		if strings.Count(part, "_") >= 2 {
			item.collation = part
			item.charset = strings.SplitN(part, "_", 2)[0]
		}
		out = append(out, item)
	}
	return out, nil
}

func validMySQLCharsetName(part string) bool {
	for _, r := range part {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return part != ""
}

func parseMySQLLocation(tz string) (*time.Location, error) {
	switch strings.TrimSpace(tz) {
	case "", "Z", "UTC", "+00:00", "-00:00":
		return time.UTC, nil
	}
	tz = strings.TrimSpace(tz)
	if len(tz) == 6 && (tz[0] == '+' || tz[0] == '-') && tz[3] == ':' {
		hours, errHours := strconv.Atoi(tz[1:3])
		minutes, errMinutes := strconv.Atoi(tz[4:6])
		if errHours == nil && errMinutes == nil && hours <= 14 && minutes < 60 && (hours < 14 || minutes == 0) {
			offset := hours*3600 + minutes*60
			if tz[0] == '-' {
				offset = -offset
			}
			return time.FixedZone(tz, offset), nil
		}
	}
	location, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("mysql: unsupported timezone %q (want UTC, an IANA location, or ±hh:mm)", tz)
	}
	return location, nil
}

// bindArgs mirrors the contrib: []any payload binds positionally,
// map payload binds ':name' placeholders, anything else → no binds.
func bindArgs(payload any) ([]any, map[string]any) {
	switch v := payload.(type) {
	case []any:
		return v, nil
	case map[string]any:
		return nil, v
	default:
		return nil, nil
	}
}

// expandNamedParams replaces :key placeholders with escaped literals,
// mirroring the contrib's customQueryFormat. Scanning is lexical so names
// inside strings, quoted identifiers, and comments remain text.
func expandNamedParams(query string, values map[string]any, noBackslashEscapesOption ...bool) string {
	noBackslashEscapes := len(noBackslashEscapesOption) > 0 && noBackslashEscapesOption[0]
	var b strings.Builder
	state := byte(0) // 0 normal, '\'', '"', '`', line comment 'l', block comment 'b'
	for i := 0; i < len(query); i++ {
		c := query[i]
		var next byte
		if i+1 < len(query) {
			next = query[i+1]
		}
		switch state {
		case '\'':
			b.WriteByte(c)
			if c == '\\' && !noBackslashEscapes && i+1 < len(query) {
				i++
				b.WriteByte(query[i])
			} else if c == '\'' {
				state = 0
			}
			continue
		case '"':
			b.WriteByte(c)
			if c == '\\' && !noBackslashEscapes && i+1 < len(query) {
				i++
				b.WriteByte(query[i])
			} else if c == '"' {
				state = 0
			}
			continue
		case '`':
			b.WriteByte(c)
			if c == '`' {
				state = 0
			}
			continue
		case 'l':
			b.WriteByte(c)
			if c == '\n' {
				state = 0
			}
			continue
		case 'b':
			b.WriteByte(c)
			if c == '*' && next == '/' {
				i++
				b.WriteByte(query[i])
				state = 0
			}
			continue
		}

		if c == '\'' || c == '"' || c == '`' {
			state = c
			b.WriteByte(c)
			continue
		}
		if c == '-' && next == '-' && i+2 < len(query) && (query[i+2] == ' ' || query[i+2] == '\t' || query[i+2] == '\n' || query[i+2] == '\r') {
			state = 'l'
			b.WriteByte(c)
			continue
		}
		if c == '#' {
			state = 'l'
			b.WriteByte(c)
			continue
		}
		if c == '/' && next == '*' {
			state = 'b'
			b.WriteByte(c)
			continue
		}
		if c == ':' && i+1 < len(query) && isIdentStart(query[i+1]) {
			j := i + 1
			for j < len(query) && isIdentChar(query[j]) {
				j++
			}
			key := query[i+1 : j]
			if val, ok := values[key]; ok {
				b.WriteString(escapeValue(val, noBackslashEscapes))
			} else {
				b.WriteString(query[i:j])
			}
			i = j - 1
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isIdentChar(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

// escapeValue renders a bind value as a SQL literal for named params.
// The escaping mirrors mysql2/sqlstring rather than relying on quote
// doubling: backslashes and control bytes are significant in MySQL string
// literals and must not be able to terminate the literal.
func escapeValue(v any, noBackslashEscapesOption ...bool) string {
	noBackslashEscapes := len(noBackslashEscapesOption) > 0 && noBackslashEscapesOption[0]
	switch t := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case string:
		return escapeMySQLString(t, noBackslashEscapes)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(t), 'g', -1, 32)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case []byte:
		return "X" + escapeMySQLString(hexEncodeMySQL(t))
	case []any:
		parts := make([]string, len(t))
		for i, item := range t {
			if nested, ok := item.([]any); ok {
				parts[i] = "(" + escapeMySQLArray(nested, noBackslashEscapes) + ")"
			} else {
				parts[i] = escapeValue(item, noBackslashEscapes)
			}
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		keys := make([]string, 0, len(t))
		for key := range t {
			keys = append(keys, key)
		}
		sortMySQLKeys(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			parts = append(parts, escapeMySQLIdentifier(key)+" = "+escapeValue(t[key], noBackslashEscapes))
		}
		return strings.Join(parts, ", ")
	default:
		return escapeMySQLString(fmt.Sprint(t), noBackslashEscapes)
	}
}

func escapeMySQLArray(values []any, noBackslashEscapesOption ...bool) string {
	noBackslashEscapes := len(noBackslashEscapesOption) > 0 && noBackslashEscapesOption[0]
	parts := make([]string, len(values))
	for i, item := range values {
		if nested, ok := item.([]any); ok {
			parts[i] = "(" + escapeMySQLArray(nested, noBackslashEscapes) + ")"
		} else {
			parts[i] = escapeValue(item, noBackslashEscapes)
		}
	}
	return strings.Join(parts, ", ")
}

func escapeMySQLString(text string, noBackslashEscapesOption ...bool) string {
	noBackslashEscapes := len(noBackslashEscapesOption) > 0 && noBackslashEscapesOption[0]
	var b strings.Builder
	b.Grow(len(text)*2 + 2)
	b.WriteByte('\'')
	if noBackslashEscapes {
		for i := 0; i < len(text); i++ {
			if text[i] == '\'' {
				b.WriteString("''")
			} else {
				b.WriteByte(text[i])
			}
		}
		b.WriteByte('\'')
		return b.String()
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch c {
		case 0:
			b.WriteString(`\0`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case 0x1a:
			b.WriteString(`\Z`)
		case '"':
			b.WriteString(`\"`)
		case '\'':
			b.WriteString(`\'`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

func hexEncodeMySQL(data []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(data)*2)
	for i, c := range data {
		out[i*2] = digits[c>>4]
		out[i*2+1] = digits[c&0x0f]
	}
	return string(out)
}

func sortMySQLKeys(keys []string) {
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
}

// mysqlStatement is one statement in a multi-statement batch. The split is
// lexical only: it understands strings, quoted identifiers, and comments so
// semicolons and placeholders inside them do not affect batching.
type mysqlStatement struct {
	text               string
	placeholders       int
	returnsRows        bool
	noBackslashEscapes bool
}

func splitMySQLStatements(query string, noBackslashEscapesOption ...bool) []mysqlStatement {
	noBackslashEscapes := len(noBackslashEscapesOption) > 0 && noBackslashEscapesOption[0]
	return splitMySQLStatementsWithNamed(query, nil, noBackslashEscapes)
}

func splitMySQLStatementsWithNamed(query string, named map[string]any, noBackslashEscapes bool) []mysqlStatement {
	var out []mysqlStatement
	var b strings.Builder
	placeholders := 0
	state := byte(0) // 0 normal, '\'', '"', '`', line comment 'l', block comment 'b'
	for i := 0; i < len(query); i++ {
		c := query[i]
		var next byte
		if i+1 < len(query) {
			next = query[i+1]
		}
		switch state {
		case '\'':
			b.WriteByte(c)
			if c == '\\' && !noBackslashEscapes && i+1 < len(query) {
				i++
				b.WriteByte(query[i])
			} else if c == '\'' {
				if next == '\'' {
					i++
					b.WriteByte(query[i])
				} else {
					state = 0
				}
			}
			continue
		case '"':
			b.WriteByte(c)
			if c == '\\' && !noBackslashEscapes && i+1 < len(query) {
				i++
				b.WriteByte(query[i])
			} else if c == '"' {
				if next == '"' {
					i++
					b.WriteByte(query[i])
				} else {
					state = 0
				}
			}
			continue
		case '`':
			b.WriteByte(c)
			if c == '`' {
				if next == '`' {
					i++
					b.WriteByte(query[i])
				} else {
					state = 0
				}
			}
			continue
		case 'l':
			b.WriteByte(c)
			if c == '\n' {
				state = 0
			}
			continue
		case 'b':
			b.WriteByte(c)
			if c == '*' && next == '/' {
				i++
				b.WriteByte(query[i])
				state = 0
			}
			continue
		}

		if c == '\'' || c == '"' || c == '`' {
			state = c
			b.WriteByte(c)
			continue
		}
		if c == '-' && next == '-' && i+2 < len(query) && (query[i+2] == ' ' || query[i+2] == '\t' || query[i+2] == '\n' || query[i+2] == '\r') {
			state = 'l'
			b.WriteByte(c)
			continue
		}
		if c == '#' {
			state = 'l'
			b.WriteByte(c)
			continue
		}
		if c == '/' && next == '*' {
			state = 'b'
			b.WriteByte(c)
			continue
		}
		if c == '?' {
			placeholders++
			// mysql2 uses ?? as one identifier placeholder, not two value
			// placeholders. Preserve both bytes in the statement text.
			if next == '?' {
				b.WriteByte(c)
				i++
				b.WriteByte(query[i])
				continue
			}
		}
		if c == ';' {
			text := strings.TrimSpace(b.String())
			// Semicolons inside a CREATE PROCEDURE/FUNCTION/TRIGGER/EVENT
			// compound body belong to the definition. Once the outermost BEGIN
			// block closes, the semicolon terminates the CREATE statement and
			// later batch statements must be split normally again.
			if isMySQLProgramDefinition(text) && !mysqlProgramDefinitionComplete(text, noBackslashEscapes) {
				b.WriteByte(c)
				continue
			}
			if text != "" {
				out = append(out, mysqlStatement{text: text, placeholders: placeholders, returnsRows: mysqlStatementReturnsRows(text), noBackslashEscapes: noBackslashEscapes})
				modeText := text
				if named != nil {
					// A named sql_mode value changes how the remainder of the
					// raw batch must be lexed. Resolve just this completed SET
					// statement before scanning later statement boundaries.
					modeText = expandNamedParams(text, named, noBackslashEscapes)
				}
				if mode, changed := mysqlStatementSQLMode(modeText, noBackslashEscapes); changed {
					noBackslashEscapes = mode
				}
			}
			b.Reset()
			placeholders = 0
			continue
		}
		b.WriteByte(c)
	}
	text := strings.TrimSpace(b.String())
	if text != "" {
		out = append(out, mysqlStatement{text: text, placeholders: placeholders, returnsRows: mysqlStatementReturnsRows(text), noBackslashEscapes: noBackslashEscapes})
	}
	return out
}

func mysqlStatementSQLMode(statement string, noBackslashEscapesOption ...bool) (bool, bool) {
	noBackslashEscapes := len(noBackslashEscapesOption) > 0 && noBackslashEscapesOption[0]
	tokens := sqlLexTokens(statement, noBackslashEscapes)
	if len(tokens) == 0 || tokens[0].kind != 'w' || tokens[0].text != "set" {
		return false, false
	}
	for i, token := range tokens {
		if token.kind != 'w' || token.text != "sql_mode" {
			continue
		}
		start := 1
		for j := i - 1; j >= 1; j-- {
			if tokens[j].kind == 'p' && tokens[j].text == "," {
				start = j + 1
				break
			}
		}
		if !mysqlSQLModeTargetAffectsSession(tokens[start:i]) {
			continue
		}
		for j := i + 1; j < len(tokens); j++ {
			if (tokens[j].kind == 'p' && tokens[j].text == "=") || (tokens[j].kind == 'w' && tokens[j].text == "to") {
				for k := j + 1; k < len(tokens); k++ {
					if tokens[k].kind != 's' && tokens[k].kind != 'w' {
						return false, false
					}
					value := strings.ToUpper(tokens[k].text)
					return strings.Contains(value, "NO_BACKSLASH_ESCAPES"), true
				}
				return false, false
			}
			if tokens[j].kind == 'p' && tokens[j].text == "," {
				break
			}
		}
	}
	return false, false
}

func mysqlSQLModeTargetAffectsSession(lhs []sqlLexToken) bool {
	if len(lhs) == 0 {
		return true
	}
	if len(lhs) == 1 && lhs[0].kind == 'w' && (lhs[0].text == "session" || lhs[0].text == "local") {
		return true
	}
	if len(lhs) == 2 && lhs[0].kind == 'p' && lhs[0].text == "@" && lhs[1].kind == 'p' && lhs[1].text == "@" {
		return true
	}
	if len(lhs) == 4 && lhs[0].kind == 'p' && lhs[0].text == "@" && lhs[1].kind == 'p' && lhs[1].text == "@" &&
		lhs[2].kind == 'w' && (lhs[2].text == "session" || lhs[2].text == "local") &&
		lhs[3].kind == 'p' && lhs[3].text == "." {
		return true
	}
	return false
}

func isMySQLProgramDefinition(query string) bool {
	tokens := sqlLexTokens(query, false)
	if len(tokens) == 0 || tokens[0].kind != 'w' || tokens[0].text != "create" {
		return false
	}
	wordsSeen := 0
	for _, token := range tokens[1:] {
		if token.kind != 'w' {
			continue
		}
		wordsSeen++
		if wordsSeen > 24 {
			return false
		}
		switch token.text {
		case "procedure", "function", "trigger", "event":
			return true
		case "table", "view", "index", "database", "schema", "user", "role":
			return false
		}
	}
	return false
}

func mysqlProgramDefinitionComplete(statement string, noBackslashEscapesOption ...bool) bool {
	noBackslashEscapes := len(noBackslashEscapesOption) > 0 && noBackslashEscapesOption[0]
	tokens := sqlLexTokens(statement, noBackslashEscapes)
	var stack []string
	for i, token := range tokens {
		if token.kind != 'w' {
			continue
		}
		word := token.text
		if i > 0 && tokens[i-1].kind == 'p' && tokens[i-1].text == "." {
			continue
		}
		switch word {
		case "begin":
			stack = append(stack, "begin")
		case "case":
			if previousSQLWord(tokens, i) != "end" {
				stack = append(stack, "case")
			}
		case "if":
			if previousSQLWord(tokens, i) != "end" && mysqlIfStartsBlock(tokens, i) {
				stack = append(stack, "if")
			}
		case "loop", "while", "repeat":
			if previousSQLWord(tokens, i) != "end" {
				stack = append(stack, word)
			}
		case "end":
			companion := nextSQLWord(tokens, i)
			switch companion {
			case "case", "if", "loop", "while", "repeat":
				if len(stack) > 0 && stack[len(stack)-1] == companion {
					stack = stack[:len(stack)-1]
				}
			default:
				if len(stack) > 0 && (stack[len(stack)-1] == "case" || stack[len(stack)-1] == "begin") {
					stack = stack[:len(stack)-1]
				}
			}
		}
	}
	return len(stack) == 0
}

func previousSQLWord(tokens []sqlLexToken, index int) string {
	for i := index - 1; i >= 0; i-- {
		if tokens[i].kind == 'w' {
			return tokens[i].text
		}
		if tokens[i].kind != 'p' || tokens[i].text == ";" {
			return ""
		}
	}
	return ""
}

func nextSQLWord(tokens []sqlLexToken, index int) string {
	for i := index + 1; i < len(tokens); i++ {
		if tokens[i].kind == 'w' {
			return tokens[i].text
		}
		if tokens[i].kind != 'p' || tokens[i].text == ";" {
			return ""
		}
	}
	return ""
}

func mysqlIfStartsBlock(tokens []sqlLexToken, index int) bool {
	depth := 0
	for i := index + 1; i < len(tokens); i++ {
		token := tokens[i]
		if token.kind == 'p' {
			switch token.text {
			case "(":
				depth++
			case ")":
				if depth > 0 {
					depth--
				}
			case ";":
				if depth == 0 {
					return false
				}
			}
			continue
		}
		if depth == 0 && token.kind == 'w' {
			if token.text == "then" {
				return true
			}
			if token.text == "end" {
				return false
			}
		}
	}
	return false
}

func mysqlStatementReturnsRows(statement string) bool {
	words := sqlLeadingWords(statement, 1)
	if len(words) == 0 {
		return false
	}
	switch words[0] {
	case "select", "show", "describe", "desc", "explain", "table", "values", "call", "handler",
		"check", "analyze", "optimize", "repair":
		return true
	case "insert", "replace", "update", "delete":
		return sqlHasDepthZeroClause(statement, "returning")
	case "with":
		return withStatementReturnsRows(statement)
	default:
		return false
	}
}

func withStatementReturnsRows(statement string) bool {
	tokens := sqlLexTokens(statement, false)
	if len(tokens) == 0 || tokens[0].kind != 'w' || tokens[0].text != "with" {
		return false
	}
	i := 1
	if i < len(tokens) && tokens[i].kind == 'w' && tokens[i].text == "recursive" {
		i++
	}
	for i < len(tokens) {
		depth := 0
		foundAs := false
		for i < len(tokens) {
			token := tokens[i]
			if token.kind == 'p' {
				switch token.text {
				case "(":
					depth++
				case ")":
					if depth > 0 {
						depth--
					}
				}
			}
			if depth == 0 && token.kind == 'w' && token.text == "as" {
				foundAs = true
				i++
				break
			}
			i++
		}
		if !foundAs {
			return false
		}
		for i < len(tokens) && !(tokens[i].kind == 'p' && tokens[i].text == "(") {
			i++
		}
		if i >= len(tokens) {
			return false
		}
		depth = 1
		i++
		for i < len(tokens) && depth > 0 {
			if tokens[i].kind == 'p' {
				switch tokens[i].text {
				case "(":
					depth++
				case ")":
					depth--
				}
			}
			i++
		}
		if depth != 0 {
			return false
		}
		if i < len(tokens) && tokens[i].kind == 'p' && tokens[i].text == "," {
			i++
			continue
		}
		break
	}
	if i >= len(tokens) {
		return false
	}
	if tokens[i].kind == 'p' && tokens[i].text == "(" {
		return true
	}
	if tokens[i].kind != 'w' {
		return false
	}
	switch tokens[i].text {
	case "select", "table", "values":
		return true
	case "insert", "replace", "update", "delete":
		return sqlHasDepthZeroClause(statement[tokens[i].start:], "returning")
	}
	return false
}

func sqlHasDepthZeroClause(statement, want string) bool {
	words := sqlDepthZeroWords(statement)
	for i, word := range words {
		if word != want {
			continue
		}
		// In INSERT INTO returning / DELETE FROM returning / UPDATE returning,
		// the word is the target identifier, not a RETURNING clause.
		if i > 0 {
			switch words[i-1] {
			case "into", "from", "update":
				continue
			}
		}
		return true
	}
	return false
}

// sqlDepthZeroWords returns lowercase identifier-like words outside strings,
// quoted identifiers, comments, and parenthesized subqueries. It is lexical,
// not a SQL parser; it only supports the statement-kind distinctions needed
// for mysql2 result compatibility.
func sqlDepthZeroWords(statement string) []string {
	return sqlWords(statement, true)
}

type sqlLexToken struct {
	text  string
	kind  byte // w word, q quoted identifier, s string, p punctuation
	start int
}

func sqlLexTokens(statement string, noBackslashEscapes bool) []sqlLexToken {
	var out []sqlLexToken
	for i := 0; i < len(statement); {
		c := statement[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		var next byte
		if i+1 < len(statement) {
			next = statement[i+1]
		}
		if c == '-' && next == '-' && i+2 < len(statement) && (statement[i+2] == ' ' || statement[i+2] == '\t' || statement[i+2] == '\n' || statement[i+2] == '\r') {
			if end := strings.IndexByte(statement[i+2:], '\n'); end >= 0 {
				i += end + 3
			} else {
				i = len(statement)
			}
			continue
		}
		if c == '#' {
			if end := strings.IndexByte(statement[i+1:], '\n'); end >= 0 {
				i += end + 2
			} else {
				i = len(statement)
			}
			continue
		}
		if c == '/' && next == '*' {
			if end := strings.Index(statement[i+2:], "*/"); end >= 0 {
				i += end + 4
			} else {
				i = len(statement)
			}
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			j := i + 1
			var content strings.Builder
			closed := false
			for j < len(statement) {
				ch := statement[j]
				if quote != '`' && ch == '\\' && !noBackslashEscapes && j+1 < len(statement) {
					content.WriteByte(ch)
					content.WriteByte(statement[j+1])
					j += 2
					continue
				}
				if ch == quote {
					if j+1 < len(statement) && statement[j+1] == quote {
						content.WriteByte(quote)
						j += 2
						continue
					}
					closed = true
					break
				}
				content.WriteByte(ch)
				j++
			}
			kind := byte('s')
			if quote == '`' {
				kind = 'q'
			}
			out = append(out, sqlLexToken{text: content.String(), kind: kind, start: i})
			if closed {
				i = j + 1
			} else {
				i = len(statement)
			}
			continue
		}
		if isIdentStart(c) || (c >= '0' && c <= '9') {
			end := i + 1
			for end < len(statement) && isIdentChar(statement[end]) {
				end++
			}
			out = append(out, sqlLexToken{text: strings.ToLower(statement[i:end]), kind: 'w', start: i})
			i = end
			continue
		}
		out = append(out, sqlLexToken{text: string(c), kind: 'p', start: i})
		i++
	}
	return out
}

func sqlWords(statement string, depthZeroOnly bool) []string {
	var out []string
	depth := 0
	for _, token := range sqlLexTokens(statement, false) {
		if token.kind == 'p' {
			switch token.text {
			case "(":
				depth++
			case ")":
				if depth > 0 {
					depth--
				}
			}
			continue
		}
		if depthZeroOnly && depth != 0 {
			continue
		}
		switch token.kind {
		case 'w':
			out = append(out, token.text)
		case 'q':
			out = append(out, "\x00"+token.text)
		}
	}
	return out
}

func sqlLeadingWords(sqlText string, limit int) []string {
	text := strings.TrimSpace(sqlText)
	for {
		trimmed := strings.TrimSpace(text)
		switch {
		case strings.HasPrefix(trimmed, "--"):
			if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
				text = trimmed[idx+1:]
				continue
			}
			return nil
		case strings.HasPrefix(trimmed, "#"):
			if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
				text = trimmed[idx+1:]
				continue
			}
			return nil
		case strings.HasPrefix(trimmed, "/*"):
			if idx := strings.Index(trimmed, "*/"); idx >= 0 {
				text = trimmed[idx+2:]
				continue
			}
			return nil
		}
		text = trimmed
		break
	}
	words := make([]string, 0, limit)
	for len(words) < limit {
		text = strings.TrimLeft(text, " \t\r\n(")
		if text == "" {
			break
		}
		end := 0
		for end < len(text) {
			c := text[end]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
				end++
				continue
			}
			break
		}
		if end == 0 {
			break
		}
		words = append(words, strings.ToLower(text[:end]))
		text = text[end:]
	}
	return words
}

func mysqlSessionNoBackslashEscapes(ctx context.Context, conn *sql.Conn) (bool, error) {
	rows, err := conn.QueryContext(ctx, "SELECT @@SESSION.sql_mode")
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return false, err
		}
		return false, fmt.Errorf("sql_mode query returned no rows")
	}
	var mode string
	if err := rows.Scan(&mode); err != nil {
		return false, err
	}
	return strings.Contains(strings.ToUpper(mode), "NO_BACKSLASH_ESCAPES"), nil
}

// executeQuery executes one or more MySQL statements and preserves the
// result-kind distinction of the reference mysql2 client: row-returning
// statements produce arrays of row objects, while writes produce result
// headers carrying insertId and affectedRows. Multi-statement batches produce
// one result entry per statement.
func executeQuery(ctx context.Context, db *sql.DB, query string, args []any, namedOption ...map[string]any) (any, error) {
	var named map[string]any
	if len(namedOption) > 0 {
		named = namedOption[0]
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	noBackslashEscapes := false
	if named != nil || strings.Contains(query, "\\") || strings.Contains(strings.ToLower(query), "sql_mode") {
		noBackslashEscapes, err = mysqlSessionNoBackslashEscapes(ctx, conn)
		if err != nil {
			return nil, fmt.Errorf("mysql: determine session sql_mode before parsing query: %w", err)
		}
	}
	statements := splitMySQLStatementsWithNamed(query, named, noBackslashEscapes)
	if len(statements) == 0 {
		return nil, fmt.Errorf("mysql: empty query")
	}
	needed := 0
	for _, statement := range statements {
		needed += statement.placeholders
	}
	if len(args) < needed {
		return nil, fmt.Errorf("mysql: query uses %d positional parameters but payload supplied %d", needed, len(args))
	}
	// mysql2's query formatting ignores surplus payload values. This matters
	// for migrated sqlstring-format flows: they leave the original array on
	// msg.payload even after every placeholder was already filled in topic.
	args = args[:needed]

	results := make([]any, 0, len(statements))
	offset := 0
	currentNoBackslashEscapes := noBackslashEscapes
	for _, statement := range statements {
		end := offset + statement.placeholders
		statementText := statement.text
		statementArgs := args[offset:end]
		if named != nil {
			// Expand after splitting so each statement uses the SQL mode in
			// effect at that point in the batch. A SET sql_mode statement can
			// itself be parameterized, so mode tracking is updated from the
			// expanded statement below rather than only from the raw batch.
			statementText = expandNamedParams(statementText, named, statement.noBackslashEscapes)
			statementArgs = nil
		}
		statementText, statementArgs, expandErr := expandMySQLListValues(statementText, statementArgs, statement.noBackslashEscapes)
		if expandErr != nil {
			return nil, expandErr
		}
		statementResult, err := executeMySQLStatement(ctx, conn, mysqlStatement{
			text:         statementText,
			placeholders: len(statementArgs),
			returnsRows:  statement.returnsRows,
		}, statementArgs)
		if err != nil {
			return nil, err
		}
		if mode, changed := mysqlStatementSQLMode(statementText, currentNoBackslashEscapes); changed {
			currentNoBackslashEscapes = mode
		}
		results = append(results, statementResult)
		offset = end
	}
	if len(results) == 1 {
		return results[0], nil
	}
	return results, nil
}

// expandMySQLListValues mirrors mysql2 query formatting: a positional
// array value expands into one placeholder per element rather than being
// rejected as an unsupported driver type. Scanning is lexical so question
// marks in strings, quoted identifiers, and comments are left untouched.
func expandMySQLListValues(query string, args []any, noBackslashEscapesOption ...bool) (string, []any, error) {
	noBackslashEscapes := len(noBackslashEscapesOption) > 0 && noBackslashEscapesOption[0]
	var b strings.Builder
	expanded := make([]any, 0, len(args))
	argIndex := 0
	state := byte(0) // 0 normal, '\'', '"', '`', line comment 'l', block comment 'b'
	for i := 0; i < len(query); i++ {
		c := query[i]
		var next byte
		if i+1 < len(query) {
			next = query[i+1]
		}
		switch state {
		case '\'':
			b.WriteByte(c)
			if c == '\\' && !noBackslashEscapes && i+1 < len(query) {
				i++
				b.WriteByte(query[i])
			} else if c == '\'' {
				if next == '\'' {
					i++
					b.WriteByte(query[i])
				} else {
					state = 0
				}
			}
			continue
		case '"':
			b.WriteByte(c)
			if c == '\\' && !noBackslashEscapes && i+1 < len(query) {
				i++
				b.WriteByte(query[i])
			} else if c == '"' {
				if next == '"' {
					i++
					b.WriteByte(query[i])
				} else {
					state = 0
				}
			}
			continue
		case '`':
			b.WriteByte(c)
			if c == '`' {
				if next == '`' {
					i++
					b.WriteByte(query[i])
				} else {
					state = 0
				}
			}
			continue
		case 'l':
			b.WriteByte(c)
			if c == '\n' {
				state = 0
			}
			continue
		case 'b':
			b.WriteByte(c)
			if c == '*' && next == '/' {
				i++
				b.WriteByte(query[i])
				state = 0
			}
			continue
		}

		if c == '\'' || c == '"' || c == '`' {
			state = c
			b.WriteByte(c)
			continue
		}
		if c == '-' && next == '-' && i+2 < len(query) && (query[i+2] == ' ' || query[i+2] == '\t' || query[i+2] == '\n' || query[i+2] == '\r') {
			state = 'l'
			b.WriteByte(c)
			continue
		}
		if c == '#' {
			state = 'l'
			b.WriteByte(c)
			continue
		}
		if c == '/' && next == '*' {
			state = 'b'
			b.WriteByte(c)
			continue
		}
		if c != '?' {
			b.WriteByte(c)
			continue
		}
		if argIndex >= len(args) {
			return "", nil, fmt.Errorf("mysql: query has more positional parameters than supplied values")
		}
		if next == '?' {
			b.WriteString(escapeMySQLIdentifier(args[argIndex]))
			i++
			argIndex++
			continue
		}
		value := reflect.ValueOf(args[argIndex])
		if value.IsValid() && (value.Kind() == reflect.Slice || value.Kind() == reflect.Array) && value.Type().Elem().Kind() != reflect.Uint8 {
			fragment, values := mysqlListPlaceholderFragment(value)
			b.WriteString(fragment)
			expanded = append(expanded, values...)
		} else {
			b.WriteByte('?')
			expanded = append(expanded, args[argIndex])
		}
		argIndex++
	}
	if argIndex != len(args) {
		return "", nil, fmt.Errorf("mysql: query has fewer positional parameters than supplied values")
	}
	return b.String(), expanded, nil
}

func mysqlListPlaceholderFragment(value reflect.Value) (string, []any) {
	count := value.Len()
	if count == 0 {
		return "", nil
	}
	parts := make([]string, count)
	var values []any
	for i := 0; i < count; i++ {
		item := value.Index(i).Interface()
		itemValue := reflect.ValueOf(item)
		if itemValue.IsValid() && (itemValue.Kind() == reflect.Slice || itemValue.Kind() == reflect.Array) && itemValue.Type().Elem().Kind() != reflect.Uint8 {
			nested, nestedValues := mysqlListPlaceholderFragment(itemValue)
			parts[i] = "(" + nested + ")"
			values = append(values, nestedValues...)
		} else {
			parts[i] = "?"
			values = append(values, item)
		}
	}
	return strings.Join(parts, ","), values
}

func escapeMySQLIdentifier(v any) string {
	value := reflect.ValueOf(v)
	if value.IsValid() && (value.Kind() == reflect.Slice || value.Kind() == reflect.Array) && value.Type().Elem().Kind() != reflect.Uint8 {
		parts := make([]string, value.Len())
		for i := 0; i < value.Len(); i++ {
			parts[i] = escapeMySQLIdentifier(value.Index(i).Interface())
		}
		return strings.Join(parts, ", ")
	}
	text := fmt.Sprint(v)
	parts := strings.Split(text, ".")
	for i, part := range parts {
		if part == "*" {
			continue
		}
		parts[i] = "`" + strings.ReplaceAll(part, "`", "``") + "`"
	}
	return strings.Join(parts, ".")
}

// executeMySQLStatement uses database/sql rather than the raw driver so the
// driver's prepared-statement fallback still applies when client-side
// interpolation is unsafe for a legacy charset.
func executeMySQLStatement(ctx context.Context, conn *sql.Conn, statement mysqlStatement, args []any) (any, error) {
	if statement.returnsRows {
		rows, err := conn.QueryContext(ctx, statement.text, args...)
		if err != nil {
			return nil, err
		}
		if isMySQLCallStatement(statement.text) {
			sets, sawRowSet, readErr := readSQLRowSets(rows)
			closeErr := rows.Close()
			if readErr != nil {
				return nil, readErr
			}
			if closeErr != nil {
				return nil, closeErr
			}
			header, err := mysqlCallResultHeader(ctx, conn)
			if err != nil {
				return nil, err
			}
			if !sawRowSet {
				return header, nil
			}
			out := make([]any, 0, len(sets)+1)
			out = append(out, sets...)
			out = append(out, header)
			return out, nil
		}
		result, readErr := readSQLRows(rows)
		closeErr := rows.Close()
		if readErr != nil {
			return nil, readErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		return result, nil
	}

	res, err := conn.ExecContext(ctx, statement.text, args...)
	if err != nil {
		return nil, err
	}
	return mysqlResultHeader(res)
}

func isMySQLCallStatement(statement string) bool {
	words := sqlLeadingWords(statement, 1)
	return len(words) == 1 && words[0] == "call"
}

// mysqlCallResultHeader reads the procedure CALL's trailing affected-row
// state from the same session after its result stream has been consumed. It
// does not re-run the procedure. database/sql does not expose the final OK
// packet itself through *sql.Rows. That packet's insert id is zero for CALL:
// inserts inside the procedure belong to the routine, not to the CALL packet.
func mysqlCallResultHeader(ctx context.Context, conn *sql.Conn) (map[string]any, error) {
	var affectedRows int64
	if err := conn.QueryRowContext(ctx, "SELECT ROW_COUNT()").Scan(&affectedRows); err != nil {
		return nil, fmt.Errorf("mysql: read CALL result header: %w", err)
	}
	return map[string]any{"affectedRows": affectedRows, "insertId": int64(0)}, nil
}

func readSQLRowSets(rows *sql.Rows) ([]any, bool, error) {
	sets := make([]any, 0, 1)
	sawRowSet := false
	for {
		cols, err := rows.Columns()
		if err != nil {
			return nil, false, err
		}
		if len(cols) > 0 {
			sawRowSet = true
		}
		set, err := readCurrentSQLResultSet(rows)
		if err != nil {
			return nil, false, err
		}
		if len(cols) > 0 {
			sets = append(sets, set)
		}
		if !rows.NextResultSet() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return sets, sawRowSet, nil
}

func mysqlResultHeader(res sql.Result) (map[string]any, error) {
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	insertID, err := res.LastInsertId()
	if err != nil {
		insertID = 0
	}
	return map[string]any{
		"affectedRows": affected,
		"insertId":     insertID,
	}, nil
}

func readSQLRows(rows *sql.Rows) (any, error) {
	sets := make([]any, 0, 1)
	for {
		set, err := readCurrentSQLResultSet(rows)
		if err != nil {
			return nil, err
		}
		sets = append(sets, set)
		if !rows.NextResultSet() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(sets) == 1 {
		return sets[0], nil
	}
	return sets, nil
}

func readCurrentSQLResultSet(rows *sql.Rows) ([]map[string]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	types, _ := rows.ColumnTypes()
	// Node-RED parity: mysql2 yields a non-nil array for an empty result set.
	out := make([]map[string]any, 0)
	for rows.Next() {
		values := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			databaseType := ""
			if i < len(types) {
				databaseType = types[i].DatabaseTypeName()
			}
			row[c] = normalizeValue(values[i], databaseType)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// normalizeValue decodes driver values the way mysql2 does with
// jsonStrings:false: []byte text becomes string, JSON columns become decoded
// objects, and DECIMAL stays a string to avoid binary-float precision loss.
func normalizeValue(v any, databaseType string) any {
	switch t := v.(type) {
	case []byte:
		text := string(t)
		if strings.EqualFold(databaseType, "json") {
			var decoded any
			if err := json.Unmarshal(t, &decoded); err == nil {
				return decoded
			}
		}
		return text
	case string:
		if strings.EqualFold(databaseType, "json") {
			var decoded any
			if err := json.Unmarshal([]byte(t), &decoded); err == nil {
				return decoded
			}
		}
		return t
	case time.Time:
		return t.Format("2006-01-02 15:04:05")
	default:
		return v
	}
}

func stringOf(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case json.Number:
		return t.String()
	}
	return ""
}
