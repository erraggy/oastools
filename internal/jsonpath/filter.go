package jsonpath

import (
	"encoding/json"
	"fmt"

	"github.com/erraggy/oastools/internal/equalutil"
)

// RoundedInteger is an integer that a filter compares as the float64 nearest to
// it, and that its document is written with in full. The caller puts one in place
// of the integer before it queries a document, and takes it out again after.
type RoundedInteger struct {
	Integer any     // an int, an int64 or a uint64
	Rounded float64 // what a filter reads
}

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

	// Simple condition: @.field op value
	fieldValue := getFieldValue(value, expr.Field)
	if n, ok := fieldValue.(RoundedInteger); ok {
		fieldValue = n.Rounded
	}
	return compare(fieldValue, expr.Operator, expr.Value)
}

// getFieldValue extracts a field value from an object.
//
// Supports nested fields using dot notation (e.g., "outer.inner").
func getFieldValue(obj any, field string) any {
	m, ok := obj.(map[string]any)
	if !ok {
		return nil
	}

	// Handle nested fields (e.g., "x-custom.nested")
	// For now, we only support single-level field access
	val, exists := m[field]
	if !exists {
		return nil
	}
	return val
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
	return fmt.Sprintf("@.%s %s %v", f.Field, f.Operator, f.Value)
}
