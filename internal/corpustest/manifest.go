package corpustest

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// rawGitHubBase is where a pinned document is downloaded from.
const rawGitHubBase = "https://raw.githubusercontent.com"

//go:embed sources.json
var embeddedManifest []byte

// source is one manifest entry, as sources.json spells it.
//
// A pinned entry names Repo, Ref, Path and Commit and is downloaded from
// raw.githubusercontent.com at Commit. A live entry names URL, a host that
// cannot be pinned, so only SHA256 says whether it changed.
type source struct {
	Name             string `json:"name"`
	Filename         string `json:"filename"`
	OASVersion       string `json:"oasVersion"`
	Format           string `json:"format"`
	SizeBytes        int64  `json:"sizeBytes"`
	SHA256           string `json:"sha256"`
	URL              string `json:"url,omitempty"`
	Repo             string `json:"repo,omitempty"`
	Ref              string `json:"ref,omitempty"`
	Path             string `json:"path,omitempty"`
	Commit           string `json:"commit,omitempty"`
	Vendored         bool   `json:"vendored"`
	License          string `json:"license"`
	Large            bool   `json:"large"`
	ExpectedValid    bool   `json:"expectedValid"`
	ExpectedErrors   int    `json:"expectedErrors"`
	HasParsingIssues bool   `json:"hasParsingIssues,omitempty"`
	Note             string `json:"note,omitempty"`
}

// pinned reports whether the entry is downloaded from a GitHub commit.
func (s source) pinned() bool {
	return s.URL == ""
}

// repoRef identifies the branch whose head an entry is pinned to.
func (s source) repoRef() string {
	return s.Repo + "@" + s.Ref
}

// repoRefKey is repoRef as a map key: GitHub reads an owner and a repository
// name ignoring case, and a branch name exactly.
func (s source) repoRefKey() string {
	return strings.ToLower(s.Repo) + "@" + s.Ref
}

// downloadURL is where the entry's bytes come from.
func (s source) downloadURL(rawBase string) string {
	if !s.pinned() {
		return s.URL
	}
	return rawBase + "/" + s.Repo + "/" + s.Commit + "/" + s.Path
}

// localPath is where the entry is kept under the corpus directory dir.
func (s source) localPath(dir string) string {
	if s.Vendored {
		return filepath.Join(dir, "vendored", s.Filename)
	}
	return filepath.Join(dir, s.Filename)
}

func (s source) specInfo() SpecInfo {
	return SpecInfo{
		Name:             s.Name,
		Filename:         s.Filename,
		OASVersion:       s.OASVersion,
		Format:           s.Format,
		SizeBytes:        s.SizeBytes,
		SHA256:           s.SHA256,
		Vendored:         s.Vendored,
		ExpectedValid:    s.ExpectedValid,
		ExpectedErrors:   s.ExpectedErrors,
		IsLarge:          s.Large,
		HasParsingIssues: s.HasParsingIssues,
	}
}

var (
	namePattern   = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	repoPattern   = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*/[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)
	refPattern    = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_./-]*$`)
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// oasVersionPattern is the shape of a document's openapi or swagger value:
	// 2.0, or 3.N.N with an optional pre-release suffix such as -rc1.
	oasVersionPattern = regexp.MustCompile(`^(2\.0|3\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?)$`)
)

// checkOASVersion refuses a version, named field, that is empty or does not
// match oasVersionPattern.
func checkOASVersion(field, version string) error {
	switch {
	case version == "":
		return fmt.Errorf("%s is empty", field)
	case !oasVersionPattern.MatchString(version):
		return fmt.Errorf("%s %q is not an OAS version (2.0, or 3.N.N with an optional pre-release suffix)", field, version)
	}
	return nil
}

// IsDocumentName reports whether name has the form the manifest requires of an
// entry's name: an exported Go identifier of ASCII letters and digits.
func IsDocumentName(name string) bool {
	return namePattern.MatchString(name)
}

// parseManifest decodes and checks a manifest. With pinsRequired false, the
// fields update fills are not checked (commit, from the branch's head; sha256,
// sizeBytes and oasVersion, from the downloaded bytes), and neither are two
// entries pinning one branch at different commits nor the order: update
// replaces all of them.
func parseManifest(data []byte, pinsRequired bool) ([]source, error) {
	sources, err := decodeManifest(data, true)
	if err != nil {
		return nil, err
	}
	if err := checkManifest(sources, pinsRequired); err != nil {
		return nil, err
	}
	return sources, nil
}

// decodeManifest decodes a manifest without checking its entries. With strict
// true, it refuses a field the manifest does not define and data after the
// array; with strict false it refuses only bytes that are not an array of
// entries.
func decodeManifest(data []byte, strict bool) ([]source, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if strict {
		dec.DisallowUnknownFields()
	}
	var sources []source
	if err := dec.Decode(&sources); err != nil {
		return nil, fmt.Errorf("corpustest: decoding manifest: %w", err)
	}
	if !strict {
		return sources, nil
	}
	// Only the end of the input may follow the array.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("corpustest: manifest has data after its array")
	}
	return sources, nil
}

// checkManifest reports every problem with the entries, joined.
func checkManifest(sources []source, pinsRequired bool) error {
	if len(sources) == 0 {
		return errors.New("corpustest: manifest has no entries")
	}
	var errs []error
	names := make(map[string]bool, len(sources))
	foldedNames := make(map[string]string, len(sources))
	filenames := make(map[string]bool, len(sources))
	folded := make(map[string]string, len(sources))
	commits := make(map[string]string, len(sources))
	for i, s := range sources {
		for _, err := range checkSource(s, pinsRequired) {
			errs = append(errs, fmt.Errorf("corpustest: manifest entry %d (%s): %w", i, s.Name, err))
		}
		if names[s.Name] {
			errs = append(errs, fmt.Errorf("corpustest: duplicate name %s", s.Name))
		}
		names[s.Name] = true
		// A name is a record's file name and an output directory's name, which a
		// case-insensitive file system stores as one.
		nameKey := strings.ToLower(s.Name)
		if prev, ok := foldedNames[nameKey]; ok && prev != s.Name {
			errs = append(errs, fmt.Errorf("corpustest: names %s and %s differ only in case", prev, s.Name))
		}
		foldedNames[nameKey] = s.Name
		if filenames[s.Filename] {
			errs = append(errs, fmt.Errorf("corpustest: duplicate filename %s", s.Filename))
		}
		filenames[s.Filename] = true
		// A case-insensitive file system stores these as one file.
		key := strings.ToLower(s.Filename)
		if prev, ok := folded[key]; ok && prev != s.Filename {
			errs = append(errs, fmt.Errorf("corpustest: filenames %s and %s differ only in case", prev, s.Filename))
		}
		folded[key] = s.Filename
		if pinsRequired && s.pinned() {
			if prev, ok := commits[s.repoRefKey()]; ok && prev != s.Commit {
				errs = append(errs, fmt.Errorf("corpustest: %s pins %s at %s, an earlier entry at %s", s.Name, s.repoRef(), s.Commit, prev))
			}
			commits[s.repoRefKey()] = s.Commit
		}
		if pinsRequired && i > 0 && s.SizeBytes < sources[i-1].SizeBytes {
			errs = append(errs, fmt.Errorf("corpustest: %s (%d bytes) is listed after the larger %s", s.Name, s.SizeBytes, sources[i-1].Name))
		}
	}
	return errors.Join(errs...)
}

// checkSource reports what is wrong with one entry on its own.
func checkSource(s source, pinsRequired bool) []error {
	var errs []error
	if !IsDocumentName(s.Name) {
		errs = append(errs, fmt.Errorf("name %q is not an exported Go identifier", s.Name))
	}
	if s.Filename == "" || filepath.Base(s.Filename) != s.Filename || strings.HasPrefix(s.Filename, ".") {
		errs = append(errs, fmt.Errorf("filename %q is not a plain file name", s.Filename))
	}
	switch ext := filepath.Ext(s.Filename); s.Format {
	case "json":
		if ext != ".json" {
			errs = append(errs, fmt.Errorf("format json with extension %q", ext))
		}
	case "yaml":
		if ext != ".yaml" && ext != ".yml" {
			errs = append(errs, fmt.Errorf("format yaml with extension %q", ext))
		}
	default:
		errs = append(errs, fmt.Errorf("format %q is neither json nor yaml", s.Format))
	}
	if s.pinned() {
		errs = append(errs, checkPin(s, pinsRequired)...)
	} else {
		if !strings.HasPrefix(s.URL, "https://") {
			errs = append(errs, fmt.Errorf("url %q is not https", s.URL))
		}
		if s.Repo != "" || s.Ref != "" || s.Path != "" || s.Commit != "" {
			errs = append(errs, errors.New("names both url and a repository"))
		}
	}
	if pinsRequired && !sha256Pattern.MatchString(s.SHA256) {
		errs = append(errs, fmt.Errorf("sha256 %q is not 64 lowercase hex digits", s.SHA256))
	}
	if pinsRequired && s.SizeBytes <= 0 {
		errs = append(errs, fmt.Errorf("sizeBytes %d is not positive", s.SizeBytes))
	}
	if pinsRequired {
		if err := checkOASVersion("oasVersion", s.OASVersion); err != nil {
			errs = append(errs, err)
		}
	}
	if s.License == "" {
		errs = append(errs, errors.New("license is empty"))
	}
	if s.ExpectedValid != (s.ExpectedErrors == 0) {
		errs = append(errs, fmt.Errorf("expectedValid %v with expectedErrors %d", s.ExpectedValid, s.ExpectedErrors))
	}
	if s.ExpectedErrors < 0 {
		errs = append(errs, fmt.Errorf("expectedErrors %d is negative", s.ExpectedErrors))
	}
	return errs
}

func checkPin(s source, pinsRequired bool) []error {
	var errs []error
	if !repoPattern.MatchString(s.Repo) || strings.Contains(s.Repo, "..") {
		errs = append(errs, fmt.Errorf("repo %q is not owner/name", s.Repo))
	}
	if !refPattern.MatchString(s.Ref) || strings.Contains(s.Ref, "..") {
		errs = append(errs, fmt.Errorf("ref %q is not a branch name", s.Ref))
	}
	if !plainRepoPath(s.Path) {
		errs = append(errs, fmt.Errorf("path %q is not a plain path relative to the repository (one with no '..', '#', '?', '%%', whitespace, or empty or '.' segment)", s.Path))
	}
	if pinsRequired && !commitPattern.MatchString(s.Commit) {
		errs = append(errs, fmt.Errorf("commit %q is not 40 lowercase hex digits", s.Commit))
	}
	return errs
}

// plainRepoPath reports whether p can be joined into a download URL as it is:
// relative, with no "..", no character a URL gives a meaning ('#', '?', '%'),
// no whitespace, and no empty or "." segment.
func plainRepoPath(p string) bool {
	if p == "" || strings.Contains(p, "..") || strings.ContainsAny(p, "#?%") || strings.ContainsFunc(p, unicode.IsSpace) {
		return false
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." {
			return false
		}
	}
	return true
}

// encodeManifest writes the entries in sources.json's own formatting, so
// re-encoding a manifest that has not changed reproduces it byte for byte.
func encodeManifest(sources []source) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(sources); err != nil {
		return nil, fmt.Errorf("corpustest: encoding manifest: %w", err)
	}
	return buf.Bytes(), nil
}
