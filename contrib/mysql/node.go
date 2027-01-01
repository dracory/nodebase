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
//     Result rows replace msg.payload.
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
	"encoding/json"
	"fmt"
	"os"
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
	var rows []map[string]any
	if named != nil {
		query = expandNamedParams(query, named)
		rows, err = queryRows(ctx, db, query)
	} else {
		rows, err = queryRowsArgs(ctx, db, query, args)
	}
	if err != nil {
		if os.Getenv("NODERUN_DEBUG_SQL") == "1" {
			return nil, fmt.Errorf("mysql query failed: %w\nquery: %s\nargs: %v", err, query, args)
		}
		return nil, fmt.Errorf("mysql query failed: %w", err)
	}
	return input.SetPayload(rows), nil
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
	key    string
	config *mysqlDriver.Config
}

// poolFor builds (once) and returns the shared *sql.DB for a connection spec.
func poolFor(spec connectionSpec) (*sql.DB, error) {
	if v, ok := pools.Load(spec.key); ok {
		return v.(*sql.DB), nil
	}
	connector, err := mysqlDriver.NewConnector(spec.config)
	if err != nil {
		return nil, fmt.Errorf("mysql: connector: %w", err)
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(10)
	actual, _ := pools.LoadOrStore(spec.key, db)
	return actual.(*sql.DB), nil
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

	charset, err = normalizeMySQLCharsetList(charset)
	if err != nil {
		return connectionSpec{}, err
	}
	// Parse the charset through the driver's DSN parser rather than the
	// structured Charset option: the parser preserves comma-separated fallback
	// lists, while Charset(charset, "") stores the whole list as one name.
	cfg, err := mysqlDriver.ParseDSN("/?charset=" + charset)
	if err != nil {
		return connectionSpec{}, fmt.Errorf("mysql: charset %q: %w", charset, err)
	}
	cfg.User = stringOf(d["user"])
	cfg.Passwd = stringOf(d["password"])
	cfg.Net = "tcp"
	cfg.Addr = host + ":" + port
	cfg.DBName = stringOf(d["db"])
	cfg.ParseTime = true
	cfg.MultiStatements = true
	cfg.Timeout = 30 * time.Second
	cfg.TLSConfig = tlsMode
	cfg.Loc = location
	// FormatDSN is a deterministic pool key here, not the connection mechanism;
	// append the exact zone name/offset because fixed-zone String values are not
	// guaranteed to round-trip through textual DSN parsing.
	key := fmt.Sprintf("%s|loc=%s", cfg.FormatDSN(), location.String())
	return connectionSpec{key: key, config: cfg}, nil
}

func normalizeMySQLCharsetList(raw string) (string, error) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.ToLower(strings.TrimSpace(part))
		if part == "" {
			return "", fmt.Errorf("mysql: charset list %q contains an empty entry", raw)
		}
		for _, r := range part {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
				return "", fmt.Errorf("mysql: unsupported charset %q", part)
			}
		}
		out = append(out, part)
	}
	return strings.Join(out, ","), nil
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
// mirroring the contrib's customQueryFormat.
func expandNamedParams(query string, values map[string]any) string {
	var b strings.Builder
	for i := 0; i < len(query); i++ {
		if query[i] == ':' && i+1 < len(query) && isIdentStart(query[i+1]) {
			j := i + 1
			for j < len(query) && isIdentChar(query[j]) {
				j++
			}
			key := query[i+1 : j]
			if val, ok := values[key]; ok {
				b.WriteString(escapeValue(val))
			} else {
				b.WriteString(query[i:j])
			}
			i = j - 1
			continue
		}
		b.WriteByte(query[i])
	}
	return b.String()
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isIdentChar(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

// escapeValue renders a bind value as a SQL literal for named params.
func escapeValue(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case string:
		return "'" + strings.ReplaceAll(t, "'", "''") + "'"
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	default:
		return "'" + strings.ReplaceAll(fmt.Sprint(t), "'", "''") + "'"
	}
}

// queryRows runs a parameterless query and returns rows as
// []map[string]any with []byte text columns decoded to strings.
func queryRows(ctx context.Context, db *sql.DB, query string) ([]map[string]any, error) {
	return queryRowsArgs(ctx, db, query, nil)
}

func queryRowsArgs(ctx context.Context, db *sql.DB, query string, args []any) ([]map[string]any, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	// Node-RED parity: mysql2 always yields an array, so an empty
	// result set must be a non-nil empty slice — a nil payload becomes
	// undefined/null in JS and breaks downstream array consumers
	// (e.g. rows.findIndex throwing TypeError).
	out := make([]map[string]any, 0)
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			row[c] = normalizeValue(vals[i])
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// normalizeValue decodes driver values the way mysql2 does with
// jsonStrings:false: []byte text becomes string; everything else
// passes through.
func normalizeValue(v any) any {
	switch t := v.(type) {
	case []byte:
		return string(t)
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
