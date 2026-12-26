package generator

import (
	"go/build"
	"io"
	"strconv"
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

	ops []*splitOperation
}

// distinctNumbers makes the names of n items differ. name(i, 0) is the name item
// i asks for, which it takes when usable allows it and no item before it asked
// for the same one. The others get the first number from 2 for which
// name(i, number) is usable and no item has it or asks for it. The result holds
// the number of each item, 0 where it has the name it asks for.
func distinctNumbers(n int, name func(i, number int) string, usable func(string) bool) []int {
	numbers := make([]int, n)
	taken := make(map[string]bool, n)
	for i := range numbers {
		asked := name(i, 0)
		if taken[asked] || !usable(asked) {
			numbers[i] = 2
		}
		taken[asked] = true
	}

	next := make(map[string]int)
	for i := range numbers {
		if numbers[i] == 0 {
			continue
		}
		asked := name(i, 0)
		number := max(next[asked], 2)
		for ; taken[name(i, number)] || !usable(name(i, number)); number++ {
		}
		numbers[i], next[asked] = number, number+1
		taken[name(i, number)] = true
	}
	return numbers
}

// assignFileNames returns the part of a file name that stands for each of names,
// which are what the document's names come to once a file name can hold them. The
// first to ask for a name keeps it. The others, a name in reserved, and one that
// Go would leave out of a build get a number: pets, pets_2, pets_3.
func assignFileNames(names []string, reserved map[string]bool) []string {
	numbered := func(i, number int) string {
		if number == 0 {
			return names[i]
		}
		return names[i] + "_" + strconv.Itoa(number)
	}
	assigned := make([]string, len(names))
	for i, number := range distinctNumbers(len(names), numbered, func(name string) bool {
		return !reserved[name] && buildsEverywhere(name)
	}) {
		assigned[i] = numbered(i, number)
	}
	return assigned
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
