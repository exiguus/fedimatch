package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// fallbackKind identifies the getter semantics a key follows.
type fallbackKind int

const (
	kindPositiveInt fallbackKind = iota
	kindNonNegativeInt
	kindNonNegativeFloat
	kindBool
)

// fallbackKey couples an environment key with the getter kind that reads it.
type fallbackKey struct {
	key  string
	kind fallbackKind
}

// fallbackKeys lists every key whose getter silently falls back to its
// default on invalid non-empty input. Keep in sync with the load* functions
// in config.go; the kinds mirror the getters via the shared parse helpers.
func fallbackKeys() []fallbackKey {
	return []fallbackKey{
		{key: "RATE_LIMIT_RPS", kind: kindNonNegativeFloat},
		{key: "RATE_LIMIT_BURST", kind: kindPositiveInt},
		{key: "CRAWL_MAX_INSTANCES_PER_RUN", kind: kindPositiveInt},
		{key: "CRAWL_MAX_USERS_PER_INSTANCE", kind: kindPositiveInt},
		{key: "CRAWL_MAX_CONCURRENT_INSTANCES", kind: kindPositiveInt},
		{key: "CRAWL_DELAY_SECONDS", kind: kindNonNegativeFloat},
		{key: "CRAWL_JITTER_SECONDS", kind: kindNonNegativeFloat},
		{key: "CRAWL_BETWEEN_INSTANCES_SECONDS", kind: kindNonNegativeFloat},
		{key: "CRAWL_REQUEST_BUDGET", kind: kindPositiveInt},
		{key: "CRAWL_RECRAWL_HOURS", kind: kindNonNegativeFloat},
		{key: "CRAWL_CACHE_TTL_HOURS", kind: kindNonNegativeFloat},
		{key: "CRAWL_MAX_DENIED_PER_HOST", kind: kindPositiveInt},
		{key: "CRAWL_STUB_TTL_DAYS", kind: kindNonNegativeFloat},
		{key: "CRAWL_STATUSES_PER_USER", kind: kindPositiveInt},
		{key: "CRAWL_CONNECTIONS_PER_USER", kind: kindPositiveInt},
		{key: "CRAWL_MAX_STORED_PEERS", kind: kindPositiveInt},
		{key: "CRAWL_SKIP_BOTS", kind: kindBool},
		{key: "CRAWL_FETCH_CONNECTIONS", kind: kindBool},
		{key: "CRAWL_TIMEOUT_SECONDS", kind: kindNonNegativeFloat},
		{key: "CRAWL_NETWORK_RETRIES", kind: kindNonNegativeInt},
		{key: "CRAWL_RETRY_BACKOFF_SECONDS", kind: kindNonNegativeFloat},
		{key: "CRAWL_IGNORE_ROBOTS_OWN_INSTANCE", kind: kindBool},
		{key: "PROFILE_STATUSES_LIMIT", kind: kindPositiveInt},
		{key: "PROFILE_CONNECTIONS_LIMIT", kind: kindPositiveInt},
		{key: "PROFILE_MAX_INTERESTS", kind: kindPositiveInt},
		{key: "PROFILE_CREATE_STUBS", kind: kindBool},
		{key: "MATCH_MIN_SCORE", kind: kindNonNegativeFloat},
		{key: "MATCH_TOP_N", kind: kindPositiveInt},
		{key: "MATCH_HIGHLIGHT_SCORE", kind: kindNonNegativeFloat},
		{key: "TELEGRAM_ALERT_ON_FAILURE", kind: kindBool},
	}
}

// fellBack reports whether the getter for key would silently substitute its
// default for the current raw value (non-empty but invalid).
func fellBack(key string, kind fallbackKind) bool {
	raw := os.Getenv(key)
	if raw == "" {
		return false
	}
	switch kind {
	case kindPositiveInt:
		_, ok := parsePositiveInt(raw)
		return !ok
	case kindNonNegativeInt:
		_, ok := parseNonNegativeInt(raw)
		return !ok
	case kindNonNegativeFloat:
		_, ok := parseNonNegativeFloat(raw)
		return !ok
	case kindBool:
		_, ok := parseBoolValue(raw)
		return !ok
	}
	return false
}

// FallbackWarnings returns warnings for configuration problems that do not
// stop the given command: non-empty values that silently fell back to their
// defaults, and invalid settings the command does not use (TRUSTED_PROXIES
// outside serve, TEXT_DICT_DIR outside the vector-building commands, an unset
// FEDIMATCH_HANDLE outside profile/crawl/run). Problems that Validate reports
// as errors for this command are skipped. Empty values never warn — they mean
// "use the default" by design. Unknown commands yield nil.
func FallbackWarnings(command string) []error {
	if !knownCommand(command) {
		return nil
	}
	warnings := limitFallbackWarnings()
	return append(warnings, unusedSettingWarnings(command)...)
}

// limitFallbackWarnings warns about every limit key whose getter silently
// substituted its default for an invalid non-empty value.
func limitFallbackWarnings() []error {
	var warnings []error
	for _, entry := range fallbackKeys() {
		if fellBack(entry.key, entry.kind) {
			warnings = append(warnings,
				fmt.Errorf("%s=%q is invalid, using the default", entry.key, os.Getenv(entry.key)))
		}
	}
	return warnings
}

// unusedSettingWarnings warns about invalid settings the given command does
// not consume; where the command does consume them, Validate reports hard
// errors instead.
func unusedSettingWarnings(command string) []error {
	var warnings []error
	if command != cmdServe {
		if _, err := LoadTrustedProxies(); err != nil {
			warnings = append(warnings, fmt.Errorf("TRUSTED_PROXIES: %w (not used by the %q command)", err, command))
		}
	}
	if dir := os.Getenv("TEXT_DICT_DIR"); dir != "" && !usesDictDir(command) {
		if err := validateDictDir(dir); err != nil {
			warnings = append(warnings, fmt.Errorf("%w (not used by the %q command)", err, command))
		}
	}
	if !requiresHandle(command) && strings.TrimSpace(os.Getenv("FEDIMATCH_HANDLE")) == "" {
		warnings = append(warnings,
			errors.New("FEDIMATCH_HANDLE is not set; required by the profile, crawl and run commands"))
	}
	return warnings
}
