// Package jsonpath provides a minimal JSONPath implementation for OpenAPI Overlay support.
//
// This package implements a subset of RFC 9535 JSONPath sufficient for OpenAPI Overlay
// v1.0.0 specification requirements. It supports path navigation, wildcards, recursive
// descent, and filter expressions without external dependencies.
//
// Supported syntax:
//   - $ (root)
//   - .field or ['field'] (child access)
//   - .* (wildcard - all children)
//   - .. (recursive descent - search all descendants)
//   - ..field (recursive descent for specific field)
//   - [0] (array index)
//   - [?@.field==value] (filter with comparison)
//   - [?@.field] and [?!@.field] (filter on whether a member is there)
//   - [?@.a==1 && @.b==2] (compound filter with AND)
//   - [?@.a==1 || @.b==2] (compound filter with OR)
//   - [?@.a==1 && (@.b==2 || @.c==3)] (grouping; && binds tighter than ||)
//
// Not supported (planned for future):
//   - [start:end:step] (array slicing)
//   - ! before a parenthesis in a filter
//   - Filter functions like length(), count()
package jsonpath

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Path represents a parsed JSONPath expression.
type Path struct {
	raw      string
	segments []Segment
}

// String returns the original JSONPath expression.
func (p *Path) String() string {
	return p.raw
}

// Recursive reports whether the path has a recursive descent segment (..),
// the one segment that can select both a node and a node inside it. Every
// other segment selects one level down, so the matches of a path without one
// all sit at the same depth and, in a tree, none holds another.
func (p *Path) Recursive() bool {
	for _, seg := range p.segments {
		if _, ok := seg.(RecursiveSegment); ok {
			return true
		}
	}
	return false
}

// Segment represents a single segment in a JSONPath expression.
type Segment interface {
	// segment is a marker method that restricts the Segment interface
	// to types defined in this package.
	segment()
}

// RootSegment represents the root selector ($).
type RootSegment struct{}

func (RootSegment) segment() {}

// ChildSegment represents a child property selector (.field or ['field']).
type ChildSegment struct {
	Key string
}

func (ChildSegment) segment() {}

// WildcardSegment represents a wildcard selector (.*).
type WildcardSegment struct{}

func (WildcardSegment) segment() {}

// IndexSegment represents an array index selector ([n]).
type IndexSegment struct {
	Index int
}

func (IndexSegment) segment() {}

// FilterSegment represents a filter selector ([?expr]).
type FilterSegment struct {
	Expr *FilterExpr
}

func (FilterSegment) segment() {}

// RecursiveSegment represents recursive descent (..).
// It searches all descendants for matching children.
type RecursiveSegment struct {
	// Child is the segment to match at any depth.
	// For $..name, Child is ChildSegment{Key: "name"}
	// For $.., Child is nil (match all descendants)
	Child Segment
}

func (RecursiveSegment) segment() {}

// FilterExpr represents a filter expression that can be a simple condition
// or a compound expression using && or ||.
type FilterExpr struct {
	// For simple conditions: @.field op value, @.field or !@.field
	Field    string // Field path after @ (e.g., "name" for @.name)
	Operator string // ==, !=, <, >, <=, >=, or opExists or opAbsent, which take no Value
	Value    any    // The comparison value (string, number, bool, nil)

	// For compound expressions: left && right or left || right
	Left    *FilterExpr // Left operand (nil for simple conditions)
	Right   *FilterExpr // Right operand (nil for simple conditions)
	LogicOp string      // "&&" or "||" (empty for simple conditions)
}

// The operators of a condition that is a name alone. Each is what the condition
// has before the name.
const (
	opExists = ""  // @.field: the member is there, whatever its value
	opAbsent = "!" // !@.field: it is not
)

// Parse parses a JSONPath expression string into a Path.
//
// Examples:
//
//	Parse("$.info")                    // Navigate to info object
//	Parse("$.paths['/users'].get")    // Navigate to specific operation
//	Parse("$.paths.*.get")            // All GET operations
//	Parse("$.paths.*[?@.x-internal==true]")  // Filter by extension
func Parse(expr string) (*Path, error) {
	if expr == "" {
		return nil, fmt.Errorf("jsonpath: empty expression")
	}

	p := &parser{
		input: expr,
		pos:   0,
	}

	segments, err := p.parse()
	if err != nil {
		return nil, err
	}

	return &Path{
		raw:      expr,
		segments: segments,
	}, nil
}

// parser is the internal JSONPath parser.
type parser struct {
	input string
	pos   int
}

func (p *parser) parse() ([]Segment, error) {
	var segments []Segment

	// Must start with $
	if !p.consume('$') {
		return nil, fmt.Errorf("jsonpath: expression must start with '$'")
	}
	segments = append(segments, RootSegment{})

	// Parse remaining segments
	for p.pos < len(p.input) {
		ch := p.peek()

		switch ch {
		case '.':
			p.advance()
			// Check for recursive descent (..)
			if p.pos < len(p.input) && p.peek() == '.' {
				p.advance()
				seg, err := p.parseRecursiveSegment()
				if err != nil {
					return nil, err
				}
				segments = append(segments, seg)
			} else {
				seg, err := p.parseDotSegment()
				if err != nil {
					return nil, err
				}
				segments = append(segments, seg)
			}

		case '[':
			p.advance()
			seg, err := p.parseBracketSegment()
			if err != nil {
				return nil, err
			}
			segments = append(segments, seg)

		default:
			return nil, fmt.Errorf("jsonpath: unexpected character %q at position %d", ch, p.pos)
		}
	}

	return segments, nil
}

func (p *parser) parseDotSegment() (Segment, error) {
	if p.pos >= len(p.input) {
		return nil, fmt.Errorf("jsonpath: unexpected end after '.'")
	}

	// Check for wildcard
	if p.peek() == '*' {
		p.advance()
		return WildcardSegment{}, nil
	}

	// Parse identifier
	key := p.parseIdentifier()
	if key == "" {
		return nil, fmt.Errorf("jsonpath: expected identifier after '.' at position %d", p.pos)
	}

	return ChildSegment{Key: key}, nil
}

// parseRecursiveSegment parses the content after '..'
// Examples: $..name, $..*
func (p *parser) parseRecursiveSegment() (Segment, error) {
	// Check if we're at end of input - bare recursive descent ($.. at end)
	if p.pos >= len(p.input) {
		return RecursiveSegment{Child: nil}, nil
	}

	ch := p.peek()

	// Check for wildcard: $..*
	if ch == '*' {
		p.advance()
		return RecursiveSegment{Child: WildcardSegment{}}, nil
	}

	// Check for bracket: $..[...]
	if ch == '[' {
		p.advance()
		child, err := p.parseBracketSegment()
		if err != nil {
			return nil, err
		}
		return RecursiveSegment{Child: child}, nil
	}

	// Check for identifier: $..name
	if isIdentifierStart(ch) {
		key := p.parseIdentifier()
		return RecursiveSegment{Child: ChildSegment{Key: key}}, nil
	}

	// Bare recursive descent followed by other segment ($.. followed by . or end)
	return RecursiveSegment{Child: nil}, nil
}

// isIdentifierStart returns true if ch can start an identifier
func isIdentifierStart(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == '-'
}

func (p *parser) parseBracketSegment() (Segment, error) {
	if p.pos >= len(p.input) {
		return nil, fmt.Errorf("jsonpath: unexpected end after '['")
	}

	ch := p.peek()

	// Filter expression: [?...]
	if ch == '?' {
		p.advance()
		return p.parseFilterSegment()
	}

	// Wildcard: [*]
	if ch == '*' {
		p.advance()
		if !p.consume(']') {
			return nil, fmt.Errorf("jsonpath: expected ']' after '[*'")
		}
		return WildcardSegment{}, nil
	}

	// Quoted string: ['key'] or ["key"]
	if ch == '\'' || ch == '"' {
		quote := ch
		p.advance()
		key, err := p.parseQuotedString(quote)
		if err != nil {
			return nil, err
		}
		if !p.consume(']') {
			return nil, fmt.Errorf("jsonpath: expected ']' after quoted key")
		}
		return ChildSegment{Key: key}, nil
	}

	// Numeric index or unquoted key
	if unicode.IsDigit(rune(ch)) || ch == '-' {
		numStr := p.parseNumber()
		if !p.consume(']') {
			return nil, fmt.Errorf("jsonpath: expected ']' after index")
		}
		idx, err := strconv.Atoi(numStr)
		if err != nil {
			return nil, fmt.Errorf("jsonpath: invalid index %q: %w", numStr, err)
		}
		return IndexSegment{Index: idx}, nil
	}

	return nil, fmt.Errorf("jsonpath: unexpected character %q in bracket at position %d", ch, p.pos)
}

func (p *parser) parseFilterSegment() (Segment, error) {
	expr, err := p.parseLogicalOr(0)
	if err != nil {
		return nil, err
	}

	// Must end with ]
	if !p.consume(']') {
		return nil, fmt.Errorf("jsonpath: expected ']' after filter expression")
	}

	return FilterSegment{Expr: expr}, nil
}

// maxFilterNesting caps how deep a filter's parentheses can nest, so that an
// expression of nothing but '(' cannot exhaust the stack.
const maxFilterNesting = 100

// parseLogicalOr parses conditions joined by ||, which binds less tightly than
// &&. nesting is the number of parentheses open around it. It and the two
// below leave p past any whitespace that follows what they read.
func (p *parser) parseLogicalOr(nesting int) (*FilterExpr, error) {
	return p.parseJoined("||", nesting, p.parseLogicalAnd)
}

// parseLogicalAnd parses conditions joined by &&.
func (p *parser) parseLogicalAnd(nesting int) (*FilterExpr, error) {
	return p.parseJoined("&&", nesting, p.parseFilterOperand)
}

// parseJoined parses one or more operands with op between them.
func (p *parser) parseJoined(op string, nesting int, operand func(int) (*FilterExpr, error)) (*FilterExpr, error) {
	expr, err := operand(nesting)
	if err != nil {
		return nil, err
	}
	for strings.HasPrefix(p.input[p.pos:], op) {
		p.pos += len(op)
		right, err := operand(nesting)
		if err != nil {
			return nil, err
		}
		expr = &FilterExpr{Left: expr, Right: right, LogicOp: op}
	}
	return expr, nil
}

// parseFilterOperand parses a condition, or an expression in parentheses.
func (p *parser) parseFilterOperand(nesting int) (*FilterExpr, error) {
	p.skipWhitespace()

	var expr *FilterExpr
	var err error
	if open := p.pos; p.consume('(') {
		if nesting == maxFilterNesting {
			return nil, fmt.Errorf("jsonpath: more than %d nested '(' in filter expression", maxFilterNesting)
		}
		expr, err = p.parseLogicalOr(nesting + 1)
		if err == nil && !p.consume(')') {
			err = fmt.Errorf("jsonpath: expected ')' at position %d to close the '(' at position %d", p.pos, open)
		}
	} else {
		expr, err = p.parseFilterExpr()
	}
	if err != nil {
		return nil, err
	}

	p.skipWhitespace()
	return expr, nil
}

// parseFilterExpr parses a single filter condition: @.field op value, or
// @.field or !@.field, which ask whether the member is there
func (p *parser) parseFilterExpr() (*FilterExpr, error) {
	not := p.pos
	negated := p.consume('!')
	if negated {
		p.skipWhitespace()
		if p.peek() == '(' {
			return nil, fmt.Errorf("jsonpath: '!' at position %d is not supported before '('", not)
		}
	}

	// Skip optional @ at start
	start := p.pos
	current := p.consume('@')

	// Must have . after @
	if !p.consume('.') {
		return nil, fmt.Errorf("jsonpath: expected '@.' in filter expression at position %d", p.pos)
	}

	// Parse field name
	field := p.parseIdentifier()
	if field == "" {
		return nil, fmt.Errorf("jsonpath: expected field name in filter at position %d", p.pos)
	}

	// Skip whitespace
	p.skipWhitespace()

	if p.atConditionEnd() {
		// The @ is optional before a comparison alone.
		if !current {
			return nil, fmt.Errorf("jsonpath: expected '@.' in filter expression at position %d", start)
		}
		if negated {
			return &FilterExpr{Field: field, Operator: opAbsent}, nil
		}
		return &FilterExpr{Field: field, Operator: opExists}, nil
	}

	// Parse operator
	op := p.parseOperator()
	if op == "" {
		return nil, fmt.Errorf("jsonpath: expected operator in filter at position %d", p.pos)
	}
	if negated {
		return nil, fmt.Errorf("jsonpath: '!' at position %d applies to a name alone, not to a comparison", not)
	}

	// Skip whitespace
	p.skipWhitespace()

	// Parse value
	value, err := p.parseValue()
	if err != nil {
		return nil, err
	}

	return &FilterExpr{
		Field:    field,
		Operator: op,
		Value:    value,
	}, nil
}

// atConditionEnd reports whether p is at what can follow a whole condition, or
// at the end of the input, where the caller says what is missing.
func (p *parser) atConditionEnd() bool {
	rest := p.input[p.pos:]
	return rest == "" || rest[0] == ']' || rest[0] == ')' ||
		strings.HasPrefix(rest, "&&") || strings.HasPrefix(rest, "||")
}

func (p *parser) parseIdentifier() string {
	start := p.pos
	for p.pos < len(p.input) {
		ch := p.input[p.pos]
		// Allow alphanumeric, underscore, hyphen (for x-* extensions)
		if isIdentChar(ch) {
			p.pos++
		} else {
			break
		}
	}
	return p.input[start:p.pos]
}

func (p *parser) parseQuotedString(quote byte) (string, error) {
	var result strings.Builder
	for p.pos < len(p.input) {
		ch := p.input[p.pos]
		if ch == quote {
			p.pos++
			return result.String(), nil
		}
		if ch == '\\' && p.pos+1 < len(p.input) {
			p.pos++
			escaped := p.input[p.pos]
			switch escaped {
			case 'n':
				result.WriteByte('\n')
			case 't':
				result.WriteByte('\t')
			case '\\':
				result.WriteByte('\\')
			case '\'':
				result.WriteByte('\'')
			case '"':
				result.WriteByte('"')
			default:
				result.WriteByte(escaped)
			}
			p.pos++
			continue
		}
		result.WriteByte(ch)
		p.pos++
	}
	return "", fmt.Errorf("jsonpath: unterminated string at position %d", p.pos)
}

func (p *parser) parseNumber() string {
	start := p.pos
	if p.pos < len(p.input) && p.input[p.pos] == '-' {
		p.pos++
	}
	for p.pos < len(p.input) && unicode.IsDigit(rune(p.input[p.pos])) {
		p.pos++
	}
	// Handle decimal part
	if p.pos < len(p.input) && p.input[p.pos] == '.' {
		p.pos++
		for p.pos < len(p.input) && unicode.IsDigit(rune(p.input[p.pos])) {
			p.pos++
		}
	}
	return p.input[start:p.pos]
}

func (p *parser) parseOperator() string {
	if p.pos+1 < len(p.input) {
		twoChar := p.input[p.pos : p.pos+2]
		switch twoChar {
		case "==", "!=", "<=", ">=":
			p.pos += 2
			return twoChar
		}
	}
	if p.pos < len(p.input) {
		ch := p.input[p.pos]
		if ch == '<' || ch == '>' {
			p.pos++
			return string(ch)
		}
	}
	return ""
}

func (p *parser) parseValue() (any, error) {
	p.skipWhitespace()

	if p.pos >= len(p.input) {
		return nil, fmt.Errorf("jsonpath: expected value at position %d", p.pos)
	}

	ch := p.peek()

	// Quoted string
	if ch == '\'' || ch == '"' {
		quote := ch
		p.advance()
		return p.parseQuotedString(quote)
	}

	// Boolean or null
	if strings.HasPrefix(p.input[p.pos:], "true") {
		p.pos += 4
		return true, nil
	}
	if strings.HasPrefix(p.input[p.pos:], "false") {
		p.pos += 5
		return false, nil
	}
	if strings.HasPrefix(p.input[p.pos:], "null") {
		p.pos += 4
		return nil, nil
	}

	// Number
	if unicode.IsDigit(rune(ch)) || ch == '-' {
		numStr := p.parseNumber()
		if strings.Contains(numStr, ".") {
			f, err := strconv.ParseFloat(numStr, 64)
			if err != nil {
				return nil, fmt.Errorf("jsonpath: invalid number %q: %w", numStr, err)
			}
			return f, nil
		}
		i, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("jsonpath: invalid number %q: %w", numStr, err)
		}
		return i, nil
	}

	return nil, fmt.Errorf("jsonpath: unexpected character %q when parsing value at position %d", ch, p.pos)
}

func (p *parser) peek() byte {
	if p.pos >= len(p.input) {
		return 0
	}
	return p.input[p.pos]
}

func (p *parser) advance() {
	if p.pos < len(p.input) {
		p.pos++
	}
}

func (p *parser) consume(ch byte) bool {
	if p.peek() == ch {
		p.advance()
		return true
	}
	return false
}

func (p *parser) skipWhitespace() {
	for p.pos < len(p.input) && unicode.IsSpace(rune(p.input[p.pos])) {
		p.pos++
	}
}

func isIdentChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') ||
		(ch >= 'A' && ch <= 'Z') ||
		(ch >= '0' && ch <= '9') ||
		ch == '_' || ch == '-'
}
