package tome

import (
	"errors"
	"strings"
	"testing"
)

type TestTelemetryConfig struct {
	Protocol      string `toml:"protocol"`
	Port          int    `toml:"port"`
	Exporter      string `toml:"exporter"`
	defaultsCalls int
	validateCalls int
}

func (t *TestTelemetryConfig) SetDefaults() {
	t.defaultsCalls++
	if t.Port == 0 {
		if t.Protocol == "https" {
			t.Port = 8443
		} else {
			t.Port = 8080
		}
	}
}

func (t *TestTelemetryConfig) Validate() error {
	t.validateCalls++
	if t.Port < 1024 {
		return errors.New("privileged ports not allowed")
	}
	if t.Exporter == "" {
		return errors.New("exporter must be configured")
	}
	return nil
}

type RootLifecycleConfig struct {
	Telemetry     TestTelemetryConfig  `toml:"telemetry"`
	Optional      *TestTelemetryConfig `toml:"optional"`
	defaultsCalls int
	validateCalls int
}

func (r *RootLifecycleConfig) SetDefaults() { r.defaultsCalls++ }
func (r *RootLifecycleConfig) Validate() error {
	r.validateCalls++
	return nil
}

func TestLifecycle_SetDefaultsAndValidationCalledExactlyOnce(t *testing.T) {
	cfg := RootLifecycleConfig{
		Telemetry: TestTelemetryConfig{
			Protocol: "https",
			Exporter: "jaeger:14268",
		},
		Optional: &TestTelemetryConfig{
			Protocol: "http",
			Exporter: "otel:4318",
		},
	}

	if err := SetDefaultsRecursive(&cfg); err != nil {
		t.Fatalf("SetDefaults failed: %v", err)
	}
	if cfg.Telemetry.Port != 8443 {
		t.Errorf("expected Telemetry.Port 8443, got %d", cfg.Telemetry.Port)
	}
	if cfg.Optional.Port != 8080 {
		t.Errorf("expected Optional.Port 8080, got %d", cfg.Optional.Port)
	}

	if err := ValidateRecursive(&cfg); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	if cfg.defaultsCalls != 1 || cfg.validateCalls != 1 {
		t.Errorf("root hooks called wrong number of times: defaults=%d validate=%d", cfg.defaultsCalls, cfg.validateCalls)
	}
	if cfg.Telemetry.defaultsCalls != 1 || cfg.Telemetry.validateCalls != 1 {
		t.Errorf("value struct hooks called wrong number of times: defaults=%d validate=%d", cfg.Telemetry.defaultsCalls, cfg.Telemetry.validateCalls)
	}
	if cfg.Optional.defaultsCalls != 1 || cfg.Optional.validateCalls != 1 {
		t.Errorf("pointer struct hooks called wrong number of times: defaults=%d validate=%d", cfg.Optional.defaultsCalls, cfg.Optional.validateCalls)
	}
}

func TestLifecycle_ValidationFailureWithPath(t *testing.T) {
	cfg := RootLifecycleConfig{
		Telemetry: TestTelemetryConfig{
			Protocol: "http",
			Port:     8080,
			Exporter: "",
		},
	}

	err := ValidateRecursive(&cfg)
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
	if !strings.Contains(err.Error(), `"telemetry"`) {
		t.Errorf("expected error to mention path 'telemetry', got: %v", err)
	}
	if !strings.Contains(err.Error(), "exporter must be configured") {
		t.Errorf("expected custom error message, got: %v", err)
	}
}
