package generator

import (
	"fmt"
	"go/build"
	"io"
	"strings"
)

// operationGroup is the operations of one split file.
type operationGroup struct {
	// name is the tag, path segment or letter range the operations share. Two
	// groups made by letter range can have the same one.
	name string

	// fileName is the part of the file names that stands for the group, as in
	// client_{fileName}.go. No two groups have the same one.
	fileName string

	ops []*OperationInfo
}

// assignFileNames gives each group a file name of its own. A group takes its
// sanitized name when no group before it has taken it and a file can use it.
// The others add the first number from 2 that makes a name no group has or
// would take: pets, pets_2, pets_3.
func (fs *FileSplitter) assignFileNames(groups []operationGroup) {
	names := make([]string, len(groups))
	taken := make(map[string]bool, len(groups))
	for i := range groups {
		names[i] = fs.sanitizeGroupName(groups[i].name)
		if !taken[names[i]] && !fs.reserved[names[i]] && buildsEverywhere(names[i]) {
			groups[i].fileName = names[i]
		}
		taken[names[i]] = true
	}

	next := make(map[string]int)
	for i := range groups {
		for n := max(next[names[i]], 2); groups[i].fileName == ""; n++ {
			next[names[i]] = n + 1
			// Only groups of one sanitized name can add a number and meet, and
			// next gives each of them another number.
			if name := fmt.Sprintf("%s_%d", names[i], n); !taken[name] {
				groups[i].fileName = name
			}
		}
	}
}

// buildsEverywhere reports whether Go builds a file whose name ends in
// _{name}.go into the package on every platform. It does not when the ending
// is _test or names an operating system or architecture, as in client_linux.go.
func buildsEverywhere(name string) bool {
	if name == "test" || strings.HasSuffix(name, "_test") {
		return false
	}
	// No system is called "none", so a file limited to any system is left out.
	ctx := build.Context{
		GOOS:     "none",
		GOARCH:   "none",
		Compiler: "gc",
		OpenFile: func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("package p\n")), nil
		},
	}
	match, err := ctx.MatchFile("", "client_"+name+".go")
	return err == nil && match
}

// serverGroupFileNames returns the group names that would make a split server
// file take the name of a file the enabled server options generate.
func (g *Generator) serverGroupFileNames() map[string]bool {
	if !g.GenerateServer {
		return nil
	}
	return map[string]bool{
		"router":     g.ServerRouter != "",
		"middleware": g.ServerMiddleware,
		"binder":     g.ServerBinder,
		"responses":  g.ServerResponses,
		"stubs":      g.ServerStubs,
	}
}
