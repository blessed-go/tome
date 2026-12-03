### 1. Configuration Structs in Go

```go
package main

import (
	"net/netip"
	"time"
)

// [1] Embedded struct: fields are promoted to root level.
type NetworkConfig struct {
	ReadTimeout  time.Duration `toml:"read_timeout" env:"READ_TIMEOUT" env-default:"5s" comment:"Global read timeout"`
	WriteTimeout time.Duration `toml:"write_timeout" env:"WRITE_TIMEOUT" env-default:"10s"`
}

// [2] Reusable module config participating in fallback chains + env-prefix namespacing.
type DBConfig struct {
	Host     string `toml:"host" env:"HOST" env-default:"localhost" comment:"Database host"`
	Port     int    `toml:"port" env:"PORT" env-default:"5432" comment:"Database port"`
	Username string `toml:"username" env:"USERNAME" env-default:"postgres"`
	PoolSize int    `toml:"pool_size" env:"POOL_SIZE" env-default:"10"`
}

// [3] Optional integration section (pointer remains nil when absent).
type TracingConfig struct {
	Endpoint   string  `toml:"endpoint" env:"ENDPOINT" env-default:"http://jaeger:14268"`
	SampleRate float64 `toml:"sample_rate" env:"SAMPLE_RATE" env-default:"0.5" comment:"Sampling rate (0.0 to 1.0)"`
}

// [4] Root configuration.
type AppConfig struct {
	NetworkConfig

	AppName      string        `toml:"app_name" env:"APP_NAME" env-default:"super-service" comment:"Application display name"`
	Debug        bool          `toml:"debug" env:"DEBUG" env-default:"false" comment:"Enable verbose logging"`
	AllowedRoles []string      `toml:"allowed_roles" env:"ALLOWED_ROLES" env-default:"admin, 12, editor" comment:"User roles allowed to login"`
	ListenPorts  []int         `toml:"listen_ports" env:"LISTEN_PORTS" env-default:"8080, 8081" comment:"Public and internal ports"`
	BindAddr     netip.Addr    `toml:"bind_addr" env:"BIND_ADDR" env-default:"127.0.0.1"`
	SecretKey    string        `toml:"secret_key" env:"SECRET_KEY" env-required:"true" comment:"Application HMAC secret token"`
	RuntimeCache string        `toml:"-"`
	AdminTimeout time.Duration `toml:"admin_timeout" fallback:"read_timeout" comment:"Inherited from NetworkConfig.read_timeout"`

	ReplicaDB DBConfig       `toml:"replica_db" env-prefix:"REPLICA_DB_" fallback:"primary_db" comment:"Replica (inherits from Primary)"`
	PrimaryDB DBConfig       `toml:"primary_db" env-prefix:"PRIMARY_DB_" fallback:"global_db" comment:"Primary (inherits from Global)"`
	GlobalDB  DBConfig       `toml:"global_db"  env-prefix:"GLOBAL_DB_"  comment:"Root baseline database parameters"`
	Tracing   *TracingConfig `toml:"tracing"    env-prefix:"TRACING_"    comment:"Optional distributed tracing integration"`
}
```

---

### 2. Initial `config.toml` (Before First Run)

```toml
# === MY LOCAL DEV ENVIRONMENT ===
# Keep this line, testing custom ports

app_name = "my-custom-dev-service" # local name

secret_key = "super-secret-local-jwt"

[global_db]
host = "postgres.internal.company"
pool_size = 50

[primary_db]
# Override host only; port, username, and pool_size inherit from global_db.
host = "pg-master-01.internal"

[replica_db]
# Override host only; remaining fields cascade from primary_db -> global_db.
host = "pg-replica-01.internal"
```

---

### 3. Application Entrypoint (`main.go`)

```go
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/blessed-go/tome"
)

func main() {
	cfg, err := tome.Load[AppConfig]("config.toml", tome.WithLogger(os.Stdout))
	if err != nil {
		log.Fatalf("init failed: %v", err)
	}

	fmt.Printf("AppName: %s\n", cfg.AppName)
	fmt.Printf("ReadTimeout: %v\n", cfg.ReadTimeout)
	fmt.Printf("AdminTimeout (Fallback): %v\n", cfg.AdminTimeout)
	fmt.Printf("Roles: %v\n", cfg.AllowedRoles)

	fmt.Printf("\n[GlobalDB]  Host: %s, Port: %d, Pool: %d\n",
		cfg.GlobalDB.Host, cfg.GlobalDB.Port, cfg.GlobalDB.PoolSize)
	fmt.Printf("[PrimaryDB] Host: %s, Port: %d, Pool: %d\n",
		cfg.PrimaryDB.Host, cfg.PrimaryDB.Port, cfg.PrimaryDB.PoolSize)
	fmt.Printf("[ReplicaDB] Host: %s, Port: %d, Pool: %d\n",
		cfg.ReplicaDB.Host, cfg.ReplicaDB.Port, cfg.ReplicaDB.PoolSize)

	if cfg.Tracing == nil {
		fmt.Println("\nTracing: DISABLED (nil pointer preserved)")
	}
}
```

---

### 4. `config.toml` After Local Auto-Repair (`APP_ENV=local`)

- User comments and inline notes remain untouched.
- `admin_timeout`, `[primary_db]`, and `[replica_db]` are **not** polluted with static defaults, keeping fallback inheritance intact on every subsequent restart.
- `[tracing]` is **not** created (remains `nil` until explicitly added or enabled via `TRACING_*` env vars).

```toml
# === MY LOCAL DEV ENVIRONMENT ===
# Keep this line, testing custom ports

app_name = "my-custom-dev-service" # local name

secret_key = "super-secret-local-jwt"
# Global read timeout
read_timeout = '5s'
write_timeout = '10s'
# Enable verbose logging
debug = false
# User roles allowed to login
allowed_roles = ['admin', '12', 'editor']
# Public and internal ports
listen_ports = [8080, 8081]
bind_addr = '127.0.0.1'

[global_db]
host = "postgres.internal.company"
pool_size = 50
# Database port
port = 5432
username = 'postgres'

[primary_db]
# Override host only; port, username, and pool_size inherit from global_db.
host = "pg-master-01.internal"

[replica_db]
# Override host only; remaining fields cascade from primary_db -> global_db.
host = "pg-replica-01.internal"
```

---

### 5. Generated `config.toml.example`

Deterministic section ordering and valid TOML literals—uncommenting any block produces parseable TOML immediately:

```toml
# Automatically generated configuration template
# # Global read timeout (env: READ_TIMEOUT)
# read_timeout = "5s"
# # (env: WRITE_TIMEOUT)
# write_timeout = "10s"
# # Application display name (env: APP_NAME)
# app_name = "super-service"
# # Enable verbose logging (env: DEBUG)
# debug = false
# # User roles allowed to login (env: ALLOWED_ROLES)
# allowed_roles = ["admin", "12", "editor"]
# # Public and internal ports (env: LISTEN_PORTS)
# listen_ports = [8080, 8081]
# # (env: BIND_ADDR)
# bind_addr = "127.0.0.1"
# # [REQUIRED] Application HMAC secret token (env: SECRET_KEY)
# secret_key = ""
# # Inherited from NetworkConfig.read_timeout (fallback: read_timeout)
# admin_timeout = "0s"

# # Replica (inherits from Primary) (fallback: primary_db)
# [replica_db]
# # Database host (env: REPLICA_DB_HOST)
# host = "localhost"
# # Database port (env: REPLICA_DB_PORT)
# port = 5432
# # (env: REPLICA_DB_USERNAME)
# username = "postgres"
# # (env: REPLICA_DB_POOL_SIZE)
# pool_size = 10

# # Primary (inherits from Global) (fallback: global_db)
# [primary_db]
# # Database host (env: PRIMARY_DB_HOST)
# host = "localhost"
# # Database port (env: PRIMARY_DB_PORT)
# port = 5432
# # (env: PRIMARY_DB_USERNAME)
# username = "postgres"
# # (env: PRIMARY_DB_POOL_SIZE)
# pool_size = 10

# # Root baseline database parameters
# [global_db]
# # Database host (env: GLOBAL_DB_HOST)
# host = "localhost"
# # Database port (env: GLOBAL_DB_PORT)
# port = 5432
# # (env: GLOBAL_DB_USERNAME)
# username = "postgres"
# # (env: GLOBAL_DB_POOL_SIZE)
# pool_size = 10

# # Optional distributed tracing integration (optional)
# [tracing]
# # (env: TRACING_ENDPOINT)
# endpoint = "http://jaeger:14268"
# # Sampling rate (0.0 to 1.0) (env: TRACING_SAMPLE_RATE)
# sample_rate = 0.5
```

---

### 6. Runtime Output

```text
AppName: my-custom-dev-service
ReadTimeout: 5s
AdminTimeout (Fallback): 5s
Roles: [admin 12 editor]

[GlobalDB]  Host: postgres.internal.company, Port: 5432, Pool: 50
[PrimaryDB] Host: pg-master-01.internal, Port: 5432, Pool: 50
[ReplicaDB] Host: pg-replica-01.internal, Port: 5432, Pool: 50

Tracing: DISABLED (nil pointer preserved)
```