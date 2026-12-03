// package tome provides TOML and environment configuration loading,
// deterministic example generation, DAG fallback resolution, lifecycle hooks,
// and local auto-repair.
package tome

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/BurntSushi/toml"
)

var fileLocks sync.Map

func lockPath(path string) *sync.Mutex {
	key, err := filepath.Abs(path)
	if err != nil {
		key = filepath.Clean(path)
	}
	actual, _ := fileLocks.LoadOrStore(key, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// Options holds configuration loader parameters.
type Options struct {
	AutoRepair bool
	Logger     io.Writer
}

// Option configures loader behavior.
type Option func(*Options)

// WithAutoRepair configures whether missing configuration fields are automatically written to disk.
func WithAutoRepair(enable bool) Option {
	return func(o *Options) {
		o.AutoRepair = enable
	}
}

// WithLogger configures a custom writer for loader diagnostic messages.
// Passing nil falls back to io.Discard.
func WithLogger(w io.Writer) Option {
	return func(o *Options) {
		if w == nil {
			o.Logger = io.Discard
			return
		}
		o.Logger = w
	}
}

// Load reads and parses a configuration struct from TOML and environment variables,
// resolving fallbacks, defaults, required fields, and lifecycle hooks.
func Load[T any](path string, opts ...Option) (*T, error) {
	targetType := reflect.TypeOf((*T)(nil)).Elem()
	if targetType.Kind() != reflect.Struct {
		return nil, fmt.Errorf("config: Load target type must be a struct, got %s", targetType.Kind())
	}

	cfgOpts := Options{
		AutoRepair: os.Getenv("APP_ENV") == "local",
		Logger:     io.Discard,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfgOpts)
		}
	}
	if cfgOpts.Logger == nil {
		cfgOpts.Logger = io.Discard
	}

	schema, err := BuildSchema(targetType, "")
	if err != nil {
		return nil, fmt.Errorf("failed to build configuration schema: %w", err)
	}

	var cfg T

	// Serialize file repair, example generation, and reading per file path.
	mu := lockPath(path)
	mu.Lock()
	var decodeErr error
	func() {
		defer mu.Unlock()

		if cfgOpts.AutoRepair {
			patched, repairErr := repairTOMLFile(path, schema, cfgOpts.Logger)
			if repairErr != nil {
				if _, statErr := os.Stat(path); statErr == nil {
					fmt.Fprintln(cfgOpts.Logger, "auto-repair skipped (write access denied, likely read-only filesystem), continuing startup:", repairErr)
				} else {
					decodeErr = fmt.Errorf("failed to auto-repair configuration file: %w", repairErr)
					return
				}
			} else {
				if patched {
					fmt.Fprintln(cfgOpts.Logger, "configuration has been automatically patched with missing keys")
				}
				examplePath := path + ".example"
				exampleContent := GenerateExample(schema)
				if err := writeFileIfChanged(examplePath, []byte(exampleContent), 0o644); err != nil {
					fmt.Fprintln(cfgOpts.Logger, "failed to write example configuration:", err)
				}
			}
		}

		if _, err := toml.DecodeFile(path, &cfg); err != nil {
			decodeErr = fmt.Errorf("failed to decode TOML file %q: %w", path, err)
		}
	}()
	if decodeErr != nil {
		return nil, decodeErr
	}

	// Stage 1: Explicit environment variable overrides (without defaults).
	if err := ApplyEnv(&cfg); err != nil {
		return nil, fmt.Errorf("failed to apply environment variables: %w", err)
	}

	// Stage 2: Fallback pass #1 propagates explicitly set values down the DAG
	// before env-default / SetDefaults fill remaining zero values.
	if err := resolveFallbacks(&cfg); err != nil {
		return nil, err
	}

	// Stage 3: Static (env-default) and dynamic (SetDefaults) defaults for still-zero fields.
	if err := ApplyEnvDefaults(&cfg); err != nil {
		return nil, fmt.Errorf("failed to apply default values: %w", err)
	}
	if err := SetDefaultsRecursive(&cfg); err != nil {
		return nil, err
	}

	// Stage 4: Fallback pass #2 propagates parent defaults to fields that depend on them
	// (e.g. admin_timeout falling back to read_timeout's env-default).
	if err := resolveFallbacks(&cfg); err != nil {
		return nil, err
	}

	// Stage 5: Required fields check and custom invariants validation.
	if err := CheckRequired(&cfg); err != nil {
		return nil, err
	}
	if err := ValidateRecursive(&cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func resolveFallbacks(cfg any) error {
	resolver, err := NewFallbackResolver(reflect.ValueOf(cfg))
	if err != nil {
		return fmt.Errorf("failed to initialize fallback resolver: %w", err)
	}
	if err := resolver.Resolve(); err != nil {
		return fmt.Errorf("failed to resolve configuration fallbacks: %w", err)
	}
	return nil
}
