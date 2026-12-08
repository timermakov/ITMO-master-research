package envcfg

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Required returns the environment variable value or an error if unset/empty.
func Required(key string) (string, error) {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return "", fmt.Errorf("required environment variable %q is not set", key)
	}
	return v, nil
}

// RequiredInt parses a required int environment variable.
func RequiredInt(key string) (int, error) {
	s, err := Required(key)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("environment variable %q: %w", key, err)
	}
	return n, nil
}

// RequiredInt64 parses a required int64 environment variable.
func RequiredInt64(key string) (int64, error) {
	s, err := Required(key)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("environment variable %q: %w", key, err)
	}
	return n, nil
}

// RequiredBool parses a required bool environment variable (true/false).
func RequiredBool(key string) (bool, error) {
	s, err := Required(key)
	if err != nil {
		return false, err
	}
	b, err := strconv.ParseBool(s)
	if err != nil {
		return false, fmt.Errorf("environment variable %q: %w", key, err)
	}
	return b, nil
}

// OptionalInt parses an int env var or returns defaultValue when unset/empty.
func OptionalInt(key string, defaultValue int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return defaultValue, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("environment variable %q: %w", key, err)
	}
	return n, nil
}

// OptionalBool parses a bool env var or returns defaultValue when unset/empty.
func OptionalBool(key string, defaultValue bool) (bool, error) {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return defaultValue, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("environment variable %q: %w", key, err)
	}
	return b, nil
}

// RequiredDurationFromSeconds parses seconds from env into time.Duration.
func RequiredDurationFromSeconds(key string) (time.Duration, error) {
	sec, err := RequiredInt(key)
	if err != nil {
		return 0, err
	}
	return time.Duration(sec) * time.Second, nil
}

// RequiredCSV splits a required comma-separated env value.
func RequiredCSV(key string) ([]string, error) {
	s, err := Required(key)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("environment variable %q is empty after split", key)
	}
	return out, nil
}

// OptionalString reads a string env var or returns the default when unset/empty.
func OptionalString(key, defaultValue string) (string, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return defaultValue, nil
	}
	return value, nil
}

// OptionalFloat reads a float64 env var or returns the default when unset/empty.
func OptionalFloat(key string, defaultValue float64) (float64, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return defaultValue, nil
	}
	out, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, fmt.Errorf("environment variable %q: %w", key, err)
	}
	return out, nil
}
