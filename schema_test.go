package tome

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

type SimpleTestConfig struct {
	Host    string `toml:"host" env:"HOST" env-default:"localhost" comment:"IP or domain"`
	Port    int    `toml:"port" env:"PORT" env-default:"8080"`
	Enabled bool   `toml:"enabled" env-default:"true"`
}

type DeepTestConfig struct {
	AppName   string        `toml:"app_name" env-default:"my-app"`
	CreatedAt time.Time     `toml:"created_at"`
	DB        *DBConfig     `toml:"database" env-prefix:"DB_"`
	Metrics   MetricsConfig `toml:"metrics"`
}

type DBConfig struct {
	DSN  string      `toml:"dsn" env:"DSN" env-default:"postgres://localhost"`
	Pool *PoolConfig `toml:"pool"`
}

type PoolConfig struct {
	MaxConns int `toml:"max_conns" env-default:"10" comment:"Max open connections"`
}

type MetricsConfig struct {
	Interval string `toml:"interval" env-default:"10s"`
}

type IgnoredFieldsConfig struct {
	ExportedField   string `toml:"exported" env-default:"ok"`
	unexportedField string `toml:"private" env-default:"should_skip"`
	IgnoredField    string `toml:"-" env-default:"should_skip"`
}

type InvalidMutualConfig struct {
	Host string `toml:"host" env-default:"localhost" fallback:"global.host"`
}

type RecursiveConfig struct {
	Next *RecursiveConfig `toml:"next"`
}

type ZeroValuesConfig struct {
	IntField   int            `toml:"int_field"`
	BoolField  bool           `toml:"bool_field"`
	StrField   string         `toml:"str_field"`
	SliceField []int          `toml:"slice_field"`
	MapField   map[string]any `toml:"map_field"`
}

func TestBuildSchema_Simple(t *testing.T) {
	schema, err := BuildSchema(reflect.TypeOf(SimpleTestConfig{}), "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(schema.Fields) != 3 {
		t.Fatalf("expected 3 fields, got %d", len(schema.Fields))
	}

	if schema.Fields[0].Key != "host" || schema.Fields[0].DefaultVal != "localhost" || schema.Fields[0].EnvVar != "HOST" {
		t.Errorf("unexpected host field: %+v", schema.Fields[0])
	}
	if schema.Fields[1].Key != "port" || schema.Fields[1].DefaultVal != "8080" {
		t.Errorf("unexpected port field: %+v", schema.Fields[1])
	}
}

func TestBuildSchema_DeepNestingAndScalarTime(t *testing.T) {
	schema, err := BuildSchema(reflect.TypeOf(DeepTestConfig{}), "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// app_name and created_at (time.Time treated as scalar, NOT a nested section)
	if len(schema.Fields) != 2 || schema.Fields[0].Key != "app_name" || schema.Fields[1].Key != "created_at" {
		t.Fatalf("expected [app_name created_at] at root, got: %+v", schema.Fields)
	}

	dbNode := schema.Child("database")
	if dbNode == nil {
		t.Fatal("missing nested child 'database'")
	}
	if !dbNode.IsOptional {
		t.Error("expected database (*DBConfig) to have IsOptional=true")
	}
	if dbNode.Fields[0].EnvVar != "DB_DSN" {
		t.Errorf("expected DB_DSN env var, got %q", dbNode.Fields[0].EnvVar)
	}

	poolNode := dbNode.Child("pool")
	if poolNode == nil || poolNode.Section != "database.pool" || !poolNode.IsOptional {
		t.Fatalf("unexpected pool node: %+v", poolNode)
	}
	if poolNode.Fields[0].Path != "database.pool.max_conns" {
		t.Errorf("unexpected path: %q", poolNode.Fields[0].Path)
	}

	metricsNode := schema.Child("metrics")
	if metricsNode == nil || metricsNode.IsOptional {
		t.Fatalf("unexpected metrics node: %+v", metricsNode)
	}
}

func TestBuildSchema_IgnoredFields(t *testing.T) {
	schema, err := BuildSchema(reflect.TypeOf(IgnoredFieldsConfig{}), "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(schema.Fields) != 1 || schema.Fields[0].Key != "exported" {
		t.Fatalf("unexpected fields: %+v", schema.Fields)
	}
}

func TestBuildSchema_MutualExclusivity(t *testing.T) {
	_, err := BuildSchema(reflect.TypeOf(InvalidMutualConfig{}), "")
	if err == nil || !strings.Contains(err.Error(), "mutual exclusivity violation") {
		t.Fatalf("expected mutual exclusivity error, got: %v", err)
	}
}

func TestBuildSchema_RecursiveStructGuard(t *testing.T) {
	_, err := BuildSchema(reflect.TypeOf(RecursiveConfig{}), "")
	if err == nil || !strings.Contains(err.Error(), "recursive struct type") {
		t.Fatalf("expected recursive struct error, got: %v", err)
	}
}

func TestGetZeroValueString(t *testing.T) {
	schema, err := BuildSchema(reflect.TypeOf(ZeroValuesConfig{}), "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := map[string]string{
		"int_field":   "0",
		"bool_field":  "false",
		"str_field":   `""`,
		"slice_field": "[]",
		"map_field":   "{}",
	}
	for _, f := range schema.Fields {
		if got := GetZeroValueString(f.Kind); got != expected[f.Key] {
			t.Errorf("field %s: got %q, want %q", f.Key, got, expected[f.Key])
		}
	}
}

func TestBuildSchema_NilType(t *testing.T) {
	_, err := BuildSchema(nil, "")
	if err == nil || !strings.Contains(err.Error(), "config: schema target type cannot be nil") {
		t.Fatalf("expected nil type error, got: %v", err)
	}
}
