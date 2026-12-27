package validator

import (
	"github.com/erraggy/oastools/internal/options"
	"github.com/erraggy/oastools/parser"
)

// Option is a function that configures a validation operation
type Option func(*validateConfig) error

// validateConfig holds configuration for a validation operation
type validateConfig struct {
	// Input source (exactly one must be set)
	filePath *string
	parsed   *parser.ParseResult

	// Configuration options
	includeWarnings   bool
	strictMode        bool
	validateStructure bool
	userAgent         string
	sourceMap         *parser.SourceMap
	maxIssues         int
	maxIssueBytes     int
}

// applyOptions applies option functions and validates configuration
func applyOptions(opts ...Option) (*validateConfig, error) {
	cfg := &validateConfig{
		// Set defaults to match existing behavior
		includeWarnings:   true,
		strictMode:        false,
		validateStructure: true,
		userAgent:         "",
	}

	for _, opt := range opts {
		if err := opt(cfg); err != nil {
			return nil, err
		}
	}

	// Validate exactly one input source is specified
	if err := options.ValidateSingleInputSource(
		"must specify an input source (use WithFilePath or WithParsed)",
		"must specify exactly one input source",
		cfg.filePath != nil, cfg.parsed != nil,
	); err != nil {
		return nil, err
	}

	return cfg, nil
}

// WithFilePath specifies a file path or URL as the input source
func WithFilePath(path string) Option {
	return func(cfg *validateConfig) error {
		cfg.filePath = &path
		return nil
	}
}

// WithParsed specifies a parsed ParseResult as the input source
func WithParsed(result parser.ParseResult) Option {
	return func(cfg *validateConfig) error {
		cfg.parsed = &result
		return nil
	}
}

// WithIncludeWarnings enables or disables best practice warnings
// Default: true
func WithIncludeWarnings(enabled bool) Option {
	return func(cfg *validateConfig) error {
		cfg.includeWarnings = enabled
		return nil
	}
}

// WithStrictMode enables or disables strict validation beyond spec requirements
// Default: false
func WithStrictMode(enabled bool) Option {
	return func(cfg *validateConfig) error {
		cfg.strictMode = enabled
		return nil
	}
}

// WithMaxIssues sets the most errors, and the most warnings, the result keeps
// (see Validator.MaxIssues). The rest are counted in the result's OmittedErrors
// and OmittedWarnings.
// Default: 0, which is 100,000. A negative number is no limit. The parser lists at
// most its first 100,000 structure errors, and no value here lifts that: the rest
// are counted in OmittedErrors (see parser.OmittedStructureErrors).
func WithMaxIssues(count int) Option {
	return func(cfg *validateConfig) error {
		cfg.maxIssues = count
		return nil
	}
}

// WithMaxIssueBytes sets about how much text the errors, and the warnings, the
// result keeps may hold: the path, the message, the value and the operation of
// each (see Validator.MaxIssueBytes).
// Default: 0, which is 64 MiB. A negative number is no limit. It does not lift
// the parser's own limit on the structure errors it lists, about 64 MiB as well.
func WithMaxIssueBytes(bytes int) Option {
	return func(cfg *validateConfig) error {
		cfg.maxIssueBytes = bytes
		return nil
	}
}

// WithValidateStructure enables or disables parser structure validation.
// When enabled (default), the parser validates required fields and correct types.
// When disabled, parsing is more lenient and skips structure validation.
// Default: true
func WithValidateStructure(enabled bool) Option {
	return func(cfg *validateConfig) error {
		cfg.validateStructure = enabled
		return nil
	}
}

// WithUserAgent sets the User-Agent string for HTTP requests
// Default: "" (uses parser default)
func WithUserAgent(ua string) Option {
	return func(cfg *validateConfig) error {
		cfg.userAgent = ua
		return nil
	}
}

// WithSourceMap provides a SourceMap for populating line/column information
// in validation errors. The SourceMap is typically obtained from parsing
// with parser.WithSourceMap(true).
func WithSourceMap(sm *parser.SourceMap) Option {
	return func(cfg *validateConfig) error {
		cfg.sourceMap = sm
		return nil
	}
}
