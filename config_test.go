package tome_test

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/blessed-go/tome"
)

type e2eNetworkConfig struct {
	ReadTimeout  time.Duration `toml:"read_timeout" env:"READ_TIMEOUT" env-default:"5s" comment:"Global read timeout"`
	WriteTimeout time.Duration `toml:"write_timeout" env:"WRITE_TIMEOUT" env-default:"10s"`
}

type e2eDBConfig struct {
	Host     string `toml:"host" env:"HOST" env-default:"localhost" comment:"Database host"`
	Port     int    `toml:"port" env:"PORT" env-default:"5432" comment:"Database port"`
	Username string `toml:"username" env:"USERNAME" env-default:"postgres"`
	PoolSize int    `toml:"pool_size" env:"POOL_SIZE" env-default:"10"`
}

type e2eTracingConfig struct {
	Endpoint   string  `toml:"endpoint" env:"ENDPOINT" env-default:"http://jaeger:14268"`
	SampleRate float64 `toml:"sample_rate" env:"SAMPLE_RATE" env-default:"0.5" comment:"Sampling rate (0.0 to 1.0)"`
}

type e2eAppConfig struct {
	e2eNetworkConfig

	AppName      string            `toml:"app_name" env:"APP_NAME" env-default:"super-service" comment:"Application display name"`
	Debug        bool              `toml:"debug" env:"DEBUG" env-default:"false" comment:"Enable verbose logging"`
	AllowedRoles []string          `toml:"allowed_roles" env:"ALLOWED_ROLES" env-default:"admin, 12, editor" comment:"User roles allowed to login"`
	ListenPorts  []int             `toml:"listen_ports" env:"LISTEN_PORTS" env-default:"8080, 8081" comment:"Public and internal ports"`
	BindAddr     netip.Addr        `toml:"bind_addr" env:"BIND_ADDR" env-default:"127.0.0.1"`
	SecretKey    string            `toml:"secret_key" env:"SECRET_KEY" env-required:"true" comment:"Application HMAC secret token"`
	RuntimeCache string            `toml:"-"`
	AdminTimeout time.Duration     `toml:"admin_timeout" fallback:"read_timeout" comment:"Inherited from NetworkConfig.read_timeout"`
	ReplicaDB    e2eDBConfig       `toml:"replica_db" env-prefix:"REPLICA_DB_" fallback:"primary_db" comment:"Replica (inherits from Primary)"`
	PrimaryDB    e2eDBConfig       `toml:"primary_db" env-prefix:"PRIMARY_DB_" fallback:"global_db" comment:"Primary (inherits from Global)"`
	GlobalDB     e2eDBConfig       `toml:"global_db" env-prefix:"GLOBAL_DB_" comment:"Root baseline database parameters"`
	Tracing      *e2eTracingConfig `toml:"tracing" env-prefix:"TRACING_" comment:"Optional distributed tracing integration"`
}

const exampleInitialTOML = `# === MY LOCAL DEV ENVIRONMENT ===
# Keep this line, testing custom ports

app_name = "my-custom-dev-service" # local name

secret_key = "super-secret-local-jwt"

[global_db]
host = "postgres.internal.company"
pool_size = 50

[primary_db]
# Override host only; port, username, and pool_size should inherit from global_db!
host = "pg-master-01.internal"

[replica_db]
# Host is overridden, while the rest should cascade from primary_db (and global_db)!
host = "pg-replica-01.internal"
`

func TestLoad_FullExampleAndIdempotentRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(exampleInitialTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	cfg1, err := tome.Load[e2eAppConfig](path, tome.WithAutoRepair(true), tome.WithLogger(&logBuf))
	if err != nil {
		t.Fatalf("first Load failed: %v", err)
	}

	assertExampleConfig(t, cfg1)

	// Verify on-disk repair preserved user comments and did NOT pollute fallback/optional sections.
	diskBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	disk := string(diskBytes)
	if !strings.Contains(disk, "# === MY LOCAL DEV ENVIRONMENT ===") {
		t.Error("top user comment was lost")
	}
	if !strings.Contains(disk, "# local name") {
		t.Error("inline user comment was lost")
	}
	if strings.Contains(disk, "[tracing]") {
		t.Errorf("optional [tracing] section must not be created by auto-repair:\n%s", disk)
	}
	if strings.Contains(disk, "admin_timeout") {
		t.Errorf("fallback key admin_timeout must not be materialized on disk:\n%s", disk)
	}

	// Second run on the already-repaired file must remain idempotent and keep fallback inheritance intact!
	var logBuf2 bytes.Buffer
	cfg2, err := tome.Load[e2eAppConfig](path, tome.WithAutoRepair(true), tome.WithLogger(&logBuf2))
	if err != nil {
		t.Fatalf("second Load failed: %v", err)
	}
	if strings.Contains(logBuf2.String(), "automatically patched") {
		t.Errorf("expected second run to be idempotent, got log:\n%s", logBuf2.String())
	}
	assertExampleConfig(t, cfg2)

	// Verify generated .example file is valid TOML when uncommented and deterministic.
	exampleBytes, err := os.ReadFile(path + ".example")
	if err != nil {
		t.Fatalf("missing .example file: %v", err)
	}
	uncommented := uncommentExample(string(exampleBytes))
	var parsedFromExample e2eAppConfig
	if _, err := toml.Decode(uncommented, &parsedFromExample); err != nil {
		t.Fatalf("uncommented .example is not valid TOML: %v\n--- TOML ---\n%s", err, uncommented)
	}
	if parsedFromExample.AppName != "super-service" {
		t.Errorf("example AppName = %q, want super-service", parsedFromExample.AppName)
	}
	if !reflect.DeepEqual(parsedFromExample.AllowedRoles, []string{"admin", "12", "editor"}) {
		t.Errorf("example AllowedRoles = %#v", parsedFromExample.AllowedRoles)
	}
}

func TestLoad_ProductionWithoutAutoRepair(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(exampleInitialTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := tome.Load[e2eAppConfig](path, tome.WithAutoRepair(false))
	if err != nil {
		t.Fatalf("prod Load failed: %v", err)
	}
	assertExampleConfig(t, cfg)
}

func assertExampleConfig(t *testing.T, cfg *e2eAppConfig) {
	t.Helper()
	if cfg.AppName != "my-custom-dev-service" {
		t.Errorf("AppName = %q, want my-custom-dev-service", cfg.AppName)
	}
	if cfg.ReadTimeout != 5*time.Second {
		t.Errorf("ReadTimeout = %v, want 5s", cfg.ReadTimeout)
	}
	if cfg.AdminTimeout != 5*time.Second {
		t.Errorf("AdminTimeout = %v, want 5s (inherited from read_timeout)", cfg.AdminTimeout)
	}
	if !reflect.DeepEqual(cfg.AllowedRoles, []string{"admin", "12", "editor"}) {
		t.Errorf("AllowedRoles = %#v", cfg.AllowedRoles)
	}
	if !reflect.DeepEqual(cfg.ListenPorts, []int{8080, 8081}) {
		t.Errorf("ListenPorts = %#v", cfg.ListenPorts)
	}
	if cfg.BindAddr != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("BindAddr = %v, want 127.0.0.1", cfg.BindAddr)
	}
	if cfg.GlobalDB.Host != "postgres.internal.company" || cfg.GlobalDB.Port != 5432 || cfg.GlobalDB.PoolSize != 50 {
		t.Errorf("unexpected GlobalDB: %+v", cfg.GlobalDB)
	}
	if cfg.PrimaryDB.Host != "pg-master-01.internal" || cfg.PrimaryDB.Port != 5432 || cfg.PrimaryDB.PoolSize != 50 || cfg.PrimaryDB.Username != "postgres" {
		t.Errorf("PrimaryDB did not inherit from GlobalDB: %+v", cfg.PrimaryDB)
	}
	if cfg.ReplicaDB.Host != "pg-replica-01.internal" || cfg.ReplicaDB.Port != 5432 || cfg.ReplicaDB.PoolSize != 50 || cfg.ReplicaDB.Username != "postgres" {
		t.Errorf("ReplicaDB did not cascade from PrimaryDB/GlobalDB: %+v", cfg.ReplicaDB)
	}
	if cfg.Tracing != nil {
		t.Errorf("expected Tracing to stay nil, got %+v", cfg.Tracing)
	}
}

func TestLoad_EnvOverridesCascadeAndLazyOptionalSection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(exampleInitialTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PRIMARY_DB_POOL_SIZE", "99")
	t.Setenv("POOL_SIZE", "1") // Ambient bare var must NOT leak!
	t.Setenv("TRACING_ENDPOINT", "http://otel:4318")

	cfg, err := tome.Load[e2eAppConfig](path, tome.WithAutoRepair(false))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.GlobalDB.PoolSize != 50 {
		t.Errorf("GlobalDB.PoolSize = %d, want 50 (ambient POOL_SIZE leaked)", cfg.GlobalDB.PoolSize)
	}
	if cfg.PrimaryDB.PoolSize != 99 {
		t.Errorf("PrimaryDB.PoolSize = %d, want 99", cfg.PrimaryDB.PoolSize)
	}
	if cfg.ReplicaDB.PoolSize != 99 {
		t.Errorf("ReplicaDB.PoolSize = %d, want 99 (cascaded from PRIMARY_DB_POOL_SIZE)", cfg.ReplicaDB.PoolSize)
	}
	if cfg.Tracing == nil {
		t.Fatal("expected Tracing to be lazily allocated via TRACING_ENDPOINT")
	}
	if cfg.Tracing.Endpoint != "http://otel:4318" || cfg.Tracing.SampleRate != 0.5 {
		t.Errorf("unexpected Tracing: %+v", cfg.Tracing)
	}
}

func TestLoad_RequiredFieldRepairedWithMarkerAndBlocksStartup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	_, err := tome.Load[e2eAppConfig](path, tome.WithAutoRepair(true))
	if err == nil || !strings.Contains(err.Error(), `missing required config field "secret_key"`) {
		t.Fatalf("expected missing required error, got: %v", err)
	}

	diskBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	disk := string(diskBytes)
	if !strings.Contains(disk, "[REQUIRED]") || !strings.Contains(disk, "secret_key") {
		t.Errorf("expected [REQUIRED] marker and secret_key placeholder on disk, got:\n%s", disk)
	}

	// Satisfying secret_key via ENV must allow startup without touching disk.
	t.Setenv("SECRET_KEY", "from-env")
	cfg, err := tome.Load[e2eAppConfig](path, tome.WithAutoRepair(true))
	if err != nil {
		t.Fatalf("Load with SECRET_KEY env failed: %v", err)
	}
	if cfg.SecretKey != "from-env" {
		t.Errorf("SecretKey = %q, want from-env", cfg.SecretKey)
	}
}

func TestLoad_GuardrailsNoPanic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	if _, err := tome.Load[string](path, tome.WithAutoRepair(true)); err == nil {
		t.Fatal("expected error when loading non-struct type")
	}

	if err := os.WriteFile(path, []byte(`secret_key = "ok"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := tome.Load[e2eAppConfig](path, tome.WithAutoRepair(true), tome.WithLogger(nil)); err != nil {
		t.Fatalf("WithLogger(nil) should not fail or panic: %v", err)
	}
}

func TestLoad_ConcurrentThreadSafety(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(exampleInitialTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg, err := tome.Load[e2eAppConfig](path, tome.WithAutoRepair(true))
			if err != nil {
				errs <- err
				return
			}
			if cfg.ReplicaDB.PoolSize != 50 {
				errs <- os.ErrInvalid
			}
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Load failed: %v", err)
	}
}

func TestGenerateExample_Deterministic(t *testing.T) {
	schema, err := tome.BuildSchema(reflect.TypeOf(e2eAppConfig{}), "")
	if err != nil {
		t.Fatal(err)
	}
	first := tome.GenerateExample(schema)
	for i := 0; i < 20; i++ {
		if got := tome.GenerateExample(schema); got != first {
			t.Fatalf("GenerateExample output is non-deterministic on iteration %d", i)
		}
	}
}

func uncommentExample(src string) string {
	var out strings.Builder
	for _, line := range strings.Split(src, "\n") {
		switch {
		case strings.HasPrefix(line, "# # "):
			out.WriteString("# ")
			out.WriteString(strings.TrimPrefix(line, "# # "))
			out.WriteString("\n")
		case strings.HasPrefix(line, "# Automatically generated"):
			out.WriteString(line)
			out.WriteString("\n")
		case strings.HasPrefix(line, "# "):
			out.WriteString(strings.TrimPrefix(line, "# "))
			out.WriteString("\n")
		default:
			out.WriteString(line)
			out.WriteString("\n")
		}
	}
	return out.String()
}
