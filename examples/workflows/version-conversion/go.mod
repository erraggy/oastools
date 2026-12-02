module version-conversion

go 1.26.11

require (
	github.com/erraggy/oastools v1.66.0
	go.yaml.in/yaml/v4 v4.0.0-rc.4
)

require golang.org/x/text v0.44.0 // indirect

replace github.com/erraggy/oastools => ../../../
