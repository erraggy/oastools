package builder

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
)

// checkExtensionKeys records invalid option keys before they become Extra
// fields. Extra can legitimately hold non-extension fields from a parsed
// document, so this check applies to builder options, not imported documents.
// describe identifies a component within the operation, if needed, and is
// evaluated only when an invalid key is found.
func (b *Builder) checkExtensionKeys(extensions map[string]any, location BuilderError, describe func() string) {
	for _, key := range maputil.SortedKeys(extensions) {
		if strings.HasPrefix(key, "x-") {
			continue
		}
		err := location
		err.Field = key
		err.Message = fmt.Sprintf("extension name %q must start with x-", key)
		if describe != nil {
			err.Message = describe() + ": " + err.Message
		}
		b.errors = append(b.errors, &err)
	}
}

// checkOperationExtensions checks all extension-bearing options before they
// are copied or converted into the operation's version-specific fields.
func (b *Builder) checkOperationExtensions(cfg *operationConfig, method, path string, component ComponentType) {
	location := BuilderError{Component: component, Method: method, Path: path, OperationID: cfg.operationID}
	b.checkExtensionKeys(cfg.extensions, location, nil)

	location.Component = ComponentRequestBody
	if cfg.requestBody != nil {
		b.checkExtensionKeys(cfg.requestBody.body.Extra, location, nil)
	}

	location.Component = ComponentParameter
	for _, param := range cfg.parameters {
		if param.config != nil {
			b.checkExtensionKeys(param.config.extensions, location, func() string {
				return fmt.Sprintf("%s parameter %q", param.param.In, param.param.Name)
			})
		}
	}
	for _, param := range cfg.formParams {
		b.checkExtensionKeys(param.config.extensions, location, func() string {
			return fmt.Sprintf("form parameter %q", param.name)
		})
	}

	location.Component = ComponentResponse
	// Only sort responses when one holds extensions. Ordinary operations
	// without extensions do not need to allocate a sorted list.
	for _, resp := range cfg.responses {
		if len(resp.response.Extra) == 0 {
			continue
		}
		for _, code := range maputil.SortedKeys(cfg.responses) {
			b.checkExtensionKeys(cfg.responses[code].response.Extra, location, func() string {
				return "response " + code
			})
		}
		break
	}
}
