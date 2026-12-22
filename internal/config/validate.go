package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/exiguus/fedimatch/internal/model"
)

// Bounds for the startup validation of ports and score thresholds.
const (
	minValidPort  = 1
	maxValidPort  = 65535
	minValidScore = 0.0
	maxValidScore = 1.0
)

// Command names shared by Validate and FallbackWarnings.
const (
	cmdServe   = "serve"
	cmdProfile = "profile"
	cmdCrawl   = "crawl"
	cmdMaps    = "maps"
	cmdMatch   = "match"
	cmdNotify  = "notify"
	cmdSitegen = "sitegen"
	cmdRun     = "run"
)

// Environment keys whose loaded values Validate inspects.
const (
	envMinScore       = "MATCH_MIN_SCORE"
	envHighlightScore = "MATCH_HIGHLIGHT_SCORE"
)

// Validate checks the configuration values the given command relies on and
// returns all problems found, joined into a single error. It runs at startup
// before any work begins: values that would otherwise fail late (invalid
// port, missing Telegram credentials) or silently misbehave (a malformed
// handle disabling the own-instance robots.txt exception, out-of-range score
// thresholds) are reported up front. A non-empty but unparseable handle is
// always an error — no command may run with a silently wrong own-domain.
// Checks are otherwise scoped to the command: only the settings it actually
// uses are validated, and unknown commands yield nil so the dispatcher can
// report them as usage errors. The crawler gentleness limits keep their
// documented fallback-to-default behavior and are intentionally not
// hard-checked here; silent fallbacks are surfaced by FallbackWarnings.
func (c Config) Validate(command string) error {
	if !knownCommand(command) {
		// Unknown commands are reported by dispatch as usage errors.
		return nil
	}
	var errs []error
	errs = append(errs, c.validateHandle(command, requiresHandle(command))...)
	if usesDictDir(command) {
		if err := validateDictDir(c.Text.DictDir); err != nil {
			errs = append(errs, err)
		}
	}
	if checksMinScore(command) {
		errs = append(errs, validateScore(envMinScore, c.Match.MinScore)...)
	}
	if checksHighlightScore(command) {
		errs = append(errs, validateScore(envHighlightScore, c.Match.HighlightMinScore)...)
	}
	if checksBaseURL(command) {
		errs = append(errs, c.validateBaseURL()...)
	}
	switch command {
	case cmdServe:
		errs = append(errs, c.validatePort()...)
		errs = append(errs, validateProxies()...)
	case cmdNotify:
		errs = append(errs, c.validateTelegram(command)...)
	}
	return errors.Join(errs...)
}

// knownCommand reports whether command is a real subcommand. Unknown commands
// skip validation so dispatch can report them as usage errors.
func knownCommand(command string) bool {
	switch command {
	case cmdServe, cmdProfile, cmdCrawl, cmdMaps, cmdMatch, cmdNotify, cmdSitegen, cmdRun:
		return true
	}
	return false
}

// requiresHandle reports whether the command needs the owner handle set
// (profile looks it up, crawl derives the own-instance domain from it, run
// includes both).
func requiresHandle(command string) bool {
	return command == cmdProfile || command == cmdCrawl || command == cmdRun
}

// usesDictDir reports whether the command builds text vectors and therefore
// loads the optional TEXT_DICT_DIR word lists (profile, crawler and matching
// all construct a textvec builder; sitegen scores via matching).
func usesDictDir(command string) bool {
	switch command {
	case cmdProfile, cmdCrawl, cmdMatch, cmdNotify, cmdSitegen, cmdRun:
		return true
	}
	return false
}

// checksMinScore reports whether the command relies on MATCH_MIN_SCORE.
func checksMinScore(command string) bool {
	return command == cmdMatch || command == cmdNotify || command == cmdRun
}

// checksHighlightScore reports whether the command relies on
// MATCH_HIGHLIGHT_SCORE.
func checksHighlightScore(command string) bool {
	return command == cmdNotify || command == cmdSitegen || command == cmdRun
}

// checksBaseURL reports whether the command builds URLs from WEB_BASE_URL.
func checksBaseURL(command string) bool {
	return command == cmdServe || command == cmdNotify || command == cmdSitegen || command == cmdRun
}

// validateHandle checks the owner handle. A non-empty but unparseable handle
// is always an error — it would silently disable the own-instance robots.txt
// exception (empty OwnDomain). An empty handle is an error only for commands
// that require it; the others get a warning from FallbackWarnings.
func (c Config) validateHandle(command string, required bool) []error {
	if strings.TrimSpace(c.Handle) == "" {
		if required {
			return []error{
				fmt.Errorf("FEDIMATCH_HANDLE is required for the %q command: set it in .env", command),
			}
		}
		return nil
	}
	if _, _, err := model.ParseHandle(c.Handle); err != nil {
		return []error{fmt.Errorf("FEDIMATCH_HANDLE: %w", err)}
	}
	return nil
}

// validatePort checks that PORT is a usable TCP port number for the server.
func (c Config) validatePort() []error {
	port, err := strconv.Atoi(c.Web.Port)
	if err != nil || port < minValidPort || port > maxValidPort {
		return []error{
			fmt.Errorf("PORT %q is invalid: must be a number between %d and %d",
				c.Web.Port, minValidPort, maxValidPort),
		}
	}
	return nil
}

// validateProxies checks that TRUSTED_PROXIES parses; only serve consumes the
// proxies (client IP extraction for rate limiting).
func validateProxies() []error {
	if _, err := LoadTrustedProxies(); err != nil {
		return []error{fmt.Errorf("TRUSTED_PROXIES: %w", err)}
	}
	return nil
}

// validateTelegram checks that the Telegram credentials the command needs are
// present; without them notify would fail only after scoring all candidates.
func (c Config) validateTelegram(command string) []error {
	var errs []error
	if strings.TrimSpace(c.Telegram.Token) == "" {
		errs = append(errs, fmt.Errorf("TELEGRAM_TOKEN is required for the %q command: set it in .env", command))
	}
	if strings.TrimSpace(c.Telegram.ChatID) == "" {
		errs = append(errs, fmt.Errorf("TELEGRAM_CHAT_ID is required for the %q command: set it in .env", command))
	}
	return errs
}

// validateScore checks that a score threshold lies within [0, 1]. NaN (which
// strconv.ParseFloat accepts) and infinite values are rejected too: an
// out-of-range threshold would silently disable notifications or highlighting.
func validateScore(name string, value float64) []error {
	if math.IsNaN(value) || value < minValidScore || value > maxValidScore {
		return []error{
			fmt.Errorf("%s must be between %g and %g, got %v", name, minValidScore, maxValidScore, value),
		}
	}
	return nil
}

// validateBaseURL checks that WEB_BASE_URL is an absolute http(s) URL. It is
// used for OpenGraph tags and message links, where a broken value silently
// breaks link previews.
func (c Config) validateBaseURL() []error {
	parsed, err := url.Parse(c.Web.BaseURL)
	if err != nil {
		return []error{fmt.Errorf("WEB_BASE_URL %q is invalid: %w", c.Web.BaseURL, err)}
	}
	if parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return []error{
			fmt.Errorf("WEB_BASE_URL %q is invalid: must be an absolute http(s) URL", c.Web.BaseURL),
		}
	}
	return nil
}
