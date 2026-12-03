# tome

A pragmatic, self-healing TOML + ENV configuration loader for Go with DAG fallback resolution, deterministic templates, and lifecycle hooks.

## Features

- **Strict, Predictable Pipeline:** TOML decode → explicit ENV overrides → DAG fallback pass #1 → `env-default` & `SetDefaults()` → DAG fallback pass #2 → `env-required` & `Validate()`.
- **Local Auto-Repair:** Enabled automatically when `APP_ENV=local` (or explicitly via `tome.WithAutoRepair(true)`). Patches missing keys into `config.toml` without losing user comments or formatting.
- **Safe Fallback & Optional Sections:** Auto-repair never materializes `fallback` keys/sections on disk and never force-creates absent `*Struct` pointer sections, preserving inheritance and `nil` optional blocks across restarts.
- **Required Field Visibility:** Missing `env-required:"true"` fields are written as placeholders with `# [REQUIRED]` on disk while still blocking startup until filled via TOML or ENV.
- **Deterministic `.example` Generation:** Automatically writes a valid, commented-out `config.toml.example` in struct declaration order (only touches disk when content changes).
- **Docker-Friendly & Thread-Safe:** Preserves file inode and permissions (`0600` for newly created files) for single-file Docker bind mounts, serialized per file path with `sync.Mutex`.
- **Zero Framework Coupling:** Modules only declare struct tags and optional `SetDefaults()` / `Validate() error` methods—no need to import `tome` inside sub-packages.

## Installation

```bash
go get github.com/blessed-go/tome
```

## Quick Start

```go
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/blessed-go/tome"
)

type DBConfig struct {
	Host     string        `toml:"host" env:"HOST" env-default:"localhost" comment:"Database host"`
	Port     int           `toml:"port" env:"PORT" env-default:"5432" comment:"Database port"`
	PoolSize int           `toml:"pool_size" env:"POOL_SIZE" env-default:"10"`
	Timeout  time.Duration `toml:"timeout" env:"TIMEOUT" env-default:"5s"`
}

func (c DBConfig) Validate() error {
	if c.Port <= 0 || c.Port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	return nil
}

type AppConfig struct {
	JWTSecret string   `toml:"jwt_secret" env:"JWT_SECRET" env-required:"true" comment:"HMAC signing secret"`
	GlobalDB  DBConfig `toml:"global_db"  env-prefix:"GLOBAL_DB_"`
	PrimaryDB DBConfig `toml:"primary_db" env-prefix:"PRIMARY_DB_" fallback:"global_db"`
}

func main() {
	cfg, err := tome.Load[AppConfig]("config.toml", tome.WithLogger(os.Stdout))
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	fmt.Printf("PrimaryDB: %s:%d (pool=%d)\n", cfg.PrimaryDB.Host, cfg.PrimaryDB.Port, cfg.PrimaryDB.PoolSize)
}
```

## Struct Tags

| Tag | Description |
| --- | --- |
| `toml:"name"` | Maps field to a TOML key (`toml:"-"` excludes from TOML/repair/`.example`). |
| `env:"NAME"` | Binds field to an environment variable (supports comma-separated fallbacks `env:"A,B"`). |
| `env-prefix:"PREFIX_"` | Prepends a namespace prefix to all `env` bindings inside a nested struct. |
| `env-default:"value"` | Static default applied if the field is still zero after TOML, ENV, and pass #1 fallback. |
| `env-required:"true"` | Fails `Load` if the field remains zero after full resolution. |
| `env-separator:","` | Custom delimiter for slice/map parsing from ENV and `env-default` (default `,`). |
| `fallback:"root.path"` | Pulls missing/zero values from another root-relative field or struct (DAG with cycle detection). |
| `comment:"text"` | Writes a descriptive comment into auto-repaired configs and `.example` templates. |

## Lifecycle Interfaces

Any struct (or pointer to struct) in the config tree may optionally implement:

```go
type Defaulter interface {
	SetDefaults()
}

type Validator interface {
	Validate() error
}
```

Both hooks are invoked **exactly once** per non-nil node.

## Loading Order

1. **Auto-Repair** *(only when `APP_ENV=local` or `WithAutoRepair(true)`)*: patches missing regular & `[REQUIRED]` keys, updates `config.toml.example`.
2. **Decode TOML**: parses `path` via `BurntSushi/toml` (supports `time.Duration`, `time.Time`, and `encoding.TextUnmarshaler` types like `netip.Addr`).
3. **Explicit ENV**: applies set environment variables (`os.LookupEnv`); lazily allocates nil `*Struct` pointers if any child env var is set.
4. **Fallback Pass #1**: propagates explicit TOML/ENV values through `fallback` DAG chains.
5. **Defaults**: applies `env-default` tags and `SetDefaults()` to remaining zero fields.
6. **Fallback Pass #2**: propagates defaulted parent values to dependent `fallback` fields.
7. **Validation**: verifies `env-required:"true"` fields and invokes `Validate()`.

See [EXAMPLE.md](./EXAMPLE.md) for a complete walkthrough.