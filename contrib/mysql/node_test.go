package mysql

import (
	"strings"
	"testing"

	nodestore "github.com/dracory/nodestore"
)

func TestBuildDSN(t *testing.T) {
	dsn := buildDSN(map[string]any{
		"host": "db.example.com", "port": "3306", "db": "kuikie_live",
		"user": "u", "password": "p", "charset": "UTF8", "tz": "+00:00",
	})
	want := "u:p@tcp(db.example.com:3306)/kuikie_live?charset=utf8&parseTime=true&loc=UTC&multiStatements=true&timeout=30s&tls=true"
	if dsn != want {
		t.Fatalf("dsn = %q", dsn)
	}
}

func TestBuildDSNDefaults(t *testing.T) {
	dsn := buildDSN(map[string]any{"host": "h", "db": "d"})
	if !strings.Contains(dsn, "@tcp(h:3306)/d?") || !strings.Contains(dsn, "charset=utf8mb4") {
		t.Fatalf("dsn = %q", dsn)
	}
}

func TestBuildDSNTLSModes(t *testing.T) {
	for _, mode := range []string{"true", "false", "skip-verify", "preferred"} {
		dsn := buildDSN(map[string]any{"host": "h", "db": "d", "tlsMode": mode})
		if !strings.Contains(dsn, "tls="+mode) {
			t.Errorf("dsn for mode %q = %q", mode, dsn)
		}
	}
	dsn := buildDSN(map[string]any{"host": "h", "db": "d", "tlsMode": "invalid"})
	if !strings.Contains(dsn, "tls=true") {
		t.Fatalf("invalid direct tls mode should fail closed, dsn = %q", dsn)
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
