package parser

import (
	"bytes"
	"encoding/json"
	"sort"
)

// appendJSONExtras appends root extension keys to an already marshaled JSON
// object, so the object's own fields keep the order the struct wrote them in
// instead of being sorted with the extensions. Extensions are written in key
// order.
func appendJSONExtras(base []byte, extra map[string]any) ([]byte, error) {
	base = bytes.TrimSpace(base)
	if len(extra) == 0 || len(base) < 2 || base[0] != '{' || base[len(base)-1] != '}' {
		return base, nil
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var buf bytes.Buffer
	buf.Write(base[:len(base)-1])
	empty := len(bytes.TrimSpace(base[1:len(base)-1])) == 0
	for _, k := range keys {
		if !empty {
			buf.WriteByte(',')
		}
		empty = false
		key, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		val, err := marshalToJSON(extra[k])
		if err != nil {
			return nil, err
		}
		buf.Write(val)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}
