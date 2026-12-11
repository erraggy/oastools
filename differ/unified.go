package differ

import (
	"fmt"

	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// diffOAS2Unified compares two OAS 2.0 documents
func (d *Differ) diffOAS2Unified(source, target *parser.OAS2Document, result *DiffResult) {
	basePath := "document"

	d.sharedParams = sharedParameters(source.Parameters, target.Parameters)

	// Compare Info
	d.diffInfoUnified(source.Info, target.Info, basePath+".info", result)

	// Compare Host, BasePath, Schemes
	if source.Host != target.Host {
		d.addChange(result, basePath+".host", ChangeTypeModified, CategoryServer,
			SeverityWarning, source.Host, target.Host, fmt.Sprintf("host changed from %q to %q", source.Host, target.Host))
	}

	if source.BasePath != target.BasePath {
		d.addChange(result, basePath+".basePath", ChangeTypeModified, CategoryServer,
			SeverityWarning, source.BasePath, target.BasePath, fmt.Sprintf("basePath changed from %q to %q", source.BasePath, target.BasePath))
	}

	d.diffStringSlicesUnified(source.Schemes, target.Schemes, basePath+".schemes", CategoryServer, "scheme", result)

	// Compare Consumes/Produces
	d.diffStringSlicesUnified(source.Consumes, target.Consumes, basePath+".consumes", CategoryOperation, "consumes media type", result)
	d.diffStringSlicesUnified(source.Produces, target.Produces, basePath+".produces", CategoryOperation, "produces media type", result)

	// Compare Paths
	d.diffPathsUnified(source.Paths, target.Paths, basePath+".paths", result)

	// Compare Definitions
	d.diffSchemasUnified(source.Definitions, target.Definitions, basePath+".definitions", result)

	// Compare the reusable parameters and responses
	diffDefinitionsUnified(d, source.Parameters, target.Parameters, basePath+".parameters", "parameter", CategoryParameter, d.diffParameterDefinitionUnified, result)
	diffDefinitionsUnified(d, source.Responses, target.Responses, basePath+".responses", "response", CategoryResponse, d.diffResponseUnified, result)

	// Compare Security Definitions
	d.diffSecuritySchemesUnified(source.SecurityDefinitions, target.SecurityDefinitions, basePath+".securityDefinitions", result)

	// Compare Tags
	d.diffTagsUnified(source.Tags, target.Tags, basePath+".tags", result)

	// Compare Extensions
	d.diffExtrasUnified(source.Extra, target.Extra, basePath, result)
}

// diffOAS3Unified compares two OAS 3.x documents
func (d *Differ) diffOAS3Unified(source, target *parser.OAS3Document, result *DiffResult) {
	basePath := "document"

	// Compare Info
	d.diffInfoUnified(source.Info, target.Info, basePath+".info", result)

	if source.Components != nil && target.Components != nil {
		d.sharedParams = sharedParameters(source.Components.Parameters, target.Components.Parameters)
	}

	// Compare Servers
	d.diffServersUnified(source.Servers, target.Servers, basePath+".servers", result)

	// Compare Paths
	d.diffPathsUnified(source.Paths, target.Paths, basePath+".paths", result)

	// Compare Webhooks (OAS 3.1+)
	if source.Webhooks != nil || target.Webhooks != nil {
		d.diffWebhooksUnified(source.Webhooks, target.Webhooks, basePath+".webhooks", result)
	}

	// Compare Components
	if source.Components != nil || target.Components != nil {
		d.diffComponentsUnified(source.Components, target.Components, basePath+".components", result)
	}

	// Compare Tags
	d.diffTagsUnified(source.Tags, target.Tags, basePath+".tags", result)

	// Compare Extensions
	d.diffExtrasUnified(source.Extra, target.Extra, basePath, result)
}

// diffCrossVersionUnified compares documents of different OAS versions
func (d *Differ) diffCrossVersionUnified(source, target parser.ParseResult, result *DiffResult) {
	// Report version change
	d.addChange(result, "document", ChangeTypeModified, CategoryInfo,
		SeverityWarning, source.Version, target.Version, fmt.Sprintf("OAS version changed from %s to %s (cross-version diff has limitations)", source.Version, target.Version))

	// Compare what we can (Info and Paths exist in both)
	var sourceInfo, targetInfo *parser.Info
	var sourcePaths, targetPaths parser.Paths

	if doc, ok := source.OAS2Document(); ok {
		sourceInfo = doc.Info
		sourcePaths = doc.Paths
	} else if doc, ok := source.OAS3Document(); ok {
		sourceInfo = doc.Info
		sourcePaths = doc.Paths
	}

	if doc, ok := target.OAS2Document(); ok {
		targetInfo = doc.Info
		targetPaths = doc.Paths
	} else if doc, ok := target.OAS3Document(); ok {
		targetInfo = doc.Info
		targetPaths = doc.Paths
	}

	d.diffInfoUnified(sourceInfo, targetInfo, "document.info", result)
	d.diffPathsUnified(sourcePaths, targetPaths, "document.paths", result)

	// A $ref naming one component in both documents is not read where it stands,
	// so the schemas and responses both declare under one name are compared here.
	// A conversion renames and moves definitions, so one declared on a single
	// side is not reported. A response's body is compared only within a version.
	schemas, responses := "document.components.schemas", "document.components.responses"
	if _, ok := source.OAS2Document(); ok {
		schemas, responses = "document.definitions", "document.responses"
	}
	d.diffSchemasUnified(declaredIn(d.sourceRefs.schemas, d.targetRefs.schemas), declaredIn(d.targetRefs.schemas, d.sourceRefs.schemas), schemas, result)
	diffDefinitionsUnified(d, declaredIn(d.sourceRefs.responses, d.targetRefs.responses), declaredIn(d.targetRefs.responses, d.sourceRefs.responses),
		responses, "response", CategoryResponse, d.diffResponseUnified, result)
}

// declaredIn returns the entries of definitions whose names other declares too.
func declaredIn[V any](definitions, other map[string]V) map[string]V {
	shared := make(map[string]V)
	for name, definition := range definitions {
		if _, ok := other[name]; ok {
			shared[name] = definition
		}
	}
	return shared
}

// diffUnified performs the unified diff that handles both ModeSimple and ModeBreaking
func (d *Differ) diffUnified(source, target parser.ParseResult, result *DiffResult) {
	// The resolvers belong to this run, so it works on its own copy of the Differ
	// and one Differ can serve several runs at once.
	run := *d
	d = &run

	// Compare based on OAS version
	sourceOAS2, sourceIsOAS2 := source.OAS2Document()
	targetOAS2, targetIsOAS2 := target.OAS2Document()
	sourceOAS3, sourceIsOAS3 := source.OAS3Document()
	targetOAS3, targetIsOAS3 := target.OAS3Document()

	d.sourceParams = parameterResolver(source)
	d.targetParams = parameterResolver(target)
	d.sourceRefs = newRefDoc(source)
	d.targetRefs = newRefDoc(target)
	d.bothOAS2 = sourceIsOAS2 && targetIsOAS2
	d.sourceVersion = source.OASVersion
	d.targetVersion = target.OASVersion

	switch {
	case sourceIsOAS2 && targetIsOAS2:
		d.diffOAS2Unified(sourceOAS2, targetOAS2, result)
	case sourceIsOAS3 && targetIsOAS3:
		d.diffOAS3Unified(sourceOAS3, targetOAS3, result)
	default:
		// Cross-version comparison
		d.diffCrossVersionUnified(source, target, result)
	}
	d.diffRefChanges(result)
}

// parameterPair is a parameter of the source document and one of the target.
type parameterPair struct{ source, target *parser.Parameter }

// sharedParameters pairs the reusable parameters the two documents declare under
// one name. A change to one is reported where it is declared, so an operation
// taking such a pair is not compared again.
func sharedParameters(source, target map[string]*parser.Parameter) map[parameterPair]bool {
	var shared map[parameterPair]bool
	for name, sourceParam := range source {
		if targetParam := target[name]; sourceParam != nil && targetParam != nil {
			if shared == nil {
				shared = make(map[parameterPair]bool, len(source))
			}
			shared[parameterPair{sourceParam, targetParam}] = true
		}
	}
	return shared
}

// parameterResolver reads the parameter $refs of a document.
func parameterResolver(pr parser.ParseResult) paramutil.Resolver {
	if doc, ok := pr.OAS2Document(); ok {
		return paramutil.NewOAS2Resolver(doc)
	}
	if doc, ok := pr.OAS3Document(); ok {
		return paramutil.NewOAS3Resolver(doc)
	}
	return nil
}
