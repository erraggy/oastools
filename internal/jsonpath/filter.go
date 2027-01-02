package jsonpath

import (
	"encoding/json"
	"fmt"

	"github.com/erraggy/oastools/internal/equalutil"
)

// evalFilter evaluates a filter expression against a value.
//
// The value is typically a map[string]any representing an object.
// Returns true if the filter matches, false otherwise.
// Supports both simple conditions and compound expressions with && and ||.
func evalFilter(value any, expr *FilterExpr) bool {
	if expr == nil {
		return true
	}

	// Check if this is a compound expression
	if expr.LogicOp != "" {
		leftResult := evalFilter(value, expr.Left)
		rightResult := evalFilter(value, expr.Right)

		switch expr.LogicOp {
		case "&&":
			return leftResult && rightResult
		case "||":
			return leftResult || rightResult
		default:
			return false
		}
	}

	// Simple condition: @.field op value, @.field or !@.field
	fieldValue, exists := getFieldValue(value, expr.Field)
	switch expr.Operator {
	case opExists:
		return exists
	case opAbsent:
		return !exists
	}
	if !exists {
		// RFC 9535 section 2.3.5.2.2: a member that is not there equals
		// no value, null included.
		return expr.Operator == "!="
	}
	return compare(fieldValue, expr.Operator, expr.Value)
}

// getFieldValue extracts a field value from an object, and reports whether the
// object has the field.
//
// Supports nested fields using dot notation (e.g., "outer.inner").
func getFieldValue(obj any, field string) (any, bool) {
	m, ok := obj.(map[string]any)
	if !ok {
		return nil, false
	}

	// Handle nested fields (e.g., "x-custom.nested")
	// For now, we only support single-level field access
	val, exists := m[field]
	return val, exists
}

// compare performs a comparison between two values using the given operator.
func compare(left any, op string, right any) bool {
	// Handle nil cases
	if left == nil && right == nil {
		return op == "==" || op == "<=" || op == ">="
	}
	if left == nil || right == nil {
		return op == "!="
	}
	// Not being able to compare two numbers is not their being unequal, so !=
	// does not select the node either. Against a string or a boolean the answer
	// needs no reading.
	if (unread(left) && number(right)) || (unread(right) && number(left)) {
		return false
	}

	switch op {
	case "==":
		return equalValues(left, right)
	case "!=":
		return !equalValues(left, right)
	case "<":
		return compareLess(left, right)
	case "<=":
		return compareLess(left, right) || equalValues(left, right)
	case ">":
		return compareLess(right, left)
	case ">=":
		return compareLess(right, left) || equalValues(left, right)
	default:
		return false
	}
}

// equalValues reports whether left and right are one value, reading two numbers
// as equalutil.CompareNumbers does.
func equalValues(left, right any) bool {
	if order, ok := equalutil.CompareNumbers(left, right); ok {
		return order == 0
	}
	return equalutil.JSONEqual(left, right)
}

// unread reports whether v is a json.Number that spells no number equalutil
// reads (see equalutil.UnreadNumber), which only a document built in Go can
// hold.
func unread(v any) bool {
	n, ok := v.(json.Number)
	return ok && equalutil.ExactNumber(n) == nil
}

// number reports whether v is a number, read or not.
func number(v any) bool {
	if _, ok := v.(json.Number); ok {
		return true
	}
	return equalutil.ExactNumber(v) != nil
}

// compareLess reports whether left < right, for two numbers of any Go types or
// two strings. Values of other types have no order.
func compareLess(left, right any) bool {
	if order, ok := equalutil.CompareNumbers(left, right); ok {
		return order < 0
	}
	leftStr, leftIsStr := left.(string)
	rightStr, rightIsStr := right.(string)
	return leftIsStr && rightIsStr && leftStr < rightStr
}

// String returns a string representation of the filter expression.
func (f *FilterExpr) String() string {
	switch f.Operator {
	case opExists, opAbsent:
		return f.Operator + "@." + f.Field
	}
	return fmt.Sprintf("@.%s %s %v", f.Field, f.Operator, f.Value)
}
