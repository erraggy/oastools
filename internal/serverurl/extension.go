package serverurl

import (
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/parser"
)

// Extension is the specification extension in which an OAS 2.0 document keeps
// a servers list it cannot state, on the document, a path item or an
// operation: a conversion from OAS 3.x writes it, and a conversion back reads
// it as the servers. Its value is the plain maps and lists a parsed extension
// holds.
const Extension = "x-servers"

// FromExtension reads the value of an x-servers extension as a servers list,
// which shares its extension values with value. ok is false for anything but a
// list of Server Objects holding at least one. Each Server comes from the entry
// at the same position of the list.
func FromExtension(value any) (servers []*parser.Server, ok bool) {
	list, isList := value.([]any)
	if !isList || len(list) == 0 {
		return nil, false
	}
	servers = make([]*parser.Server, 0, len(list))
	for _, item := range list {
		entry, isMap := item.(map[string]any)
		if !isMap {
			return nil, false
		}
		server := &parser.Server{Extra: extensionsOf(entry)}
		url, hasURL := entry["url"].(string)
		if !hasURL || !optionalString(entry, "description", &server.Description) || !optionalString(entry, "name", &server.Name) {
			return nil, false
		}
		server.URL = url
		if raw, present := entry["variables"]; present {
			variables, isMap := raw.(map[string]any)
			if !isMap {
				return nil, false
			}
			server.Variables = make(map[string]parser.ServerVariable, len(variables))
			for name, rawVariable := range variables {
				variable, isVariable := serverVariableFromExtension(rawVariable)
				if !isVariable {
					return nil, false
				}
				server.Variables[name] = variable
			}
		}
		servers = append(servers, server)
	}
	return servers, true
}

func serverVariableFromExtension(value any) (variable parser.ServerVariable, ok bool) {
	entry, isMap := value.(map[string]any)
	if !isMap {
		return variable, false
	}
	variable.Extra = extensionsOf(entry)
	if !optionalString(entry, "description", &variable.Description) {
		return variable, false
	}
	if _, present := entry["default"]; !present {
		variable.DefaultAbsent = true
	} else if !optionalString(entry, "default", &variable.Default) {
		return variable, false
	}
	if raw, present := entry["enum"]; present {
		enum, isList := raw.([]any)
		if !isList {
			return variable, false
		}
		variable.Enum = make([]string, len(enum))
		for i, item := range enum {
			if variable.Enum[i], ok = item.(string); !ok {
				return variable, false
			}
		}
	}
	return variable, true
}

// optionalString sets dst to the string entry holds under key. It reports false
// when the key holds something else.
func optionalString(entry map[string]any, key string, dst *string) bool {
	value, present := entry[key]
	if !present {
		return true
	}
	text, isString := value.(string)
	*dst = text
	return isString
}

// extensionsOf returns the specification extensions among entry's keys, or nil
// when it has none. The values are entry's own.
func extensionsOf(entry map[string]any) map[string]any {
	var extensions map[string]any
	for key, value := range entry {
		if httputil.IsExtensionKey(key) {
			if extensions == nil {
				extensions = make(map[string]any)
			}
			extensions[key] = value
		}
	}
	return extensions
}
