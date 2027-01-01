package mysql

import (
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
		map[string]any{"id": float64(5), "name": "O'Brien"},
	)
	want := "SELECT * FROM t WHERE id=5 AND name='O''Brien' AND note=':literal'"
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
		"it's":     "'it''s'",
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
