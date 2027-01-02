package generator

import (
	"bytes"
	"fmt"

	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// The styles the generated queryString takes. styleTabDelimited is no OpenAPI
// style: it stands for the tsv collectionFormat of OAS 2.0.
const (
	styleDeepObject   = "deepObject"
	styleTabDelimited = "tabDelimited"
)

// querySerial is how a generated client writes one query parameter: the style
// the generated queryString takes, whether each item of a list or property of
// an object gets a pair of its own, and whether bytes are sent as they are
// (format binary) and not as base64.
type querySerial struct {
	style   string
	explode bool
	binary  bool
}

// querySerial reads the style and explode of an OAS 3.x query parameter, with
// the defaults of the Parameter Object. A style a query parameter does not take
// is read as form, so no text of the document is written as a style.
func (cg *oas3CodeGenerator) querySerial(param *parser.Parameter) querySerial {
	style := paramutil.StyleForm
	switch param.Style {
	case paramutil.StyleSpaceDelimited, paramutil.StylePipeDelimited, styleDeepObject:
		style = param.Style
	}
	explode := paramutil.DefaultExplode(style)
	if param.Explode != nil {
		explode = *param.Explode
	}
	var shape ParamBindData
	cg.shapeParam(&shape, param)
	return querySerial{style: style, explode: explode, binary: shape.Binary}
}

// querySerial reads the collectionFormat of an OAS 2.0 query parameter, which is
// csv when it names none or one the Parameter Object does not list.
func (cg *oas2CodeGenerator) querySerial(param *parser.Parameter) querySerial {
	serial := querySerial{style: paramutil.StyleForm}
	switch param.CollectionFormat {
	case "multi":
		serial.explode = true
	case "ssv":
		serial.style = paramutil.StyleSpaceDelimited
	case "tsv":
		serial.style = styleTabDelimited
	case "pipes":
		serial.style = paramutil.StylePipeDelimited
	}
	var shape ParamBindData
	cg.shapeParam(&shape, param)
	serial.binary = shape.Binary
	return serial
}

// writeQueryStringBuilding writes the code that adds each query parameter to
// the path. The generated queryString leaves out a nil pointer and sends any
// other as what it points to.
func writeQueryStringBuilding(buf *bytes.Buffer, queryParams []*parser.Parameter, fields map[*parser.Parameter]string,
	paramToGoType func(*parser.Parameter) string, serialOf func(*parser.Parameter) querySerial, responseType string, limit *outputLimit) {
	if len(queryParams) == 0 {
		return
	}
	buf.WriteString("\tvar query queryString\n")
	buf.WriteString("\tif params != nil {\n")
	types := 0
	for _, param := range queryParams {
		// writeParamsStruct, which has no limit of its own, writes each of
		// these types.
		types += len(queryFieldType(param, paramToGoType(param)))
		limit.hold(buf.Len() + types)
		serial := serialOf(param)
		add := "add"
		if serial.binary {
			add = "addBinary"
		}
		fmt.Fprintf(buf, "\t\tquery.%s(%q, %q, %t, params.%s)\n", add, param.Name, serial.style, serial.explode, fields[param])
	}
	buf.WriteString("\t}\n")
	buf.WriteString("\tif err := query.err; err != nil {\n")
	fmt.Fprintf(buf, "\t\treturn %s, err\n", zeroValue(responseType))
	buf.WriteString("\t}\n")
	buf.WriteString("\tpath += query.String()\n")
}

// sendQueries reports whether a named operation has a query parameter.
func (l operationList) sendQueries() bool {
	for o := range l.named() {
		for _, param := range o.op.Parameters {
			if param != nil && param.In == parser.ParamInQuery {
				return true
			}
		}
	}
	return false
}

// writeQueryHelperImports writes, into the import block of the file that holds
// queryHelpers, the packages they use beside those a client file always
// lists. Formatting takes out the ones a file does not use, which costs far
// less than having it find the ones that are missing.
func writeQueryHelperImports(buf *bytes.Buffer) {
	for _, path := range [...]string{"encoding/base64", "errors", "reflect", "sort", "strconv"} {
		fmt.Fprintf(buf, "\t%q\n", path)
	}
}

// queryHelpers are the declarations that write the query of a request.
const queryHelpers = `
// queryString is the query of a request as it is sent. Each parameter is
// written as its style says.
type queryString struct {
	names []string // the name of each pair
	pairs []string // each pair as it is sent, percent-encoded
	err   error    // the first value that has no form in a query
}

// String returns the query behind its "?", or nothing when it is empty. The
// pairs are in the order of their names, and those of one name in the order
// they were added.
func (q *queryString) String() string {
	if len(q.pairs) == 0 {
		return ""
	}
	sort.Stable(q)
	return "?" + strings.Join(q.pairs, "&")
}

func (q *queryString) Len() int           { return len(q.pairs) }
func (q *queryString) Less(i, j int) bool { return q.names[i] < q.names[j] }
func (q *queryString) Swap(i, j int) {
	q.names[i], q.names[j] = q.names[j], q.names[i]
	q.pairs[i], q.pairs[j] = q.pairs[j], q.pairs[i]
}

// pair adds one pair. The value is as it is sent.
func (q *queryString) pair(name, value string) {
	q.names = append(q.names, name)
	q.pairs = append(q.pairs, url.QueryEscape(name)+"="+value)
}

// add writes the parameter name with value. Nothing is written for a nil
// pointer, an empty list or an empty object. Text, numbers and booleans are one
// pair, a time is written as RFC 3339 and bytes as base64; a number JSON has no
// form for, such as NaN, is an error. A list or an object
// is written as style and explode say: a pair for each item or property when
// explode is true, and otherwise one pair whose value joins the items, or the
// names and values of the properties in the order of the names, with a comma
// (style form), a space (spaceDelimited), a bar (pipeDelimited) or a tab
// (tabDelimited). The style deepObject writes name[property]=value for each
// property. Names and values are percent-encoded, so none reaches past its own
// place in the query, and the pairs are sent in the order of their names. A value with no form in a query, such as a list in a
// list or in an object, is kept as the error of the query.
func (q *queryString) add(name, style string, explode bool, value any) {
	q.write(name, style, explode, false, value)
}

// addBinary is add for format binary, whose bytes are sent as they are.
func (q *queryString) addBinary(name, style string, explode bool, value any) {
	q.write(name, style, explode, true, value)
}

func (q *queryString) write(name, style string, explode, binary bool, value any) {
	if q.err != nil {
		return
	}
	kind, parts, err := queryParts(reflect.ValueOf(value), binary, false)
	if err == nil && style == "deepObject" && kind == queryList {
		err = errors.New("the style deepObject has no form for a list")
	}
	if err != nil {
		q.err = fmt.Errorf("query parameter %q: %w", name, err)
		return
	}
	if len(parts) == 0 {
		return
	}
	switch {
	case kind == queryText:
		q.pair(name, url.QueryEscape(parts[0]))
	case kind == queryObject && style == "deepObject":
		for i := 0; i < len(parts); i += 2 {
			q.pair(name+"["+parts[i]+"]", url.QueryEscape(parts[i+1]))
		}
	case kind == queryObject && explode:
		for i := 0; i < len(parts); i += 2 {
			q.pair(parts[i], url.QueryEscape(parts[i+1]))
		}
	case explode:
		for _, part := range parts {
			q.pair(name, url.QueryEscape(part))
		}
	default:
		separator := ","
		switch style {
		case "spaceDelimited":
			separator = "%20"
		case "pipeDelimited":
			separator = "%7C"
		case "tabDelimited":
			separator = "%09"
		}
		for i, part := range parts {
			parts[i] = url.QueryEscape(part)
		}
		q.pair(name, strings.Join(parts, separator))
	}
}

// What queryParts found a value to be.
const (
	queryNothing = iota // nil
	queryText           // parts holds the one text
	queryList           // parts holds the text of each item
	queryObject         // parts holds the name and the text of each property in turn
)

// queryParts reads a query parameter's value as the texts a query is written
// from. An item of a list or a property of an object (inside) has to be a
// text, so a list or an object there is named and not read: it has no form,
// and it may be the very one that holds it.
func queryParts(v reflect.Value, binary, inside bool) (kind int, parts []string, err error) {
	// What a nil pointer holds is of the kind Invalid. No value a caller
	// writes by hand is behind this many pointers, and one that leads back to
	// itself is behind any number.
	for steps := 0; v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface; steps++ {
		if steps == 64 {
			return 0, nil, errors.New("the value holds itself")
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Invalid:
		return queryNothing, nil, nil
	case reflect.String:
		return queryText, []string{v.String()}, nil
	case reflect.Struct:
		if timeType := reflect.TypeOf(time.Time{}); v.Type().ConvertibleTo(timeType) {
			// MarshalText writes RFC 3339 and refuses a year or a zone the
			// format has no form for, which Format would write anyway.
			text, err := v.Convert(timeType).Interface().(time.Time).MarshalText()
			if err != nil {
				return 0, nil, err
			}
			return queryText, []string{string(text)}, nil
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			// An element can be of a named type, which reflect.Copy refuses.
			data := make([]byte, v.Len())
			for i := range data {
				data[i] = byte(v.Index(i).Uint())
			}
			if binary {
				return queryText, []string{string(data)}, nil
			}
			return queryText, []string{base64.StdEncoding.EncodeToString(data)}, nil
		}
		if inside {
			return queryList, nil, nil
		}
		for i := 0; i < v.Len(); i++ {
			itemKind, item, err := queryParts(v.Index(i), binary, true)
			if err != nil {
				return 0, nil, err
			}
			if itemKind != queryText {
				return 0, nil, fmt.Errorf("item %d is not text, a number or a boolean", i)
			}
			parts = append(parts, item[0])
		}
		return queryList, parts, nil
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			break
		}
		if inside {
			return queryObject, nil, nil
		}
		names := make([]string, 0, v.Len())
		values := make(map[string]reflect.Value, v.Len())
		for entries := v.MapRange(); entries.Next(); {
			names = append(names, entries.Key().String())
			values[entries.Key().String()] = entries.Value()
		}
		sort.Strings(names)
		for _, name := range names {
			propertyKind, property, err := queryParts(values[name], binary, true)
			if err != nil {
				return 0, nil, err
			}
			if propertyKind == queryNothing {
				continue // a property that is null is one left out
			}
			if propertyKind != queryText {
				return 0, nil, fmt.Errorf("property %q is not text, a number or a boolean", name)
			}
			parts = append(parts, name, property[0])
		}
		return queryObject, parts, nil
	}

	// Anything else is read as the JSON it is sent as in a body, which writes
	// a number or a boolean, names the properties of a struct and writes a
	// union as the value it holds.
	data, err := json.Marshal(v.Interface())
	if err != nil {
		return 0, nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return 0, nil, err
	}
	if text, ok := queryJSONText(decoded); ok {
		return queryText, []string{text}, nil
	}
	if decoded == nil {
		return queryNothing, nil, nil
	}
	if list, ok := decoded.([]any); ok {
		for i, item := range list {
			text, ok := queryJSONText(item)
			if !ok {
				return 0, nil, fmt.Errorf("item %d is not text, a number or a boolean", i)
			}
			parts = append(parts, text)
		}
		return queryList, parts, nil
	}
	object, _ := decoded.(map[string]any)
	names := make([]string, 0, len(object))
	for name := range object {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if object[name] == nil {
			continue // a property that is null is one left out
		}
		text, ok := queryJSONText(object[name])
		if !ok {
			return 0, nil, fmt.Errorf("property %q is not text, a number or a boolean", name)
		}
		parts = append(parts, name, text)
	}
	return queryObject, parts, nil
}

// queryJSONText returns a decoded JSON value that is one text in a query.
func queryJSONText(value any) (string, bool) {
	switch value := value.(type) {
	case string:
		return value, true
	case json.Number:
		return value.String(), true
	case bool:
		return strconv.FormatBool(value), true
	}
	return "", false
}
`
