// This file implements configuration for operationId naming when fixing duplicates.
// The naming configuration supports template-based customization with placeholders
// for operationId, method, path, tags, and numeric suffixes.

package fixer

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/erraggy/oastools/internal/naming"
)

// OperationIdNamingConfig configures how duplicate operationId values are renamed.
// The Template field supports placeholders that are expanded with operation context.
type OperationIdNamingConfig struct {
	// Template is the naming template for duplicate operationIds.
	// Supported placeholders:
	//   {operationId} - Original operationId value
	//   {method}      - HTTP method (lowercase: get, post, etc.)
	//   {path}        - Sanitized path (e.g., /users/{id} -> users_id), or the
	//                   sanitized name of a webhook or a reusable path item, or the
	//                   expression of a callback
	//   {tag}         - First tag (empty string if no tags)
	//   {tags}        - All tags joined with TagSeparator
	//   {n}           - Numeric suffix (2, 3, 4, ...) for collision resolution
	//
	// Supported modifiers (appended with colon):
	//   :pascal - PascalCase (e.g., {operationId:pascal} -> "GetUser")
	//   :camel  - camelCase (e.g., {method:camel} -> "get")
	//   :snake  - snake_case (e.g., {path:snake} -> "users_id")
	//   :kebab  - kebab-case (e.g., {tag:kebab} -> "user-profile")
	//   :upper  - UPPERCASE (e.g., {method:upper} -> "GET")
	//   :lower  - lowercase (e.g., {operationId:lower} -> "getuser")
	//
	// Default: "{operationId}{n}" produces getUser, getUser2, getUser3, ...
	Template string

	// PathSeparator is used when expanding {path} placeholder.
	// Path segments and parameter names are joined with this separator.
	// Default: "_"
	PathSeparator string

	// TagSeparator is used when expanding {tags} placeholder.
	// Multiple tags are joined with this separator.
	// Default: "_"
	TagSeparator string
}

// DefaultOperationIdNamingConfig returns the default configuration.
// Uses "{operationId}{n}" template which produces: getUser, getUser2, getUser3, ...
func DefaultOperationIdNamingConfig() OperationIdNamingConfig {
	return OperationIdNamingConfig{
		Template:      "{operationId}{n}",
		PathSeparator: "_",
		TagSeparator:  "_",
	}
}

// OperationContext provides metadata about an operation for template expansion.
type OperationContext struct {
	// OperationId is the original operationId value
	OperationId string
	// Method is the HTTP method in lowercase (get, post, put, etc.)
	Method string
	// Path is the API path (e.g., /users/{id}/posts), or the key that holds the
	// operation's path item elsewhere: the name of a webhook or of a reusable path
	// item, or the expression of a callback
	Path string
	// Tags is the list of tags from the operation
	Tags []string
}

// validPlaceholders defines all valid placeholder names
var validPlaceholders = map[string]bool{
	"operationId": true,
	"method":      true,
	"path":        true,
	"tag":         true,
	"tags":        true,
	"n":           true,
}

// validModifiers defines all valid case modifier names
var validModifiers = map[string]bool{
	"pascal": true,
	"camel":  true,
	"snake":  true,
	"kebab":  true,
	"upper":  true,
	"lower":  true,
}

// placeholderRegex matches placeholders with optional modifiers: {name} or {name:modifier}
var placeholderRegex = regexp.MustCompile(`\{(\w+)(?::(\w+))?\}`)

// ParseOperationIdNamingTemplate validates that a template contains only valid placeholders and modifiers.
// Returns an error if the template is empty or contains unknown placeholders or modifiers.
func ParseOperationIdNamingTemplate(template string) error {
	if template == "" {
		return fmt.Errorf("fixer: operationId template cannot be empty")
	}

	// Find all placeholders with optional modifiers in the template
	matches := placeholderRegex.FindAllStringSubmatch(template, -1)

	for _, match := range matches {
		placeholder := match[1]
		modifier := match[2] // May be empty string if no modifier

		// Validate placeholder name
		if !validPlaceholders[placeholder] {
			return fmt.Errorf("fixer: unknown placeholder {%s} in operationId template; valid placeholders: {operationId}, {method}, {path}, {tag}, {tags}, {n}", placeholder)
		}

		// Validate modifier if present
		if modifier != "" && !validModifiers[modifier] {
			return fmt.Errorf("fixer: unknown modifier :%s in operationId template; valid modifiers: :pascal, :camel, :snake, :kebab, :upper, :lower", modifier)
		}
	}

	return nil
}

// applyModifier applies a case modifier to a value using the naming package utilities.
// If modifier is empty or unknown, returns the value unchanged.
func applyModifier(value, modifier string) string {
	switch modifier {
	case "pascal":
		return naming.ToPascalCase(value)
	case "camel":
		return naming.ToCamelCase(value)
	case "snake":
		return naming.ToSnakeCase(value)
	case "kebab":
		return naming.ToKebabCase(value)
	case "upper":
		return strings.ToUpper(value)
	case "lower":
		return strings.ToLower(value)
	default:
		return value // No modifier or unknown modifier
	}
}

// operationIdTemplateParts expands the template with an operation's values and
// returns the text around each {n} in it: the name with number n is the parts
// joined by n, so a template without {n} gives one part. Supports modifiers like
// {placeholder:modifier} for case transformations. One on {n} is ignored, since
// none of them changes a number.
func operationIdTemplateParts(ctx OperationContext, config OperationIdNamingConfig) []string {
	template := config.Template
	var parts []string
	var part strings.Builder
	end := 0
	for _, at := range placeholderRegex.FindAllStringSubmatchIndex(template, -1) {
		part.WriteString(template[end:at[0]])
		end = at[1]
		modifier := ""
		if at[4] >= 0 {
			modifier = template[at[4]:at[5]]
		}

		var value string
		switch template[at[2]:at[3]] {
		case "operationId":
			value = ctx.OperationId
		case "method":
			value = ctx.Method
		case "path":
			value = sanitizePath(ctx.Path, config.PathSeparator)
		case "tag":
			if len(ctx.Tags) > 0 {
				value = ctx.Tags[0]
			}
		case "tags":
			value = strings.Join(ctx.Tags, cmp.Or(config.TagSeparator, "_"))
		case "n":
			parts = append(parts, part.String())
			part.Reset()
			continue
		default:
			// Unknown placeholder, leave as is
			value, modifier = template[at[0]:at[1]], ""
		}
		part.WriteString(applyModifier(value, modifier))
	}
	part.WriteString(template[end:])
	return append(parts, part.String())
}

// sanitizePath converts a path template to a safe identifier component.
// Removes leading/trailing slashes, replaces path separators and braces,
// and normalizes multiple separators.
//
// Examples:
//
//	"/users/{id}/posts" with separator "_" -> "users_id_posts"
//	"/api/v1/items" with separator "_" -> "api_v1_items"
func sanitizePath(path string, separator string) string {
	if separator == "" {
		separator = "_"
	}

	var result strings.Builder
	result.Grow(len(path))

	prevWasSep := true // Start true to skip leading separators

	for _, r := range path {
		switch {
		case r == '/' || r == '{' || r == '}':
			// Replace path-related characters with separator
			if !prevWasSep {
				result.WriteString(separator)
				prevWasSep = true
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			// Keep alphanumeric characters
			result.WriteRune(r)
			prevWasSep = false
		case r == '_' || r == '-':
			// Keep common identifier characters
			result.WriteRune(r)
			prevWasSep = false
		default:
			// Replace other characters with separator
			if !prevWasSep {
				result.WriteString(separator)
				prevWasSep = true
			}
		}
	}

	// Trim trailing separator
	s := result.String()
	s = strings.TrimSuffix(s, separator)

	return s
}
