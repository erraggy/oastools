package mcpserver

import (
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/erraggy/oastools/joiner"
)

// serverConfig holds all configurable MCP server defaults.
// Loaded once at startup from environment variables via loadConfig().
type serverConfig struct {
	// Cache settings.
	CacheEnabled       bool
	CacheMaxSize       int
	CacheFileTTL       time.Duration
	CacheURLTTL        time.Duration
	CacheContentTTL    time.Duration
	CacheSweepInterval time.Duration

	// Walk tool defaults.
	WalkLimit       int
	WalkDetailLimit int

	// Join tool defaults.
	JoinPathStrategy   string
	JoinSchemaStrategy string

	// Validate tool defaults.
	ValidateStrict     bool
	ValidateNoWarnings bool

	// Convert tool defaults.
	ConvertApplyExtensionsBesideRef bool

	// Security settings.
	MaxInlineSize   int64 // max inline content size in bytes (default 10 MiB)
	MaxLimit        int   // max pagination limit (default 1000)
	MaxJoinSpecs    int   // max specs in join (default 20)
	AllowPrivateIPs bool  // opt-out of SSRF protection
}

// cfg is the active server configuration, initialized at package load time.
var cfg = loadConfig()

// loadConfig reads configuration from OASTOOLS_* environment variables.
// Invalid values log a warning and fall back to the hardcoded default.
func loadConfig() *serverConfig {
	return &serverConfig{
		CacheEnabled:       envBool("OASTOOLS_CACHE_ENABLED", true),
		CacheMaxSize:       envInt("OASTOOLS_CACHE_MAX_SIZE", 10),
		CacheFileTTL:       envDuration("OASTOOLS_CACHE_FILE_TTL", 15*time.Minute),
		CacheURLTTL:        envDuration("OASTOOLS_CACHE_URL_TTL", 5*time.Minute),
		CacheContentTTL:    envDuration("OASTOOLS_CACHE_CONTENT_TTL", 15*time.Minute),
		CacheSweepInterval: envDuration("OASTOOLS_CACHE_SWEEP_INTERVAL", 60*time.Second),
		WalkLimit:          envInt("OASTOOLS_WALK_LIMIT", 100),
		WalkDetailLimit:    envInt("OASTOOLS_WALK_DETAIL_LIMIT", 25),
		JoinPathStrategy:   envStrategy("OASTOOLS_JOIN_PATH_STRATEGY"),
		JoinSchemaStrategy: envStrategy("OASTOOLS_JOIN_SCHEMA_STRATEGY"),
		ValidateStrict:     envBool("OASTOOLS_VALIDATE_STRICT", false),
		ValidateNoWarnings: envBool("OASTOOLS_VALIDATE_NO_WARNINGS", false),

		ConvertApplyExtensionsBesideRef: envBool("OASTOOLS_CONVERT_APPLY_EXTENSIONS_BESIDE_REF", false),

		MaxInlineSize:   envInt64("OASTOOLS_MAX_INLINE_SIZE", 10*1024*1024),
		MaxLimit:        envInt("OASTOOLS_MAX_LIMIT", 1000),
		MaxJoinSpecs:    envInt("OASTOOLS_MAX_JOIN_SPECS", 20),
		AllowPrivateIPs: envBool("OASTOOLS_ALLOW_PRIVATE_IPS", false),
	}
}

func envBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		slog.Warn("invalid bool env var, using default", "key", key, "value", v, "default", fallback) //nolint:gosec // G706: values are structured log fields, not format strings
		return fallback
	}
	return b
}

func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		slog.Warn("invalid int env var, using default", "key", key, "value", v, "default", fallback) //nolint:gosec // G706: values are structured log fields, not format strings
		return fallback
	}
	return n
}

func envInt64(key string, fallback int64) int64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		slog.Warn("invalid int64 env var, using default", "key", key, "value", v, "default", fallback) //nolint:gosec // G706: values are structured log fields, not format strings
		return fallback
	}
	return n
}

// validJoinStrategies is the set of recognised collision strategy values,
// read from the joiner rather than restated, so a strategy added there is
// accepted here without a second edit.
var validJoinStrategies = func() map[string]bool {
	strategies := make(map[string]bool, len(joiner.ValidStrategies()))
	for _, strategy := range joiner.ValidStrategies() {
		strategies[strategy] = true
	}
	return strategies
}()

// validJoinStrategyList is a sorted, comma-separated list of valid strategy
// values for use in error messages.
var validJoinStrategyList = func() string {
	keys := slices.Sorted(maps.Keys(validJoinStrategies))
	return strings.Join(keys, ", ")
}()

func envStrategy(key string) string {
	v := os.Getenv(key)
	if v == "" {
		return ""
	}
	if !validJoinStrategies[v] {
		slog.Warn("invalid strategy env var, ignoring", "key", key, "value", v) //nolint:gosec // G706: values are structured log fields, not format strings
		return ""
	}
	return v
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		slog.Warn("invalid duration env var, using default", "key", key, "value", v, "default", fallback) //nolint:gosec // G706: values are structured log fields, not format strings
		return fallback
	}
	return d
}
