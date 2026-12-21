package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
)

// DefaultEnvFile is the default path of the dotenv file loaded at startup.
const DefaultEnvFile = ".env"

// LoadDotEnv reads a dotenv file (KEY=VALUE lines) and sets variables that are
// not already present in the environment. A missing file is not an error.
// Real environment variables always take precedence over file values.
//
// Supported syntax: empty lines, "#" comments, an optional "export " prefix,
// and values optionally wrapped in single or double quotes. No variable
// expansion is performed.
func LoadDotEnv(path string) error {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("open env file %q: %w", path, err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		key, value, ok := parseLine(scanner.Text())
		if !ok {
			continue
		}
		if key == "" {
			return fmt.Errorf("env file %q line %d: empty key", path, lineNo)
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if setErr := os.Setenv(key, value); setErr != nil {
			return fmt.Errorf("env file %q line %d: %w", path, lineNo, setErr)
		}
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return fmt.Errorf("read env file %q: %w", path, scanErr)
	}
	return nil
}

// minQuotedLen is the minimum length of a value wrapped in matching quotes.
const minQuotedLen = 2

// parseLine parses a single dotenv line into key and value. The third return
// value is false for empty lines, comments and lines without "=".
func parseLine(line string) (string, string, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	line = strings.TrimPrefix(line, "export ")
	key, value, found := strings.Cut(line, "=")
	if !found {
		return "", "", false
	}
	key = strings.TrimSpace(key)
	value = strings.TrimSpace(value)
	// Strip one layer of matching surrounding quotes.
	if len(value) >= minQuotedLen {
		first, last := value[0], value[len(value)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			value = value[1 : len(value)-1]
		}
	}
	return key, value, true
}
