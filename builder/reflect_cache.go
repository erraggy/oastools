package builder

import (
	"reflect"
)

// schemaCache records the schema name decided for each struct type. A name is
// reserved before the type's fields are generated, so a type reaching itself
// through its fields refers to the name it will be registered under.
type schemaCache struct {
	byName     map[string]reflect.Type // Name → the type holding it
	nameByType map[reflect.Type]string // Type → the name its $refs point at
}

// newSchemaCache creates a new schema cache.
func newSchemaCache() *schemaCache {
	return &schemaCache{
		byName:     make(map[string]reflect.Type),
		nameByType: make(map[reflect.Type]string),
	}
}

// nameOf returns the name decided for t, and whether one was.
func (c *schemaCache) nameOf(t reflect.Type) (string, bool) {
	name, ok := c.nameByType[t]
	return name, ok
}

// holder returns the type holding name, or nil if none does.
func (c *schemaCache) holder(name string) reflect.Type {
	return c.byName[name]
}

// reserve gives name to t.
func (c *schemaCache) reserve(t reflect.Type, name string) {
	c.byName[name] = t
	c.nameByType[t] = name
}

// pointAt records that t's $refs point at name without t holding it: a name
// t was refused, so later uses do not report the conflict again, or the name
// t's schema was folded into. An empty name records that t was given none.
func (c *schemaCache) pointAt(t reflect.Type, name string) {
	c.nameByType[t] = name
}
